package http

import (
	"bufio"
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/hmac"
	crand "crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"math/rand"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	authredis "github.com/example/blog/internal/adapter/auth/redis"
	statestoreredis "github.com/example/blog/internal/adapter/statestore/redis"
	"github.com/example/blog/internal/config"
	"github.com/example/blog/internal/pkg/auth"
	"github.com/example/blog/internal/pkg/circuitbreaker"
	"github.com/example/blog/internal/pkg/errors"
	"github.com/example/blog/internal/pkg/rbac"
	"github.com/example/blog/internal/pkg/reqctx"
	"github.com/example/blog/internal/port"
	"github.com/go-playground/validator/v10"
	"github.com/redis/go-redis/v9"
)

var validate = validator.New()

type authContextKey struct{}

type authContext struct {
	UserID    string
	CompanyID string
	Roles     []string
	Perms     []string
	Scopes    []string
	Locale    string
	Timezone  string
}

type opaqueSessionPayload struct {
	ID           string   `json:"id,omitempty"`
	RefreshToken string   `json:"rt"`
	UserID       string   `json:"uid"`
	CompanyID    string   `json:"cid,omitempty"`
	Roles        []string `json:"roles,omitempty"`
	Perms        []string `json:"perms,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	Locale       string   `json:"locale,omitempty"`
	Timezone     string   `json:"timezone,omitempty"`
	ExpiresAt    int64    `json:"exp,omitempty"`
	// LastActiveAt is the last request that counted as the person using the
	// app (unix seconds). The idle deadline is LastActiveAt plus
	// AUTH_SESSION_IDLE_TTL; requests marked passive leave it alone.
	LastActiveAt int64 `json:"act,omitempty"`
	// Ended is set once the server has closed the session ("idle" or
	// "expired"). The record stays for a while as a tombstone so that every
	// tab still holding the cookie gets the same answer.
	Ended string `json:"ended,omitempty"`
	// Attrs are the access-token claims auth.jwt.session_claims lists, kept
	// for the session's whole life (reqctx.SessionAttrs).
	Attrs map[string]string `json:"attrs,omitempty"`
	// Credential is "header" for a session presented in X-Auth-Session; such
	// a session is never accepted as the cookie, nor a cookie one as the
	// header.
	Credential string `json:"cred,omitempty"`
}

// sessionEndedError: the cookie names a session that no longer admits
// requests. Reason is "idle", "expired" or "ended" (logged out elsewhere,
// revoked, or long gone).
type sessionEndedError struct {
	reason string
}

func (e *sessionEndedError) Error() string { return "opaque session " + e.reason }

// sessionStoreError: the session could not be read or written. Nothing is
// known about the session, so the answer is 503 and the cookie is kept.
type sessionStoreError struct {
	err error
}

func (e *sessionStoreError) Error() string { return "session store: " + e.err.Error() }

func (e *sessionStoreError) Unwrap() error { return e.err }

const (
	// A request carrying "X-Session-Activity: passive" is answered normally
	// but does not count as the person using the app: background polling,
	// presence heartbeats and requests sent while the tab is idle say so, and
	// only real activity moves the idle deadline.
	sessionActivityHeader  = "X-Session-Activity"
	sessionActivityPassive = "passive"
	// Response headers that let the client show a warning before the server
	// ends the session. Remaining times are relative, so client clock skew
	// does not matter.
	sessionIdleTimeoutHeader   = "X-Session-Idle-Timeout"
	sessionIdleRemainingHeader = "X-Session-Idle-Remaining"
	sessionRemainingHeader     = "X-Session-Remaining"
	// How long an ended session keeps its tombstone.
	sessionEndedGrace = time.Hour
	// A header session (credential: "header") travels in this request
	// header, read before the session cookie. A browser cannot put a header
	// on a WebSocket handshake: such a tab buys a ticket for its session
	// (authWSTicketPath) and the handshake presents the ticket instead. No
	// session id ever travels in a URL.
	authSessionHeaderName       = "X-Auth-Session"
	authSessionCredentialHeader = "header"
	// A WebSocket ticket rides the handshake in this query parameter, opens
	// one socket of the session it was bought with, and lives wsTicketTTL.
	wsTicketQueryParam = "ws_ticket"
	wsTicketPurpose    = "ws"
	wsTicketTTL        = 30 * time.Second
)

// authWSTicketPath is the POST route that sells WebSocket tickets
// (auth.jwt.ws_ticket_path); empty without opaque sessions.
const authWSTicketPath = ""

// authSessionClaims are the access-token claims a session keeps
// (auth.jwt.session_claims); authSessionExpiryClaim, when set, names the claim
// (unix seconds) that ends the session early (auth.jwt.session_expiry_claim).
var (
	authSessionClaims      = []string{}
	authSessionExpiryClaim = ""
)

var (
	authMode              = ""
	authAccessCookieName  = "access_token"
	authRefreshCookieName = "refresh_token"
	authSessionCookieName = "sid"
	authAlg               = "RS256"
	authIssuer            = ""
	authAudience          = ""
	authUserClaim         = "sub"
	authCompanyClaim      = "cid"
	authRolesClaim        = "roles"
	authPermsClaim        = "perms"
	authScopesClaim       = "scopes"
	authLocaleClaim       = "locale"
	authTimezoneClaim     = "timezone"

	authRSAPublicKey    *rsa.PublicKey
	authECDSAPublicKey  *ecdsa.PublicKey
	authHMACSecret      []byte
	authCfg             *config.Config
	authRefreshStore    port.RefreshTokenStore
	authSessionStore    port.StateStore
	verifiedUserChecker func(ctx context.Context, userID string) (bool, error)
	// A deployment can switch parts of the product off per company; the checker
	// says whether the company the caller belongs to runs the module that owns
	// this path. Unset means every path is open.
	moduleAccessChecker func(ctx context.Context, companyID, path string) (allowed bool, module string, err error)
	// A role can carry a further condition beyond holding it — the usual one
	// being that a privileged role must have a second factor before it does
	// anything privileged. Unset means the role alone is enough.
	// right is the route's auth.right ("" for a route without one).
	roleAccessChecker func(ctx context.Context, userID, role, right string) (allowed bool, reason string, err error)
	// A project can stop requests before any route runs (a platform-wide
	// maintenance window, say) and watch how chosen routes answer. Unset means
	// every request passes and nothing is watched.
	requestGate            func(ctx context.Context, method, path string) (RequestGateRule, error)
	requestOutcomeRecorder func(ctx context.Context, outcome RequestOutcome)
	authSessionMu          sync.Mutex
	authSessionMemory      = map[string]opaqueSessionPayload{}
	authSessionByUser      = map[string]map[string]struct{}{} // userID → set of SIDs (memory fallback)
)

func SetAuthConfigFromConfig(cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	authCfg = cfg
	if cfg.JWTAlg != "" {
		authAlg = cfg.JWTAlg
	}
	authIssuer = cfg.JWTIssuer
	authAudience = cfg.JWTAudience

	// claims mapping from CUE
	authUserClaim = "sub"
	authCompanyClaim = "cid"
	authRolesClaim = "roles"
	authPermsClaim = "perms"
	authScopesClaim = "scopes"

	switch authAlg {
	case "RS256":
		if cfg.JWTPublicKey == "" {
			return errors.New(http.StatusInternalServerError, "Auth config error", "JWT_PUBLIC_KEY is required for RS256")
		}
		pub, err := parseRSAPublicKey(cfg.JWTPublicKey)
		if err != nil {
			return errors.New(http.StatusInternalServerError, "Auth config error", "invalid RSA public key")
		}
		authRSAPublicKey = pub
	case "ES256":
		if cfg.JWTPublicKey == "" {
			return errors.New(http.StatusInternalServerError, "Auth config error", "JWT_PUBLIC_KEY is required for ES256")
		}
		pub, err := parseECPublicKey(cfg.JWTPublicKey)
		if err != nil {
			return errors.New(http.StatusInternalServerError, "Auth config error", "invalid EC public key")
		}
		authECDSAPublicKey = pub
	case "HS256":
		key := cfg.JWTPrivateKey
		if key == "" {
			key = cfg.JWTPublicKey
		}
		if key == "" {
			return errors.New(http.StatusInternalServerError, "Auth config error", "JWT_PRIVATE_KEY is required for HS256")
		}
		authHMACSecret = []byte(key)
	default:
		return errors.New(http.StatusInternalServerError, "Auth config error", "unsupported JWT algorithm")
	}
	return nil
}

// ErrAccountSuspended is what a verified-user checker returns for an account
// an operator has suspended: the session is genuine, the address confirmed,
// and still nothing may be done with it. A distinct code, so the client does
// not send the person to confirm an address that is already confirmed.
var ErrAccountSuspended = errors.New(http.StatusForbidden, "ACCOUNT_SUSPENDED", "this account is suspended")

// ErrAccountClosed is returned for an account that no longer exists (deleted):
// the session outlived it, so it is answered like no session at all.
var ErrAccountClosed = errors.New(http.StatusUnauthorized, "Unauthorized", "this account is closed")

func SetVerifiedUserChecker(checker func(ctx context.Context, userID string) (bool, error)) {
	verifiedUserChecker = checker
}

func SetModuleAccessChecker(checker func(ctx context.Context, companyID, path string) (bool, string, error)) {
	moduleAccessChecker = checker
}

func SetRoleAccessChecker(checker func(ctx context.Context, userID, role, right string) (bool, string, error)) {
	roleAccessChecker = checker
}

// RequestGateRule is a project's answer for one request, asked before any
// route runs. Blocked requests get Status (503 by default) with Code and
// Message, and Retry-After when RetryAfter > 0 — unless the caller holds one
// of BypassRoles. Observe asks for the final status of the request to be
// reported to the outcome recorder.
type RequestGateRule struct {
	Blocked     bool
	Status      int
	Code        string
	Message     string
	RetryAfter  int
	BypassRoles []string
	Observe     bool
}

func SetRequestGate(gate func(ctx context.Context, method, path string) (RequestGateRule, error)) {
	requestGate = gate
}

// RequestOutcome is how a watched request ended. Fault says why a 5xx
// happened: errors.FaultDependency (a database, cache, broker or storage
// failed or timed out), errors.FaultBug (an error nothing outside explains),
// "panic", or "" when the handler wrote the status itself. The caller's ids
// are read only for a 5xx (they cost a session lookup).
type RequestOutcome struct {
	Method        string
	Path          string
	Status        int
	Fault         string
	Authenticated bool
	UserID        string
	CompanyID     string
	IP            string
}

func SetRequestOutcomeRecorder(recorder func(ctx context.Context, outcome RequestOutcome)) {
	requestOutcomeRecorder = recorder
}

// SessionWrite is one state-changing request (not GET, HEAD or OPTIONS) made
// in a session that carries attributes (auth.jwt.session_claims): support
// access, a delegated session. The recorder's context has the session's
// attributes (reqctx.SessionAttrs) and handle; Status is the final answer.
type SessionWrite struct {
	Method        string
	Path          string
	Status        int
	UserID        string
	CompanyID     string
	SessionHandle string
}

var sessionWriteRecorder func(ctx context.Context, write SessionWrite)

// SetSessionWriteRecorder: every write of a session with attributes is
// reported once it has been answered. Sessions without attributes are not
// watched, so ordinary traffic pays nothing for it.
func SetSessionWriteRecorder(recorder func(ctx context.Context, write SessionWrite)) {
	sessionWriteRecorder = recorder
}

// RequestGateMiddleware asks the project's gate about every request. A gate
// that fails is ignored (fail open): it must never take the API down itself.
func RequestGateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requestGate == nil || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		rule, err := requestGate(r.Context(), r.Method, r.URL.Path)
		if err != nil {
			slog.Warn("request gate failed; request let through", "path", safeRequestPath(r), "error", err)
			next.ServeHTTP(w, r)
			return
		}
		if rule.Blocked && !requestGateBypass(r, rule.BypassRoles) {
			status := rule.Status
			if status == 0 {
				status = http.StatusServiceUnavailable
			}
			if rule.RetryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(rule.RetryAfter))
			}
			errors.WriteError(w, r, errors.New(status, rule.Code, rule.Message))
			return
		}
		if !rule.Observe || requestOutcomeRecorder == nil {
			next.ServeHTTP(w, r)
			return
		}
		authenticated := requestHasCredentials(r)
		sw := &gateStatusWriter{ResponseWriter: w}
		report := func(status int, fault string) {
			outcome := RequestOutcome{Method: r.Method, Path: r.URL.Path, Status: status, Fault: fault, Authenticated: authenticated, IP: realClientIP(r)}
			if status >= http.StatusInternalServerError && authenticated {
				if ac, ok := requestGateCaller(r); ok {
					outcome.UserID, outcome.CompanyID = ac.UserID, ac.CompanyID
				}
			}
			requestOutcomeRecorder(r.Context(), outcome)
		}
		defer func() {
			if recovered := recover(); recovered != nil {
				report(http.StatusInternalServerError, "panic")
				panic(recovered)
			}
			status := sw.status
			if status == 0 {
				status = http.StatusOK
			}
			report(errors.ObservedStatus(r, status), sw.Fault())
		}()
		next.ServeHTTP(sw, r)
	})
}

// requestGateCaller reads who is calling without renewing the session.
func requestGateCaller(r *http.Request) (authContext, bool) {
	var claims map[string]any
	if cookieAuthEnabled() {
		if opaqueSessionEnabled() {
			if session, err := resolveOpaqueSession(r, false); err == nil {
				claims = claimsFromOpaqueSession(session)
			}
		} else if c, err := r.Cookie(authAccessCookieName); err == nil && strings.TrimSpace(c.Value) != "" {
			claims, _ = parseAndVerifyJWT(c.Value)
		}
	}
	if claims == nil {
		token := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(token), "bearer ") {
			token = strings.TrimSpace(token[7:])
		}
		if token != "" {
			claims, _ = parseAndVerifyJWT(token)
		}
	}
	if claims == nil {
		return authContext{}, false
	}
	return authContextFromClaims(claims), true
}

// requestGateBypass says whether the caller holds one of roles.
func requestGateBypass(r *http.Request, roles []string) bool {
	if len(roles) == 0 {
		return false
	}
	ac, ok := requestGateCaller(r)
	if !ok {
		return false
	}
	for _, have := range ac.Roles {
		for _, want := range roles {
			if strings.EqualFold(strings.TrimSpace(have), strings.TrimSpace(want)) {
				return true
			}
		}
	}
	return false
}

// requestHasCredentials tells a signed-in caller from an anonymous one
// without resolving the session: a bearer token or an auth cookie is enough.
func requestHasCredentials(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Authorization")) != "" {
		return true
	}
	for _, name := range []string{authSessionCookieName, authAccessCookieName} {
		if c, err := r.Cookie(name); err == nil && strings.TrimSpace(c.Value) != "" {
			return true
		}
	}
	return false
}

// gateStatusWriter remembers the status; it stays a Hijacker and a Flusher so
// WebSocket upgrades and streams behind an observed route keep working.
type gateStatusWriter struct {
	http.ResponseWriter
	status int
	// A route behind TimeoutHandler may note its fault after the answer went
	// out, from its own goroutine.
	faultMu sync.Mutex
	fault   string
}

// NoteFault is how errors.WriteError says why it wrote a 5xx.
func (w *gateStatusWriter) NoteFault(kind string) {
	w.faultMu.Lock()
	defer w.faultMu.Unlock()
	if w.fault == "" {
		w.fault = kind
	}
}

// Fault is the noted fault kind ("" for none).
func (w *gateStatusWriter) Fault() string {
	w.faultMu.Lock()
	defer w.faultMu.Unlock()
	return w.fault
}

func (w *gateStatusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *gateStatusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *gateStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *gateStatusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response writer does not support hijacking")
	}
	return h.Hijack()
}

func (w *gateStatusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func SetAuthRefreshStore(store port.RefreshTokenStore) {
	authRefreshStore = store
}

func SetAuthSessionStore(store port.StateStore) {
	authSessionStore = store
}

// webhookSignatureHeader is the signature a webhook sender puts on its
// request, whichever of the usual headers it uses.
func webhookSignatureHeader(r *http.Request) string {
	for _, name := range []string{"Stripe-Signature", "X-Hub-Signature-256", "X-Signature"} {
		if v := r.Header.Get(name); v != "" {
			return v
		}
	}
	return ""
}

// captureRawBody reads a raw-body operation's request once, keeps the exact
// bytes in the context (reqctx.RawBody — what a webhook signature covers) and
// puts them back for decoding.
func captureRawBody(r *http.Request) *http.Request {
	if r.Body == nil {
		return r
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return r
	}
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return r.WithContext(reqctx.WithRawBody(r.Context(), raw))
}

// isFormURLEncoded reports whether the request carries an
// application/x-www-form-urlencoded body (payment-provider webhooks such as
// Data=...&Signature=...). A raw-body operation reads the captured bytes
// itself, so the JSON decode is skipped for such a request.
func isFormURLEncoded(r *http.Request) bool {
	mediatype, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mediatype == "application/x-www-form-urlencoded"
}

func decodeJSONRequest(r *http.Request, out interface{}) error {
	if r.Body == nil {
		return io.EOF
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		// A request without a body (a DELETE whose inputs are all path params)
		// reads as an empty object; validation still reports missing fields.
		body = []byte("{}")
	}
	var obj map[string]interface{}
	if err := json.Unmarshal(body, &obj); err == nil {
		normalized := make(map[string]interface{}, len(obj))
		for k, v := range obj {
			normalized[k] = v
		}
		for k, v := range obj {
			lower := strings.ToLower(k)
			if lower != k {
				if _, exists := normalized[lower]; !exists {
					normalized[lower] = v
				}
			}
		}
		body, err = json.Marshal(normalized)
		if err != nil {
			return err
		}
	}
	return json.Unmarshal(body, out)
}

// decodeMultipartOrJSONUpload accepts application/json (same as decodeJSONRequest) or multipart/form-data
// with a "file" part and optional text fields (ownerType, ownerId, folderId, name, mime, url, size).
// Populates any struct with matching JSON tags (e.g. port.UploadAttachmentRequest).
func decodeMultipartOrJSONUpload(r *http.Request, out interface{}) error {
	ct := r.Header.Get("Content-Type")
	mediatype, _, err := mime.ParseMediaType(ct)
	if err != nil || mediatype != "multipart/form-data" {
		return decodeJSONRequest(r, out)
	}

	const maxMemory = 64 << 20
	if err := r.ParseMultipartForm(maxMemory); err != nil {
		return fmt.Errorf("multipart parse: %w", err)
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	file, hdr, err := r.FormFile("file")
	if err != nil {
		return fmt.Errorf("multipart form field \"file\" is required")
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		return fmt.Errorf("read upload: %w", err)
	}
	if len(data) == 0 {
		return fmt.Errorf("empty file upload")
	}

	payload := map[string]interface{}{
		"fileBase64": base64.StdEncoding.EncodeToString(data),
		"size":       len(data),
	}
	if fn := strings.TrimSpace(hdr.Filename); fn != "" {
		payload["name"] = filepath.Base(fn)
	}
	if v := strings.TrimSpace(hdr.Header.Get("Content-Type")); v != "" {
		payload["mime"] = v
	}

	for key, formKey := range map[string]string{
		"url":       "url",
		"name":      "name",
		"mime":      "mime",
		"ownerType": "ownerType",
		"ownerId":   "ownerId",
		"folderId":  "folderId",
		"companyId": "companyId",
		"userId":    "userId",
	} {
		if v := strings.TrimSpace(r.FormValue(formKey)); v != "" {
			payload[key] = v
		}
	}
	// Lowercase aliases from HTML forms
	if v := strings.TrimSpace(r.FormValue("ownerid")); v != "" {
		if _, ok := payload["ownerId"]; !ok {
			payload["ownerId"] = v
		}
	}
	if v := strings.TrimSpace(r.FormValue("folderid")); v != "" {
		if _, ok := payload["folderId"]; !ok {
			payload["folderId"] = v
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

// TestHeadersMiddleware reads test-only request headers and injects them into the context.
// In production environments these headers are never sent, so this middleware is a no-op.
func TestHeadersMiddleware(next http.Handler) http.Handler {
	next = WhatsAppWebhookAdapter(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-test-skip-auto-verify") == "true" {
			r = r.WithContext(reqctx.WithSkipAutoVerify(r.Context()))
		}
		next.ServeHTTP(w, r)
	})
}

// WhatsAppWebhookAdapter maps Meta hub.* query params onto VerifyWhatsAppWebhook
// fields and rewrites a successful JSON challenge to plain text (Meta requirement).
func WhatsAppWebhookAdapter(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/wa/webhook/") {
			q := r.URL.Query()
			if v := q.Get("hub.mode"); v != "" {
				q.Set("hubMode", v)
			}
			if v := q.Get("hub.verify_token"); v != "" {
				q.Set("hubVerifyToken", v)
			}
			if v := q.Get("hub.challenge"); v != "" {
				q.Set("hubChallenge", v)
			}
			r.URL.RawQuery = q.Encode()
			cw := &waChallengeWriter{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(cw, r)
			if cw.status == http.StatusOK && len(cw.buf) > 0 {
				var parsed struct {
					Challenge string `json:"challenge"`
					Ok        bool   `json:"ok"`
				}
				if json.Unmarshal(cw.buf, &parsed) == nil && parsed.Challenge != "" {
					w.Header().Set("Content-Type", "text/plain; charset=utf-8")
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(parsed.Challenge))
					return
				}
			}
			for k, vv := range cw.header {
				for _, v := range vv {
					w.Header().Add(k, v)
				}
			}
			if cw.status != 0 {
				w.WriteHeader(cw.status)
			}
			if len(cw.buf) > 0 {
				_, _ = w.Write(cw.buf)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}

type waChallengeWriter struct {
	http.ResponseWriter
	header http.Header
	buf    []byte
	status int
}

func (w *waChallengeWriter) Header() http.Header {
	if w.header == nil {
		w.header = make(http.Header)
	}
	return w.header
}

func (w *waChallengeWriter) WriteHeader(statusCode int) {
	w.status = statusCode
}

func (w *waChallengeWriter) Write(b []byte) (int, error) {
	w.buf = append(w.buf, b...)
	return len(b), nil
}

func authContextFromClaims(claims map[string]any) authContext {
	return authContext{
		UserID:    getStringClaim(claims, authUserClaim),
		CompanyID: getStringClaim(claims, authCompanyClaim),
		Roles:     getStringSliceClaim(claims, authRolesClaim),
		Perms:     getStringSliceClaim(claims, authPermsClaim),
		Scopes:    getStringSliceClaim(claims, authScopesClaim),
		Locale:    getStringClaim(claims, authLocaleClaim),
		Timezone:  getStringClaim(claims, authTimezoneClaim),
	}
}

func authClaimsFromContext(ac authContext) map[string]any {
	claims := map[string]any{
		authUserClaim: ac.UserID,
	}
	if ac.CompanyID != "" {
		claims[authCompanyClaim] = ac.CompanyID
	}
	if len(ac.Roles) > 0 {
		claims[authRolesClaim] = ac.Roles
	}
	if len(ac.Perms) > 0 {
		claims[authPermsClaim] = ac.Perms
	}
	if len(ac.Scopes) > 0 {
		claims[authScopesClaim] = ac.Scopes
	}
	if ac.Locale != "" {
		claims[authLocaleClaim] = ac.Locale
	}
	if ac.Timezone != "" {
		claims[authTimezoneClaim] = ac.Timezone
	}
	return claims
}

func cookieAuthEnabled() bool {
	return authMode == "web_session_cookie" || authMode == "opaque_session_cookie"
}

func opaqueSessionEnabled() bool {
	return authMode == "opaque_session_cookie"
}

func authSessionKey(sessionID string) string {
	return "auth_session:" + strings.TrimSpace(sessionID)
}

func parsePositiveDuration(raw string) time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || d <= 0 {
		return 0
	}
	return d
}

// authSessionIdleTTL is how long a browser session survives without user
// activity (AUTH_SESSION_IDLE_TTL). Zero switches the idle deadline off.
func authSessionIdleTTL() time.Duration {
	if authCfg == nil {
		return 0
	}
	return parsePositiveDuration(authCfg.AuthSessionIdleTTL)
}

// authSessionAbsoluteTTL is the longest a browser session lives after sign-in,
// however active: AUTH_SESSION_MAX_TTL, never longer than the refresh token.
func authSessionAbsoluteTTL() time.Duration {
	ttl := 7 * 24 * time.Hour
	if authCfg != nil {
		if d := parsePositiveDuration(authCfg.JWTRefreshTTL); d > 0 {
			ttl = d
		}
		if d := parsePositiveDuration(authCfg.AuthSessionMaxTTL); d > 0 && d < ttl {
			ttl = d
		}
	}
	return ttl
}

// authSessionTouchInterval: an active request rewrites the session at most
// this often, so a busy page does not turn every request into a Redis write.
func authSessionTouchInterval(idle time.Duration) time.Duration {
	interval := 15 * time.Second
	if idle > 0 && idle/4 < interval {
		interval = idle / 4
	}
	return interval
}

// authSessionTTL is the Redis expiry of a live session: its absolute
// deadline or its idle deadline, whichever comes first, plus the tombstone
// grace. The idle check itself reads LastActiveAt, so
// the key outliving the idle deadline is what lets the server answer "idle".
func authSessionTTL(payload opaqueSessionPayload) time.Duration {
	if payload.Ended != "" {
		return sessionEndedGrace
	}
	// The record outlives its absolute deadline by the grace period, so a
	// request just after it is answered "expired" rather than "unknown".
	ttl := authSessionAbsoluteTTL() + sessionEndedGrace
	if payload.ExpiresAt > 0 {
		ttl = time.Until(time.Unix(payload.ExpiresAt, 0).Add(sessionEndedGrace))
		if ttl <= 0 {
			return time.Second
		}
	}
	if idle := authSessionIdleTTL(); idle > 0 && payload.LastActiveAt > 0 {
		idleTTL := time.Until(time.Unix(payload.LastActiveAt, 0).Add(idle + sessionEndedGrace))
		if idleTTL > 0 && idleTTL < ttl {
			ttl = idleTTL
		}
	}
	return ttl
}

func generateOpaqueSessionID() (string, error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(crand.Reader, buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func saveOpaqueSession(ctx context.Context, payload opaqueSessionPayload) error {
	if strings.TrimSpace(payload.ID) == "" {
		return fmt.Errorf("opaque session id is required")
	}
	if authSessionStore != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		return authSessionStore.Set(ctx, authSessionKey(payload.ID), raw, authSessionTTL(payload))
	}
	authSessionMu.Lock()
	defer authSessionMu.Unlock()
	authSessionMemory[payload.ID] = payload
	return nil
}

// requestCountsAsActivity: does this request mean the person is using the
// app? Requests marked passive and WebSocket handshakes (reconnect loops) do
// not.
func requestCountsAsActivity(r *http.Request) bool {
	if r == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get(sessionActivityHeader)), sessionActivityPassive) {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket") {
		return false
	}
	return true
}

// endOpaqueSession closes a session for good: its refresh token is revoked,
// it leaves the user's session index, and a tombstone keeps the reason for
// the other tabs that still send the cookie.
func endOpaqueSession(ctx context.Context, payload opaqueSessionPayload, reason string) {
	forgetValidSession(payload.ID)
	if authRefreshStore != nil && strings.TrimSpace(payload.RefreshToken) != "" {
		_ = authRefreshStore.Revoke(ctx, payload.RefreshToken)
	}
	unregisterSessionForUser(ctx, payload.UserID, payload.ID)
	_ = saveOpaqueSession(ctx, opaqueSessionPayload{ID: payload.ID, UserID: payload.UserID, Ended: reason})
}

// writeSessionHeaders tells the client how long the session has left, so it
// can warn before the idle deadline instead of guessing it.
func writeSessionHeaders(w http.ResponseWriter, payload *opaqueSessionPayload) {
	if w == nil || payload == nil {
		return
	}
	now := time.Now()
	if payload.ExpiresAt > 0 {
		w.Header().Set(sessionRemainingHeader, fmt.Sprintf("%d", sessionMaxInt64(0, payload.ExpiresAt-now.Unix())))
	}
	if idle := authSessionIdleTTL(); idle > 0 && payload.LastActiveAt > 0 {
		remaining := int64(time.Unix(payload.LastActiveAt, 0).Add(idle).Sub(now) / time.Second)
		w.Header().Set(sessionIdleTimeoutHeader, fmt.Sprintf("%d", int64(idle/time.Second)))
		w.Header().Set(sessionIdleRemainingHeader, fmt.Sprintf("%d", sessionMaxInt64(0, remaining)))
	}
}

func sessionMaxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func deleteOpaqueSession(ctx context.Context, sessionID string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	forgetValidSession(sessionID)
	if authSessionStore != nil {
		return authSessionStore.Delete(ctx, authSessionKey(sessionID))
	}
	authSessionMu.Lock()
	defer authSessionMu.Unlock()
	delete(authSessionMemory, sessionID)
	return nil
}

func findOpaqueSession(ctx context.Context, sessionID string) (*opaqueSessionPayload, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil, fmt.Errorf("missing session id")
	}
	if authSessionStore != nil {
		raw, err := authSessionStore.Get(ctx, authSessionKey(sessionID))
		if err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			return nil, nil
		}
		var payload opaqueSessionPayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
		return &payload, nil
	}
	authSessionMu.Lock()
	defer authSessionMu.Unlock()
	payload, ok := authSessionMemory[sessionID]
	if !ok {
		return nil, nil
	}
	return &payload, nil
}

// ── user→sessions index ─────────────────────────────────────────────────────
// Tracks which SIDs belong to each user so logout-all-sessions can revoke them.
// Sign-ins of one user can run at the same moment on any replica, so the index
// changes only in single steps: a Redis set takes SADD / SREM, and logout-all
// reads and deletes it in one MULTI. It used to be one JSON list rewritten by
// read-modify-write; two sign-ins at once each wrote back the list with only
// their own id added, and the lost session outlived logout-all and a password
// change.

// sessionSetStore is a state store that keeps a set of strings per key and
// changes it in single steps.
type sessionSetStore interface {
	// SetAdd adds member and gives the set ttl, in one step.
	SetAdd(ctx context.Context, key, member string, ttl time.Duration) error
	SetRemove(ctx context.Context, key, member string) error
	SetMembers(ctx context.Context, key string) ([]string, error)
	// SetTake returns the members and deletes the set, in one step.
	SetTake(ctx context.Context, key string) ([]string, error)
}

// The Redis store SetRedisClient wires is one.
var _ sessionSetStore = (*statestoreredis.Store)(nil)

// userSessionListMu makes the read-modify-write of the JSON list one step for
// a store without sets. It holds within one process only: replicas sharing
// such a store can still lose an id, which is why the Redis store has sets.
var userSessionListMu sync.Mutex

// userSessionSetKey is the index in a store with sets.
func userSessionSetKey(userID string) string {
	return "user_session_set:" + strings.TrimSpace(userID)
}

// userSessionsIndexKey is the index as a JSON list: the index of a store
// without sets, and where a Redis store filed sessions before it had sets
// (read until the list expires, so those sessions still end with logout-all).
func userSessionsIndexKey(userID string) string {
	return "user_sessions:" + strings.TrimSpace(userID)
}

// userSessionIndexTTL outlives every session filed: each sign-in renews it.
func userSessionIndexTTL() time.Duration {
	if ttl := authSessionAbsoluteTTL(); ttl > 30*24*time.Hour {
		return ttl
	}
	return 30 * 24 * time.Hour
}

// registerSessionForUser files sessionID under userID. A session it could not
// file is out of reach of logout-all: the caller drops it instead of handing
// it out.
func registerSessionForUser(ctx context.Context, userID, sessionID string) error {
	if userID == "" || sessionID == "" {
		return nil
	}
	if authSessionStore == nil {
		authSessionMu.Lock()
		defer authSessionMu.Unlock()
		if authSessionByUser[userID] == nil {
			authSessionByUser[userID] = make(map[string]struct{})
		}
		authSessionByUser[userID][sessionID] = struct{}{}
		return nil
	}
	if sets, ok := authSessionStore.(sessionSetStore); ok {
		return sets.SetAdd(ctx, userSessionSetKey(userID), sessionID, userSessionIndexTTL())
	}
	return editSessionList(ctx, userID, func(sids []string) []string {
		for _, s := range sids {
			if s == sessionID {
				return sids
			}
		}
		return append(sids, sessionID)
	})
}

func unregisterSessionForUser(ctx context.Context, userID, sessionID string) {
	if userID == "" || sessionID == "" {
		return
	}
	if authSessionStore == nil {
		authSessionMu.Lock()
		defer authSessionMu.Unlock()
		delete(authSessionByUser[userID], sessionID)
		return
	}
	if sets, ok := authSessionStore.(sessionSetStore); ok {
		_ = sets.SetRemove(ctx, userSessionSetKey(userID), sessionID)
		return
	}
	_ = editSessionList(ctx, userID, func(sids []string) []string {
		kept := sids[:0]
		for _, s := range sids {
			if s != sessionID {
				kept = append(kept, s)
			}
		}
		return kept
	})
}

// readSessionList reads the JSON-list index at key.
func readSessionList(ctx context.Context, key string) ([]string, error) {
	raw, err := authSessionStore.Get(ctx, key)
	if err != nil || len(raw) == 0 {
		return nil, err
	}
	var sids []string
	if err := json.Unmarshal(raw, &sids); err != nil {
		slog.Warn("auth: session index is no JSON list; starting it anew", "key", key, "error", err)
		return nil, nil
	}
	return sids, nil
}

// editSessionList rewrites the JSON-list index of a store without sets.
func editSessionList(ctx context.Context, userID string, edit func([]string) []string) error {
	key := userSessionsIndexKey(userID)
	userSessionListMu.Lock()
	defer userSessionListMu.Unlock()
	sids, err := readSessionList(ctx, key)
	if err != nil {
		return err
	}
	sids = edit(sids)
	if len(sids) == 0 {
		return authSessionStore.Delete(ctx, key)
	}
	data, err := json.Marshal(sids)
	if err != nil {
		return err
	}
	return authSessionStore.Set(ctx, key, data, userSessionIndexTTL())
}

// takeUserSessionIDs empties the user's index and returns what it held. With
// sets it is one step: a sign-in a moment later starts a fresh set instead of
// adding to one about to be deleted.
func takeUserSessionIDs(ctx context.Context, userID string) []string {
	var sids []string
	if sets, ok := authSessionStore.(sessionSetStore); ok {
		members, err := sets.SetTake(ctx, userSessionSetKey(userID))
		if err != nil {
			slog.Error("auth: session index not read; the user's sessions were not ended", "user_id", userID, "error", err)
		}
		sids = members
	}
	key := userSessionsIndexKey(userID)
	userSessionListMu.Lock()
	defer userSessionListMu.Unlock()
	list, err := readSessionList(ctx, key)
	if err != nil {
		slog.Error("auth: session index not read; the user's sessions were not ended", "user_id", userID, "error", err)
	}
	_ = authSessionStore.Delete(ctx, key)
	return append(sids, list...)
}

// RevokeAllUserSessions invalidates every active session for the given user.
// Call from the logout-all-sessions endpoint after verifying the user's identity.
func RevokeAllUserSessions(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string) {
	if userID == "" {
		return
	}
	revokeUserSessionIndex(ctx, userID)
	clearAuthCookies(w, r)
}

// revokeUserSessionIndex ends every opaque session of the user without
// touching the cookies of the current response. A password change uses it
// before writing the fresh session of the device that made the change, so
// every other device is signed out and this one is not.
func revokeUserSessionIndex(ctx context.Context, userID string) {
	if userID == "" {
		return
	}
	if authSessionStore != nil {
		for _, sid := range takeUserSessionIDs(ctx, userID) {
			_ = authSessionStore.Delete(ctx, authSessionKey(sid))
		}
	} else {
		authSessionMu.Lock()
		for sid := range authSessionByUser[userID] {
			delete(authSessionMemory, sid)
		}
		delete(authSessionByUser, userID)
		authSessionMu.Unlock()
	}
}

func buildOpaqueSessionPayload(accessToken, refreshToken string) (*opaqueSessionPayload, error) {
	if strings.TrimSpace(accessToken) == "" || strings.TrimSpace(refreshToken) == "" {
		return nil, fmt.Errorf("missing access or refresh token for opaque session")
	}
	claims, err := parseAndVerifyJWT(accessToken)
	if err != nil {
		return nil, err
	}
	ac := authContextFromClaims(claims)
	payload := &opaqueSessionPayload{
		ID:           "",
		RefreshToken: refreshToken,
		UserID:       ac.UserID,
		CompanyID:    ac.CompanyID,
		Roles:        ac.Roles,
		Perms:        ac.Perms,
		Scopes:       ac.Scopes,
		Locale:       ac.Locale,
		Timezone:     ac.Timezone,
	}
	now := time.Now()
	payload.ExpiresAt = now.Add(authSessionAbsoluteTTL()).Unix()
	payload.LastActiveAt = now.Unix()
	payload.Attrs = sessionAttrsFromClaims(claims)
	if exp := sessionExpiryFromClaims(claims); exp > 0 && exp < payload.ExpiresAt {
		payload.ExpiresAt = exp
	}
	return payload, nil
}

// sessionAttrsFromClaims picks the claims auth.jwt.session_claims lists.
func sessionAttrsFromClaims(claims map[string]any) map[string]string {
	if len(authSessionClaims) == 0 {
		return nil
	}
	attrs := map[string]string{}
	for _, name := range authSessionClaims {
		if v := strings.TrimSpace(getStringClaim(claims, name)); v != "" {
			attrs[name] = v
		}
	}
	if len(attrs) == 0 {
		return nil
	}
	return attrs
}

// sessionExpiryFromClaims reads the session-expiry claim (unix seconds, as a
// number or a string); 0 when there is none.
func sessionExpiryFromClaims(claims map[string]any) int64 {
	if authSessionExpiryClaim == "" {
		return 0
	}
	switch v := claims[authSessionExpiryClaim].(type) {
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	}
	return 0
}

// sessionCredential returns the session id the request presents and whether
// it came as the header session. The header wins over the cookie and, once
// present, is the only thing looked at: a tab whose own session ended must
// not quietly carry on as whoever owns the cookie.
func sessionCredential(r *http.Request) (string, bool) {
	if r == nil {
		return "", false
	}
	// A WebSocket handshake that redeemed a ticket (wsRedeemTicket) is the
	// session the ticket was bought with, whatever cookie the browser sends.
	if t, ok := r.Context().Value(wsTicketSessionKey{}).(wsTicketSession); ok && t.SessionID != "" {
		return t.SessionID, t.Header
	}
	if v := strings.TrimSpace(r.Header.Get(authSessionHeaderName)); v != "" {
		return v, true
	}
	if cookie, err := r.Cookie(authSessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
		return strings.TrimSpace(cookie.Value), false
	}
	return "", false
}

// requestHasHeaderSession: does the request present a header session?
func requestHasHeaderSession(r *http.Request) bool {
	_, header := sessionCredential(r)
	return header
}

// ── WebSocket tickets ────────────────────────────────────────────────────────
// A browser sends only cookies on a WebSocket handshake. A tab whose session
// is a header session buys a ticket for it first (POST authWSTicketPath with
// X-Auth-Session): a random value that opens one socket of that session
// within wsTicketTTL. The store keeps only the ticket's hash, redeeming it
// deletes it in the same step, and the session behind it is checked like any
// request's — a ticket of a session that ended opens nothing. A ticket is no
// credential anywhere else.

// wsTicketSessionKey carries, in a handshake's context, the session a
// redeemed ticket stands for (sessionCredential reads it first).
type wsTicketSessionKey struct{}

type wsTicketSession struct {
	SessionID string
	Header    bool
}

type wsTicketRecord struct {
	SessionID string `json:"sid"`
	Header    bool   `json:"hdr,omitempty"`
	Purpose   string `json:"purpose"`
	ExpiresAt int64  `json:"exp"`
}

// stateTaker is a state store that reads and deletes a key in one step
// (Redis GETDEL): of two replicas redeeming one ticket at once, one gets it.
type stateTaker interface {
	Take(ctx context.Context, key string) ([]byte, error)
}

// The Redis store SetRedisClient wires is one.
var _ stateTaker = (*statestoreredis.Store)(nil)

var (
	// wsTicketTakeMu makes read-then-delete one step for a store without Take
	// (within one process).
	wsTicketTakeMu     sync.Mutex
	authWSTicketMemory = map[string]wsTicketRecord{}
)

func wsTicketKey(ticket string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(ticket)))
	return "auth_ws_ticket:" + base64.RawURLEncoding.EncodeToString(sum[:])
}

// issueWSTicket files a ticket for the session behind payload.
func issueWSTicket(ctx context.Context, payload *opaqueSessionPayload) (string, error) {
	if payload == nil || strings.TrimSpace(payload.ID) == "" {
		return "", fmt.Errorf("ws ticket: no session")
	}
	ticket, err := generateOpaqueSessionID()
	if err != nil {
		return "", err
	}
	rec := wsTicketRecord{
		SessionID: payload.ID,
		Header:    payload.Credential == authSessionCredentialHeader,
		Purpose:   wsTicketPurpose,
		ExpiresAt: time.Now().Add(wsTicketTTL).Unix(),
	}
	if authSessionStore != nil {
		raw, err := json.Marshal(rec)
		if err != nil {
			return "", err
		}
		if err := authSessionStore.Set(ctx, wsTicketKey(ticket), raw, wsTicketTTL); err != nil {
			return "", err
		}
		return ticket, nil
	}
	now := time.Now().Unix()
	authSessionMu.Lock()
	defer authSessionMu.Unlock()
	for key, old := range authWSTicketMemory {
		if now >= old.ExpiresAt {
			delete(authWSTicketMemory, key)
		}
	}
	authWSTicketMemory[wsTicketKey(ticket)] = rec
	return ticket, nil
}

// takeWSTicket returns the ticket's record and deletes it; nil when the store
// does not hold it (never issued, spent or expired).
func takeWSTicket(ctx context.Context, ticket string) (*wsTicketRecord, error) {
	key := wsTicketKey(ticket)
	if authSessionStore == nil {
		authSessionMu.Lock()
		rec, ok := authWSTicketMemory[key]
		delete(authWSTicketMemory, key)
		authSessionMu.Unlock()
		if !ok {
			return nil, nil
		}
		return &rec, nil
	}
	var raw []byte
	if taker, ok := authSessionStore.(stateTaker); ok {
		v, err := taker.Take(ctx, key)
		if err != nil {
			return nil, err
		}
		raw = v
	} else {
		wsTicketTakeMu.Lock()
		v, err := authSessionStore.Get(ctx, key)
		if err == nil && len(v) > 0 {
			err = authSessionStore.Delete(ctx, key)
		}
		wsTicketTakeMu.Unlock()
		if err != nil {
			return nil, err
		}
		raw = v
	}
	if len(raw) == 0 {
		return nil, nil
	}
	var rec wsTicketRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, nil
	}
	return &rec, nil
}

// writeHeaderSession starts a header session for the token pair and returns
// its opaque id. No cookie is written or touched: the cookie session the
// other tabs of this browser share goes on as it was.
func writeHeaderSession(ctx context.Context, accessToken, refreshToken string) (string, error) {
	if !opaqueSessionEnabled() {
		return "", fmt.Errorf("header sessions need opaque sessions")
	}
	payload, err := buildOpaqueSessionPayload(accessToken, refreshToken)
	if err != nil {
		return "", err
	}
	payload.Credential = authSessionCredentialHeader
	payload.ID, err = generateOpaqueSessionID()
	if err != nil {
		return "", err
	}
	if err := saveOpaqueSession(ctx, *payload); err != nil {
		return "", err
	}
	if err := registerSessionForUser(ctx, payload.UserID, payload.ID); err != nil {
		_ = deleteOpaqueSession(ctx, payload.ID)
		return "", err
	}
	return payload.ID, nil
}

// endSessionByHandle ends the session of userID whose handle
// (auth.SessionHandle) is handle; auth.EndSession calls it.
func endSessionByHandle(ctx context.Context, userID, handle string) (bool, error) {
	for _, sid := range userSessionIDs(ctx, userID) {
		payload, err := findOpaqueSession(ctx, sid)
		if err != nil {
			return false, err
		}
		if payload == nil || payload.Ended != "" || auth.SessionHandle(payload.RefreshToken) != handle {
			continue
		}
		if strings.TrimSpace(payload.ID) == "" {
			payload.ID = sid
		}
		endOpaqueSession(ctx, *payload, "ended")
		return true, nil
	}
	return false, nil
}

// userSessionIDs lists the session ids filed for userID.
func userSessionIDs(ctx context.Context, userID string) []string {
	if strings.TrimSpace(userID) == "" {
		return nil
	}
	if authSessionStore != nil {
		sids, _ := readSessionList(ctx, userSessionsIndexKey(userID))
		if sets, ok := authSessionStore.(sessionSetStore); ok {
			members, _ := sets.SetMembers(ctx, userSessionSetKey(userID))
			sids = append(members, sids...)
		}
		return sids
	}
	authSessionMu.Lock()
	defer authSessionMu.Unlock()
	sids := make([]string, 0, len(authSessionByUser[userID]))
	for sid := range authSessionByUser[userID] {
		sids = append(sids, sid)
	}
	return sids
}

// sessionLiveByHandle: is the session of userID named handle still live
// (not ended, not past its deadlines, its refresh token valid)?
func sessionLiveByHandle(ctx context.Context, userID, handle string) (bool, error) {
	for _, sid := range userSessionIDs(ctx, userID) {
		payload, err := findOpaqueSession(ctx, sid)
		if err != nil {
			return false, err
		}
		if payload == nil || auth.SessionHandle(payload.RefreshToken) != handle {
			continue
		}
		alive, known := opaqueSessionAlive(ctx, sid)
		if !known || !alive {
			return false, nil
		}
		if authRefreshStore != nil {
			rec, err := authRefreshStore.Find(ctx, payload.RefreshToken)
			if err != nil {
				return false, err
			}
			if rec == nil || rec.Revoked || (!rec.ExpiresAt.IsZero() && time.Now().After(rec.ExpiresAt)) {
				return false, nil
			}
		}
		return true, nil
	}
	return false, nil
}

func init() {
	auth.RegisterSessionEnder(endSessionByHandle)
	auth.RegisterSessionProbe(sessionLiveByHandle)
}

// sessionStoreTimeout bounds each session-store call of a request.
const sessionStoreTimeout = 500 * time.Millisecond

// sessionGrace: when the session store cannot answer, a session this process
// verified in full (store record, refresh token, deadlines) at most this long
// ago is admitted. A short Redis outage then does not sign everybody out in
// the middle of an auction; a session revoked during the outage is refused
// once the store answers again (at most sessionGrace later).
const sessionGrace = 60 * time.Second

type verifiedSession struct {
	payload opaqueSessionPayload
	at      time.Time
}

var (
	verifiedSessionsMu sync.Mutex
	verifiedSessions   = map[string]verifiedSession{}
)

func rememberValidSession(sessionID string, payload *opaqueSessionPayload) {
	if payload == nil {
		return
	}
	now := time.Now()
	verifiedSessionsMu.Lock()
	defer verifiedSessionsMu.Unlock()
	verifiedSessions[sessionID] = verifiedSession{payload: *payload, at: now}
	if len(verifiedSessions) > 50000 {
		for id, v := range verifiedSessions {
			if now.Sub(v.at) > sessionGrace {
				delete(verifiedSessions, id)
			}
		}
	}
}

func forgetValidSession(sessionID string) {
	verifiedSessionsMu.Lock()
	delete(verifiedSessions, sessionID)
	verifiedSessionsMu.Unlock()
}

func recentValidSession(sessionID string, now time.Time) (*opaqueSessionPayload, bool) {
	verifiedSessionsMu.Lock()
	v, ok := verifiedSessions[sessionID]
	verifiedSessionsMu.Unlock()
	if !ok || now.Sub(v.at) > sessionGrace {
		return nil, false
	}
	if v.payload.ExpiresAt > 0 && now.Unix() >= v.payload.ExpiresAt {
		return nil, false
	}
	payload := v.payload
	slog.Warn("auth: session store unavailable; admitting a recently verified session", "age", now.Sub(v.at).Round(time.Second).String())
	return &payload, true
}

// resolveOpaqueSession returns the live session behind the request's cookie.
// Errors are typed: *sessionEndedError when the cookie names a session that
// is over (idle, expired, ended), *sessionStoreError when the store cannot
// answer, a plain error when there is no session cookie at all. With renew,
// a request that counts as activity moves the idle deadline.
func resolveOpaqueSession(r *http.Request, renew bool) (*opaqueSessionPayload, error) {
	if !opaqueSessionEnabled() {
		return nil, fmt.Errorf("opaque session mode is disabled")
	}
	sid, viaHeader := sessionCredential(r)
	if sid == "" {
		return nil, fmt.Errorf("missing session cookie")
	}
	// The session store gets sessionStoreTimeout, not the request's whole
	// deadline: a frozen Redis used to hold every signed-in request (a bid in
	// a live auction included) until the route timed out.
	ctx, cancelStore := context.WithTimeout(r.Context(), sessionStoreTimeout)
	defer cancelStore()
	now := time.Now()
	payload, err := findOpaqueSession(ctx, sid)
	if err != nil {
		if recent, ok := recentValidSession(sid, now); ok && (recent.Credential == authSessionCredentialHeader) == viaHeader {
			return recent, nil
		}
		return nil, &sessionStoreError{err: err}
	}
	if payload == nil {
		forgetValidSession(sid)
		return nil, &sessionEndedError{reason: "ended"}
	}
	if strings.TrimSpace(payload.ID) == "" {
		payload.ID = sid
	}
	if payload.Ended != "" {
		return nil, &sessionEndedError{reason: payload.Ended}
	}
	// A header session is only ever presented as the header, a cookie
	// session only as the cookie.
	if (payload.Credential == authSessionCredentialHeader) != viaHeader {
		return nil, &sessionEndedError{reason: "ended"}
	}
	if strings.TrimSpace(payload.RefreshToken) == "" || strings.TrimSpace(payload.UserID) == "" {
		_ = deleteOpaqueSession(ctx, payload.ID)
		return nil, &sessionEndedError{reason: "ended"}
	}
	if payload.ExpiresAt > 0 && now.Unix() >= payload.ExpiresAt {
		endOpaqueSession(ctx, *payload, "expired")
		return nil, &sessionEndedError{reason: "expired"}
	}
	idle := authSessionIdleTTL()
	if idle > 0 && payload.LastActiveAt > 0 && !now.Before(time.Unix(payload.LastActiveAt, 0).Add(idle)) {
		endOpaqueSession(ctx, *payload, "idle")
		return nil, &sessionEndedError{reason: "idle"}
	}
	if authRefreshStore == nil {
		return nil, &sessionStoreError{err: fmt.Errorf("opaque session store is not configured")}
	}
	rec, err := authRefreshStore.Find(ctx, payload.RefreshToken)
	if err != nil {
		if recent, ok := recentValidSession(sid, now); ok {
			return recent, nil
		}
		return nil, &sessionStoreError{err: err}
	}
	if rec == nil || rec.Revoked || (!rec.ExpiresAt.IsZero() && now.After(rec.ExpiresAt)) || rec.UserID != payload.UserID {
		// Revoked by logout-all or a password reset, or simply gone.
		unregisterSessionForUser(ctx, payload.UserID, payload.ID)
		_ = deleteOpaqueSession(ctx, payload.ID)
		return nil, &sessionEndedError{reason: "ended"}
	}
	// Sessions written before the idle deadline existed start their clock now.
	touch := payload.LastActiveAt == 0
	if renew && requestCountsAsActivity(r) && now.Sub(time.Unix(payload.LastActiveAt, 0)) >= authSessionTouchInterval(idle) {
		touch = true
	}
	if touch {
		payload.LastActiveAt = now.Unix()
		if err := saveOpaqueSession(ctx, *payload); err != nil {
			// The activity is not recorded this time; the session itself was
			// just verified, so the request goes on.
			slog.Warn("auth: session activity not saved", "error", err)
		}
	}
	rememberValidSession(sid, payload)
	return payload, nil
}

// readOpaqueSessionPayload is resolveOpaqueSession for a request that may
// renew the session.
func readOpaqueSessionPayload(r *http.Request) (*opaqueSessionPayload, error) {
	return resolveOpaqueSession(r, true)
}

// opaqueSessionAlive checks, without renewing anything, whether a session
// still admits requests. Long-lived connections poll it.
func opaqueSessionAlive(ctx context.Context, sessionID string) (alive bool, known bool) {
	payload, err := findOpaqueSession(ctx, sessionID)
	if err != nil {
		return true, false
	}
	if payload == nil || payload.Ended != "" {
		return false, true
	}
	now := time.Now()
	if payload.ExpiresAt > 0 && now.Unix() >= payload.ExpiresAt {
		return false, true
	}
	if idle := authSessionIdleTTL(); idle > 0 && payload.LastActiveAt > 0 && !now.Before(time.Unix(payload.LastActiveAt, 0).Add(idle)) {
		return false, true
	}
	return true, true
}

func authRefreshTokenFromRequest(r *http.Request) (string, error) {
	if opaqueSessionEnabled() {
		payload, err := readOpaqueSessionPayload(r)
		if err != nil {
			return "", err
		}
		return payload.RefreshToken, nil
	}
	c, err := r.Cookie(authRefreshCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return "", fmt.Errorf("missing refresh token cookie")
	}
	return c.Value, nil
}

func claimsFromOpaqueSession(payload *opaqueSessionPayload) map[string]any {
	return authClaimsFromContext(authContext{
		UserID:    payload.UserID,
		CompanyID: payload.CompanyID,
		Roles:     payload.Roles,
		Perms:     payload.Perms,
		Scopes:    payload.Scopes,
		Locale:    payload.Locale,
		Timezone:  payload.Timezone,
	})
}

func authClaimsFromCookieSession(r *http.Request) (map[string]any, error) {
	if opaqueSessionEnabled() {
		payload, err := readOpaqueSessionPayload(r)
		if err != nil {
			return nil, err
		}
		return claimsFromOpaqueSession(payload), nil
	}
	if c, cookieErr := r.Cookie(authAccessCookieName); cookieErr == nil && strings.TrimSpace(c.Value) != "" {
		return parseAndVerifyJWT(c.Value)
	}
	return nil, fmt.Errorf("missing access token cookie")
}

// writeSessionFailure answers a request whose cookie session could not be
// used. An ended session gets a code the client can tell apart from "never
// signed in"; the cookie stays so that other tabs get the same answer. A
// store failure is 503: nothing is known, so nothing is cleared.
func writeSessionFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	switch e := err.(type) {
	case *sessionStoreError:
		if errors.ClientGone(r) {
			// The lookup failed because the client left, not because the store
			// is down: nothing to report, nobody to answer (logged as 499).
			errors.WriteError(w, r, e.err)
			return true
		}
		slog.Warn("auth: session store unavailable", "error", e.err)
		errors.WriteError(w, r, errors.New(http.StatusServiceUnavailable, "SESSION_STORE_UNAVAILABLE", "The session could not be checked. Try again in a moment."))
		return true
	case *sessionEndedError:
		if e.reason == "idle" {
			errors.WriteError(w, r, errors.New(http.StatusUnauthorized, "SESSION_IDLE_TIMEOUT", "The session ended after a period of inactivity"))
		} else {
			errors.WriteError(w, r, errors.New(http.StatusUnauthorized, "SESSION_EXPIRED", "The session has ended"))
		}
		return true
	}
	return false
}

// Secure is the default, and plaintext is the exception that has to be asked
// for. It used to be the other way round: the cookie was Secure when the
// request said so, through r.TLS or an X-Forwarded-Proto header. Behind a
// TLS-terminating proxy r.TLS is always nil, so the whole thing rested on a
// header the proxy happens to set by default — and a proxy that stopped
// setting it would quietly start issuing session cookies without Secure over
// what is still HTTPS, with nothing failing to say so.
//
// Development over http://localhost still needs the cookie to work, so
// DEV_MODE keeps the old behaviour and nothing else does.
func authCookieSecure(r *http.Request) bool {
	if r != nil && r.TLS != nil {
		return true
	}
	if r != nil {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); strings.EqualFold(proto, "https") {
			return true
		}
	}
	if authCfg != nil && authCfg.DevMode {
		return false
	}
	return true
}

func authCookieMaxAge(ttl string, fallback time.Duration) int {
	if d, err := time.ParseDuration(strings.TrimSpace(ttl)); err == nil && d > 0 {
		return int(d.Seconds())
	}
	return int(fallback.Seconds())
}

// ErrSessionNotSaved answers a sign-in whose session the store did not take.
// The tokens were issued, but without a stored session the browser would get
// no cookie: answering 200 then looks like a sign-in that worked, and the next
// request is a silent 401. A 503 says what happened and the client tries again.
var ErrSessionNotSaved = errors.New(http.StatusServiceUnavailable, "SESSION_STORE_UNAVAILABLE", "the session could not be saved; please sign in again")

// sessionSaveAttempts and sessionSaveBackoff: a busy store gets three tries,
// 50 and 150 ms apart, each within sessionStoreTimeout.
var (
	sessionSaveAttempts = 3
	sessionSaveBackoff  = []time.Duration{50 * time.Millisecond, 150 * time.Millisecond}
)

// saveNewOpaqueSession stores a new session, retrying a failing store.
func saveNewOpaqueSession(ctx context.Context, payload opaqueSessionPayload) error {
	var err error
	for attempt := 0; attempt < sessionSaveAttempts; attempt++ {
		if attempt > 0 {
			wait := sessionSaveBackoff[len(sessionSaveBackoff)-1]
			if attempt-1 < len(sessionSaveBackoff) {
				wait = sessionSaveBackoff[attempt-1]
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
		storeCtx, cancel := context.WithTimeout(ctx, sessionStoreTimeout)
		err = saveOpaqueSession(storeCtx, payload)
		cancel()
		if err == nil {
			return nil
		}
	}
	return err
}

// writeAuthCookies puts the signed-in session on the response. A non-nil
// error means no cookie was set although tokens were issued: the caller must
// answer the error, never the success it was about to send.
func writeAuthCookies(w http.ResponseWriter, r *http.Request, accessToken, refreshToken string) error {
	accessTTL := "15m"
	refreshTTL := "168h"
	if authCfg != nil {
		if strings.TrimSpace(authCfg.JWTAccessTTL) != "" {
			accessTTL = authCfg.JWTAccessTTL
		}
		if strings.TrimSpace(authCfg.JWTRefreshTTL) != "" {
			refreshTTL = authCfg.JWTRefreshTTL
		}
	}
	if opaqueSessionEnabled() {
		// An answer without both tokens (a second-factor challenge, say)
		// signs nobody in: there is no session to write.
		if strings.TrimSpace(accessToken) == "" || strings.TrimSpace(refreshToken) == "" {
			return nil
		}
		payload, err := buildOpaqueSessionPayload(accessToken, refreshToken)
		if err != nil {
			slog.Error("auth: session not written: the issued access token does not verify", "error", err)
			return errors.New(http.StatusInternalServerError, "SESSION_NOT_WRITTEN", "the session could not be created")
		}
		payload.ID, err = generateOpaqueSessionID()
		if err != nil {
			slog.Error("auth: session not written: no session id", "error", err)
			return errors.New(http.StatusInternalServerError, "SESSION_NOT_WRITTEN", "the session could not be created")
		}
		// The new session is stored first: when the store fails, the old one
		// (if any) is still there and nothing is lost.
		if err := saveNewOpaqueSession(r.Context(), *payload); err != nil {
			slog.Error("auth: session store did not save a new session; answering 503 instead of a sign-in without a cookie",
				"user_id", payload.UserID, "attempts", sessionSaveAttempts, "error", err)
			return ErrSessionNotSaved
		}
		// A session out of the index would outlive logout-all: it is not
		// handed out.
		if err := registerSessionForUser(r.Context(), payload.UserID, payload.ID); err != nil {
			_ = deleteOpaqueSession(r.Context(), payload.ID)
			slog.Error("auth: session index did not take a new session; answering 503 instead of a sign-in logout-all could not end",
				"user_id", payload.UserID, "error", err)
			return ErrSessionNotSaved
		}
		// SID rotation: the session the request came with ends, the fresh SID
		// replaces it. Prevents session fixation and reflects refresh-token
		// rotation in the session store immediately.
		if existing, cookieErr := r.Cookie(authSessionCookieName); cookieErr == nil && strings.TrimSpace(existing.Value) != "" {
			oldSID := strings.TrimSpace(existing.Value)
			if oldSID != payload.ID {
				if oldPayload, _ := findOpaqueSession(r.Context(), oldSID); oldPayload != nil {
					unregisterSessionForUser(r.Context(), oldPayload.UserID, oldSID)
				}
				_ = deleteOpaqueSession(r.Context(), oldSID)
			}
		}
		http.SetCookie(w, &http.Cookie{
			Name:  authSessionCookieName,
			Value: payload.ID,
			Path:  "/",
			// The cookie outlives the session by the grace period so that the
			// server can still say why the session ended.
			MaxAge:   int((authSessionAbsoluteTTL() + sessionEndedGrace) / time.Second),
			HttpOnly: true,
			Secure:   authCookieSecure(r),
			SameSite: http.SameSiteLaxMode,
		})
		for _, legacyName := range []string{authAccessCookieName, authRefreshCookieName} {
			http.SetCookie(w, &http.Cookie{
				Name:     legacyName,
				Value:    "",
				Path:     "/",
				MaxAge:   -1,
				HttpOnly: true,
				Secure:   authCookieSecure(r),
				SameSite: http.SameSiteLaxMode,
			})
		}
		return nil
	}
	if strings.TrimSpace(accessToken) != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     authAccessCookieName,
			Value:    accessToken,
			Path:     "/",
			MaxAge:   authCookieMaxAge(accessTTL, 15*time.Minute),
			HttpOnly: true,
			Secure:   authCookieSecure(r),
			SameSite: http.SameSiteLaxMode,
		})
	}
	if strings.TrimSpace(refreshToken) != "" {
		http.SetCookie(w, &http.Cookie{
			Name:     authRefreshCookieName,
			Value:    refreshToken,
			Path:     "/",
			MaxAge:   authCookieMaxAge(refreshTTL, 7*24*time.Hour),
			HttpOnly: true,
			Secure:   authCookieSecure(r),
			SameSite: http.SameSiteLaxMode,
		})
	}
	return nil
}

// sessionRefreshToken returns the refresh token behind the request's session
// cookie (or the legacy refresh cookie), so logout can revoke it.
func sessionRefreshToken(r *http.Request) string {
	if r == nil {
		return ""
	}
	if opaqueSessionEnabled() {
		// A tab with a header session signs out of that session, never the
		// cookie one.
		if sid, viaHeader := sessionCredential(r); sid != "" {
			if payload, _ := findOpaqueSession(r.Context(), sid); payload != nil && (payload.Credential == authSessionCredentialHeader) == viaHeader {
				return payload.RefreshToken
			}
			if viaHeader {
				return ""
			}
		}
	}
	if cookie, err := r.Cookie(authRefreshCookieName); err == nil {
		return strings.TrimSpace(cookie.Value)
	}
	return ""
}

func clearAuthCookies(w http.ResponseWriter, r *http.Request) {
	// A request with a header session ends that session and leaves the
	// cookies alone: they belong to the browser's other tabs.
	if opaqueSessionEnabled() && r != nil {
		if sid, viaHeader := sessionCredential(r); viaHeader {
			if payload, _ := findOpaqueSession(r.Context(), sid); payload != nil && payload.Credential == authSessionCredentialHeader && payload.Ended == "" {
				if strings.TrimSpace(payload.ID) == "" {
					payload.ID = sid
				}
				endOpaqueSession(r.Context(), *payload, "ended")
			}
			return
		}
	}
	if opaqueSessionEnabled() && r != nil {
		if cookie, err := r.Cookie(authSessionCookieName); err == nil && strings.TrimSpace(cookie.Value) != "" {
			sid := strings.TrimSpace(cookie.Value)
			if payload, _ := findOpaqueSession(r.Context(), sid); payload != nil {
				unregisterSessionForUser(r.Context(), payload.UserID, sid)
			}
			_ = deleteOpaqueSession(r.Context(), sid)
		}
	}
	for _, name := range []string{authAccessCookieName, authRefreshCookieName, authSessionCookieName} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   authCookieSecure(r),
			SameSite: http.SameSiteLaxMode,
		})
	}
}

func tryRefreshCookieSession(w http.ResponseWriter, r *http.Request) (map[string]any, error) {
	if authCfg == nil || authRefreshStore == nil {
		return nil, fmt.Errorf("cookie auth refresh not configured")
	}
	accessCookie, err := r.Cookie(authAccessCookieName)
	if err != nil || strings.TrimSpace(accessCookie.Value) == "" {
		return nil, fmt.Errorf("missing access token cookie")
	}
	refreshCookie, err := r.Cookie(authRefreshCookieName)
	if err != nil || strings.TrimSpace(refreshCookie.Value) == "" {
		return nil, fmt.Errorf("missing refresh token cookie")
	}
	expiredClaims, err := parseAndVerifyJWTAllowExpired(accessCookie.Value)
	if err != nil {
		return nil, err
	}
	rec, err := authRefreshStore.Find(r.Context(), refreshCookie.Value)
	if err != nil {
		return nil, err
	}
	if rec == nil || rec.Revoked || (!rec.ExpiresAt.IsZero() && time.Now().After(rec.ExpiresAt)) {
		return nil, fmt.Errorf("refresh token invalid")
	}
	ac := authContextFromClaims(expiredClaims)
	if ac.UserID == "" || rec.UserID != ac.UserID {
		return nil, fmt.Errorf("refresh token user mismatch")
	}
	extraClaims := map[string]string{}
	if ac.Locale != "" {
		extraClaims["locale"] = ac.Locale
	}
	if ac.Timezone != "" {
		extraClaims["timezone"] = ac.Timezone
	}
	accessToken, err := auth.IssueAccessToken(authCfg, ac.UserID, ac.CompanyID, ac.Roles, ac.Perms, extraClaims)
	if err != nil {
		return nil, err
	}
	newRefreshToken := refreshCookie.Value
	if authCfg.JWTRotation {
		newRefreshToken, err = auth.IssueRefreshToken(authCfg, ac.UserID)
		if err != nil {
			return nil, err
		}
		exp := time.Now().Add(24 * time.Hour)
		if d, derr := time.ParseDuration(authCfg.JWTRefreshTTL); derr == nil && d > 0 {
			exp = time.Now().Add(d)
		}
		if err := authRefreshStore.Rotate(r.Context(), refreshCookie.Value, newRefreshToken, ac.UserID, exp); err != nil {
			return nil, err
		}
	}
	if err := writeAuthCookies(w, r, accessToken, newRefreshToken); err != nil {
		return nil, err
	}
	return parseAndVerifyJWT(accessToken)
}

func AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var claims map[string]any
		var err error
		var sessionErr error
		// The session behind the request, for reqctx.WithAuthSession. A bearer
		// token has no handle; its attributes are its own claims.
		var sessionHandle string
		var sessionAttrs map[string]string
		if cookieAuthEnabled() {
			if opaqueSessionEnabled() {
				var session *opaqueSessionPayload
				session, sessionErr = readOpaqueSessionPayload(r)
				if sessionErr == nil {
					claims = claimsFromOpaqueSession(session)
					writeSessionHeaders(w, session)
					sessionHandle = auth.SessionHandle(session.RefreshToken)
					sessionAttrs = session.Attrs
				}
				err = sessionErr
			} else {
				if c, cookieErr := r.Cookie(authAccessCookieName); cookieErr == nil && strings.TrimSpace(c.Value) != "" {
					claims, err = parseAndVerifyJWT(c.Value)
				}
				if err != nil || claims == nil {
					claims, err = tryRefreshCookieSession(w, r)
				}
			}
			if err != nil || claims == nil {
				if writeSessionFailure(w, r, sessionErr) {
					return
				}
				clearAuthCookies(w, r)
				errors.WriteError(w, r, errors.New(http.StatusUnauthorized, "Unauthorized", "Valid session cookie required"))
				return
			}
		} else {
			token := r.Header.Get("Authorization")
			if token == "" {
				token = r.URL.Query().Get("token")
			}
			if token == "" {
				errors.WriteError(w, r, errors.New(http.StatusUnauthorized, "Unauthorized", "JWT token required"))
				return
			}
			if strings.HasPrefix(strings.ToLower(token), "bearer ") {
				token = strings.TrimSpace(token[7:])
			}
			if token == "" {
				errors.WriteError(w, r, errors.New(http.StatusUnauthorized, "Unauthorized", "JWT token required"))
				return
			}
			claims, err = parseAndVerifyJWT(token)
			if err != nil {
				errors.WriteError(w, r, errors.New(http.StatusUnauthorized, "Unauthorized", "Invalid JWT"))
				return
			}
		}

		ac := authContextFromClaims(claims)
		if verifiedUserChecker != nil {
			ok, err := verifiedUserChecker(r.Context(), ac.UserID)
			if err != nil {
				// A checker that knows why the account may not proceed
				// (ErrAccountSuspended, ErrAccountClosed) says so; anything
				// else is a failure of the check itself.
				if pd, isProblem := err.(*errors.ProblemDetail); isProblem {
					errors.WriteError(w, r, pd)
					return
				}
				errors.WriteError(w, r, errors.New(http.StatusInternalServerError, "Internal Server Error", "verification check failed"))
				return
			}
			if !ok {
				errors.WriteError(w, r, errors.New(http.StatusForbidden, "EMAIL_NOT_VERIFIED", "email is not verified"))
				return
			}
		}
		if moduleAccessChecker != nil && ac.CompanyID != "" {
			allowed, module, err := moduleAccessChecker(r.Context(), ac.CompanyID, r.URL.Path)
			if err != nil {
				errors.WriteError(w, r, errors.New(http.StatusInternalServerError, "Internal Server Error", "module check failed"))
				return
			}
			if !allowed {
				// Named, because support reads this: the company switched the
				// module off, nobody lost a permission.
				errors.WriteError(w, r, errors.New(http.StatusForbidden, "MODULE_DISABLED", "the "+module+" module is switched off for this company"))
				return
			}
		}
		localeToSet := ac.Locale
		if localeToSet == "" {
			if al := r.Header.Get("Accept-Language"); al != "" {
				// Take the first language tag before comma or semicolon
				localeToSet = strings.SplitN(strings.SplitN(al, ",", 2)[0], ";", 2)[0]
				localeToSet = strings.TrimSpace(localeToSet)
			}
		}
		rCtx := r.Context()
		if localeToSet != "" {
			rCtx = reqctx.WithLocale(rCtx, localeToSet)
		}
		if ac.Timezone != "" {
			rCtx = reqctx.WithTimezone(rCtx, ac.Timezone)
		}
		if sessionHandle == "" && sessionAttrs == nil {
			sessionAttrs = sessionAttrsFromClaims(claims)
		}
		rCtx = reqctx.WithAuthSession(rCtx, sessionHandle, sessionAttrs)
		ctx := context.WithValue(rCtx, authContextKey{}, ac)
		if sessionWriteRecorder == nil || len(sessionAttrs) == 0 || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r.WithContext(ctx))
			return
		}
		sw := &gateStatusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r.WithContext(ctx))
		status := sw.status
		if status == 0 {
			status = http.StatusOK
		}
		sessionWriteRecorder(ctx, SessionWrite{Method: r.Method, Path: r.URL.Path, Status: errors.ObservedStatus(r, status), UserID: ac.UserID, CompanyID: ac.CompanyID, SessionHandle: sessionHandle})
	})
}

func CurrentUserID(r *http.Request) string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok {
		return ac.UserID
	}
	return ""
}

func CurrentCompanyID(r *http.Request) string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok {
		return ac.CompanyID
	}
	return ""
}

func CurrentRoles(r *http.Request) []string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok {
		return ac.Roles
	}
	return nil
}

func CurrentPermissions(r *http.Request) []string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok {
		return ac.Perms
	}
	return nil
}

func CurrentScopes(r *http.Request) []string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok {
		return ac.Scopes
	}
	return nil
}

func CurrentRole(r *http.Request) string {
	roles := CurrentRoles(r)
	if len(roles) > 0 {
		return roles[0]
	}
	return ""
}

func CurrentLocale(r *http.Request) string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok && ac.Locale != "" {
		return ac.Locale
	}
	return reqctx.Locale(r.Context())
}

func CurrentTimezone(r *http.Request) string {
	if ac, ok := r.Context().Value(authContextKey{}).(authContext); ok && ac.Timezone != "" {
		return ac.Timezone
	}
	return reqctx.Timezone(r.Context())
}

func RequirePermission(perm string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, p := range CurrentPermissions(r) {
				if p == perm {
					next.ServeHTTP(w, r)
					return
				}
			}
			if role := CurrentRole(r); role != "" && rbac.CheckPermission(role, perm) {
				next.ServeHTTP(w, r)
				return
			}
			errors.WriteError(w, r, errors.New(http.StatusForbidden, "Forbidden", "Insufficient permissions"))
		})
	}
}

func RequireRoles(roles []string) func(http.Handler) http.Handler {
	return RequireRolesRight(roles, "")
}

// RequireRolesRight is RequireRoles for a route that also needs a right
// (auth.right, e.g. a console right): the project's role access checker
// (CheckRoleAccess) gets it and decides.
func RequireRolesRight(roles []string, right string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current := CurrentRoles(r)
			if len(current) == 0 {
				role := CurrentRole(r)
				if role != "" {
					current = []string{role}
				}
			}
			for _, allowed := range roles {
				for _, role := range current {
					if role != allowed {
						continue
					}
					// Holding the role is necessary, not always sufficient.
					if roleAccessChecker != nil {
						ok, reason, err := roleAccessChecker(r.Context(), CurrentUserID(r), role, right)
						if err != nil {
							errors.WriteError(w, r, errors.New(http.StatusInternalServerError, "Internal Server Error", "role check failed"))
							return
						}
						if !ok {
							errors.WriteError(w, r, errors.New(http.StatusForbidden, "ROLE_CONDITION_UNMET", reason))
							return
						}
					}
					next.ServeHTTP(w, r)
					return
				}
			}
			errors.WriteError(w, r, errors.New(http.StatusForbidden, "Forbidden", "Insufficient role"))
		})
	}
}

func RequireScopeMiddleware(scopes []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			current := CurrentScopes(r)
			for _, required := range scopes {
				for _, s := range current {
					if s == required {
						next.ServeHTTP(w, r)
						return
					}
				}
			}
			errors.WriteError(w, r, errors.New(http.StatusForbidden, "Forbidden", "Insufficient scope: "+strings.Join(scopes, " or ")+" required"))
		})
	}
}

func parseAndVerifyJWT(token string) (map[string]any, error) {
	return parseAndVerifyJWTWithOptions(token, false)
}

func parseAndVerifyJWTAllowExpired(token string) (map[string]any, error) {
	return parseAndVerifyJWTWithOptions(token, true)
}

func parseAndVerifyJWTWithOptions(token string, allowExpired bool) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, fmt.Errorf("invalid token format")
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, err
	}
	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}

	var header map[string]any
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return nil, err
	}
	if alg, _ := header["alg"].(string); alg != authAlg {
		return nil, fmt.Errorf("invalid alg")
	}

	signed := []byte(parts[0] + "." + parts[1])
	hash := sha256.Sum256(signed)

	switch authAlg {
	case "RS256":
		if authRSAPublicKey == nil {
			return nil, fmt.Errorf("rsa key not configured")
		}
		if err := rsa.VerifyPKCS1v15(authRSAPublicKey, crypto.SHA256, hash[:], signature); err != nil {
			return nil, err
		}
	case "ES256":
		if authECDSAPublicKey == nil {
			return nil, fmt.Errorf("ecdsa key not configured")
		}
		if len(signature) != 64 {
			return nil, fmt.Errorf("invalid ecdsa signature")
		}
		r := new(big.Int).SetBytes(signature[:32])
		s := new(big.Int).SetBytes(signature[32:])
		if !ecdsa.Verify(authECDSAPublicKey, hash[:], r, s) {
			return nil, fmt.Errorf("invalid ecdsa signature")
		}
	case "HS256":
		if len(authHMACSecret) == 0 {
			return nil, fmt.Errorf("hmac key not configured")
		}
		mac := hmac.New(sha256.New, authHMACSecret)
		mac.Write(signed)
		expected := mac.Sum(nil)
		if subtle.ConstantTimeCompare(expected, signature) != 1 {
			return nil, fmt.Errorf("invalid signature")
		}
	default:
		return nil, fmt.Errorf("unsupported alg")
	}

	var claims map[string]any
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return nil, err
	}

	if authIssuer != "" {
		if iss, _ := claims["iss"].(string); iss != authIssuer {
			return nil, fmt.Errorf("invalid issuer")
		}
	}
	if authAudience != "" {
		if !hasAudience(claims, authAudience) {
			return nil, fmt.Errorf("invalid audience")
		}
	}
	if !allowExpired && !validateTimes(claims) {
		return nil, fmt.Errorf("token expired or not valid yet")
	}
	return claims, nil
}

func parseRSAPublicKey(pemStr string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, fmt.Errorf("invalid PEM")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not RSA public key")
	}
	return rsaPub, nil
}

func parseECPublicKey(pemStr string) (*ecdsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, fmt.Errorf("invalid PEM")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	ecPub, ok := pub.(*ecdsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("not EC public key")
	}
	return ecPub, nil
}

func hasAudience(claims map[string]any, aud string) bool {
	if aud == "" {
		return true
	}
	switch v := claims["aud"].(type) {
	case string:
		return v == aud
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == aud {
				return true
			}
		}
	}
	return false
}

func validateTimes(claims map[string]any) bool {
	now := time.Now().Unix()
	if exp, ok := getNumericClaim(claims, "exp"); ok && now > exp {
		return false
	}
	if nbf, ok := getNumericClaim(claims, "nbf"); ok && now < nbf {
		return false
	}
	return true
}

func getNumericClaim(claims map[string]any, key string) (int64, bool) {
	v, ok := claims[key]
	if !ok || v == nil {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case json.Number:
		i, err := t.Int64()
		if err == nil {
			return i, true
		}
	}
	return 0, false
}

func getStringClaim(claims map[string]any, key string) string {
	if key == "" {
		return ""
	}
	v, ok := claims[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case fmt.Stringer:
		return t.String()
	default:
		return ""
	}
}

func getStringSliceClaim(claims map[string]any, key string) []string {
	if key == "" {
		return nil
	}
	v, ok := claims[key]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case []string:
		return t
	case []interface{}:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		if t == "" {
			return nil
		}
		return []string{t}
	default:
		return nil
	}
}

func CacheMiddleware(ttl string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ttl != "" {
				w.Header().Set("Cache-Control", "public, max-age="+ttl)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// realClientIP extracts the real client IP honoring reverse-proxy headers.
func realClientIP(r *http.Request) string {
	// The ingress appends the address it saw to X-Forwarded-For, so only the
	// last entry is trustworthy; earlier entries are whatever the client sent
	// and would let it pick a fresh rate-limit bucket per request.
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			if ip := strings.TrimSpace(parts[i]); ip != "" {
				return ip
			}
		}
	}
	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return strings.TrimSpace(xri)
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return ip
}

type rateState struct {
	windowStart time.Time
	count       int
}

type windowState struct {
	mu      sync.Mutex
	count   int
	resetAt time.Time
}

var (
	rateMu   sync.Mutex
	rateByIP = map[string]*rateState{}
	// rateLimitScopes numbers RateLimitMiddleware instances, one per route.
	rateLimitScopes atomic.Int64
	windowByKey     sync.Map
	redisClient     *redis.Client
)

// rateLimitIncr counts a hit and makes sure the counter expires, in one
// script: INCR followed by a separate EXPIRE left a key without a TTL whenever
// the second call failed or the process stopped in between, and such a key
// never reset — the client stayed limited for good. The TTL is (re)set
// whenever the key has none, which also heals keys left behind that way.
var rateLimitIncr = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) < 0 then
	redis.call('PEXPIRE', KEYS[1], ARGV[1])
end
return count
`)

// Redis counters are shared by the replicas, but a limiter must never be the
// reason a request waits: each call gets rateRedisTimeout, and after a failure
// the limiter counts in process memory for rateRedisBackoff (per replica, so
// the limits are looser for a moment, never stricter). Without it a frozen
// Redis held every request for the client's own read timeouts — bids hung for
// ~10 s and live auctions closed for want of bids (2026-10-05 resilience run).
const (
	rateRedisTimeout = 100 * time.Millisecond
	rateRedisBackoff = 5 * time.Second
)

var rateRedisDownUntil atomic.Int64

func rateRedisUsable() bool {
	return redisClient != nil && time.Now().UnixNano() >= rateRedisDownUntil.Load()
}

func noteRateRedisFailure() {
	rateRedisDownUntil.Store(time.Now().Add(rateRedisBackoff).UnixNano())
}

func rateRedisCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), rateRedisTimeout)
}

// rateLimitSweepAt is when the in-memory limiter state was last swept.
var rateLimitSweepAt atomic.Int64

// sweepRateLimitState forgets in-memory counters whose window has ended, at
// most once a minute. Without it every client key the process ever saw kept
// its entry (and, for the window quotas, its mutex) for the life of the
// process.
func sweepRateLimitState(now time.Time) {
	last := rateLimitSweepAt.Load()
	if now.UnixNano()-last < int64(time.Minute) || !rateLimitSweepAt.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	SweepRateLimitState(now)
}

// SweepRateLimitState forgets every in-memory limiter entry whose window has
// ended by now. The middleware calls it at most once a minute.
func SweepRateLimitState(now time.Time) {
	rateMu.Lock()
	for key, state := range rateByIP {
		if now.Sub(state.windowStart) >= time.Second {
			delete(rateByIP, key)
		}
	}
	rateMu.Unlock()
	windowByKey.Range(func(key, value any) bool {
		if ws, ok := value.(*windowState); ok {
			ws.mu.Lock()
			expired := now.After(ws.resetAt)
			ws.mu.Unlock()
			if expired {
				windowByKey.CompareAndDelete(key, value)
			}
		}
		return true
	})
}

// RateLimitStateSize reports how many in-memory limiter entries exist, for
// tests and diagnostics.
func RateLimitStateSize() int {
	rateMu.Lock()
	n := len(rateByIP)
	rateMu.Unlock()
	windowByKey.Range(func(any, any) bool {
		n++
		return true
	})
	return n
}

func SetRedisClient(c *redis.Client) {
	redisClient = c
	// authMode is "opaque_session_cookie": wire the session + refresh stores from the
	// same Redis client, otherwise every cookie-authenticated request 401s
	// ("Valid session cookie required") because the opaque session can never resolve.
	if c != nil {
		if authSessionStore == nil {
			authSessionStore = statestoreredis.New(c)
		}
		if authRefreshStore == nil {
			authRefreshStore = authredis.NewStore(c)
		}
	}
}

// RateLimitMiddleware enforces per-IP rate limiting at two levels
// (RateLimitByMiddleware does the same per user or company):
//   - rps/burst : per-second token-bucket (Redis when available, in-memory fallback)
//   - windowSecs/windowLimit : fixed-window quota (e.g. 10 builds/hour)
//     windowLimit=0 disables the window check.
//
// Every call gets its own counters: routes register in a fixed order, so the
// scope number is the same in every replica, and a strict limit on one route
// never spends the allowance of another route from the same client.
// A whole test suite, or a developer's own machine, is one address making the
// requests of a hundred users, so limits meant to stop an attacker stop the
// run instead. Setting RATE_LIMIT_DISABLED=true turns them off for that case.
// It is read once, at startup, and it belongs nowhere near production: the
// limits are the only thing standing between the login route and a password
// guesser.
var rateLimitDisabled = strings.EqualFold(strings.TrimSpace(os.Getenv("RATE_LIMIT_DISABLED")), "true")

func init() {
	if rateLimitDisabled {
		// Said loudly, every start, so that a setting meant for a test run
		// cannot sit unnoticed in a deployment.
		slog.Warn("RATE_LIMIT_DISABLED is set: every rate limit is off, including the ones protecting login. This must never be set in production.")
	}
}

func RateLimitMiddleware(rps, burst, windowSecs, windowLimit int) func(http.Handler) http.Handler {
	return rateLimitMiddleware(rps, burst, windowSecs, windowLimit, realClientIP)
}

// RateLimitByMiddleware is RateLimitMiddleware with a budget per identity
// instead of per address, so colleagues behind one office NAT do not share
// (and cannot exhaust) each other's allowance. key is "user" (the
// authenticated user id) or "company" (the company id, then the user id).
// It must run after AuthMiddleware; a request without an identity falls back
// to its address. Counters live where RateLimitMiddleware's do: Redis when
// SetRedisClient was called (shared by every replica), process memory
// otherwise.
func RateLimitByMiddleware(key string, rps, burst, windowSecs, windowLimit int) func(http.Handler) http.Handler {
	return rateLimitMiddleware(rps, burst, windowSecs, windowLimit, rateLimitIdentity(key))
}

// rateLimitIdentity returns the bucket name for a keyed limit. Identity
// buckets carry a "u:" / "c:" prefix so they can never meet an address.
func rateLimitIdentity(key string) func(*http.Request) string {
	return func(r *http.Request) string {
		if key == "company" {
			if id := CurrentCompanyID(r); id != "" {
				return "c:" + id
			}
		}
		if key == "user" || key == "company" {
			if id := CurrentUserID(r); id != "" {
				return "u:" + id
			}
		}
		return realClientIP(r)
	}
}

// writeRateLimited answers 429 with Retry-After in whole seconds (at least
// one), so a client can say "try again in 12 minutes" instead of guessing.
func writeRateLimited(w http.ResponseWriter, r *http.Request, wait time.Duration) {
	seconds := int((wait + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", fmt.Sprintf("%d", seconds))
	errors.WriteError(w, r, errors.New(http.StatusTooManyRequests, "Too Many Requests", "Rate limit exceeded"))
}

func rateLimitMiddleware(rps, burst, windowSecs, windowLimit int, bucketOf func(*http.Request) string) func(http.Handler) http.Handler {
	max := rps
	if burst > max {
		max = burst
	}
	scope := rateLimitScopes.Add(1)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rateLimitDisabled {
				next.ServeHTTP(w, r)
				return
			}
			clientKey := fmt.Sprintf("%d:%s", scope, bucketOf(r))
			now := time.Now()
			useRedis := rateRedisUsable()
			if !useRedis {
				sweepRateLimitState(now)
			}

			// ---- per-second RPS check ----
			if max > 0 {
				counted := false
				if useRedis {
					key := fmt.Sprintf("rate:rps:%d:%s", max, clientKey)
					ctx, cancel := rateRedisCtx()
					// Start the one-second window on its first request only;
					// refreshing the expiry on every hit kept a busy counter
					// alive, so the limit became "N requests without a pause".
					count, err := rateLimitIncr.Run(ctx, redisClient, []string{key}, time.Second.Milliseconds()).Int64()
					cancel()
					if err == nil {
						counted = true
						if int(count) > max {
							writeRateLimited(w, r, time.Second)
							return
						}
					} else {
						noteRateRedisFailure()
					}
				}
				if !counted {
					rateMu.Lock()
					state, ok := rateByIP[clientKey]
					if !ok {
						state = &rateState{windowStart: now}
						rateByIP[clientKey] = state
					}
					if now.Sub(state.windowStart) >= time.Second {
						state.windowStart = now
						state.count = 0
					}
					state.count++
					over := state.count > max
					rateMu.Unlock()
					if over {
						writeRateLimited(w, r, time.Second)
						return
					}
				}
			}

			// ---- fixed-window quota check (e.g. hourly build limit) ----
			if windowSecs > 0 && windowLimit > 0 {
				windowDur := time.Duration(windowSecs) * time.Second
				wkey := fmt.Sprintf("rate:win:%d:%s", windowSecs, clientKey)
				counted := false
				if useRedis && rateRedisUsable() {
					ctx, cancel := rateRedisCtx()
					count, err := rateLimitIncr.Run(ctx, redisClient, []string{wkey}, windowDur.Milliseconds()).Int64()
					if err == nil {
						counted = true
						if int(count) > windowLimit {
							// The client is told how long the window still runs,
							// not how long it is: an hour-long quota tripped at
							// minute 50 lifts in ten minutes.
							wait := windowDur
							if ttl, ttlErr := redisClient.PTTL(ctx, wkey).Result(); ttlErr == nil && ttl > 0 {
								wait = ttl
							}
							cancel()
							writeRateLimited(w, r, wait)
							return
						}
					} else {
						noteRateRedisFailure()
					}
					cancel()
				}
				if !counted {
					v, _ := windowByKey.LoadOrStore(wkey, &windowState{resetAt: now.Add(windowDur)})
					ws := v.(*windowState)
					ws.mu.Lock()
					if now.After(ws.resetAt) {
						ws.count = 0
						ws.resetAt = now.Add(windowDur)
					}
					ws.count++
					over := ws.count > windowLimit
					wait := ws.resetAt.Sub(now)
					ws.mu.Unlock()
					if over {
						writeRateLimited(w, r, wait)
						return
					}
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// TimeoutMiddleware wraps handler with a timeout context.
// Uses Go's http.TimeoutHandler for proper timeout handling. The stdlib answers
// 503 in two different cases: the route's deadline ran out (a real timeout,
// with the body below) and the client went away (an empty 503 nobody
// receives). The second is recorded as 499 instead, and a real timeout tells
// the client when to retry.
func TimeoutMiddleware(timeout string) func(http.Handler) http.Handler {
	d, err := time.ParseDuration(timeout)
	if err != nil || d <= 0 {
		d = 30 * time.Second // default timeout
	}
	return func(next http.Handler) http.Handler {
		th := http.TimeoutHandler(next, d, `{"type":"about:blank","title":"Gateway Timeout","status":504,"detail":"Request timed out"}`)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			deadline := time.Now().Add(d)
			// The handler writes into TimeoutHandler's buffer, which cannot be
			// unwrapped: the outcome watcher travels in the context instead.
			if n := errors.FindFaultNoter(w); n != nil {
				r = r.WithContext(errors.WithFaultNoter(r.Context(), n))
			}
			th.ServeHTTP(&timeoutStatusWriter{ResponseWriter: w, r: r, deadline: deadline}, r)
		})
	}
}

// timeoutStatusWriter sits between http.TimeoutHandler and the real writer
// (TimeoutHandler only calls Header, WriteHeader and Write on it).
type timeoutStatusWriter struct {
	http.ResponseWriter
	r *http.Request
	// After it, a 503 is TimeoutHandler's own: the route never answered in time.
	deadline time.Time
}

func (tw *timeoutStatusWriter) WriteHeader(code int) {
	if code == http.StatusServiceUnavailable {
		if errors.ClientGone(tw.r) {
			code = errors.StatusClientClosedRequest
		} else {
			if !tw.deadline.IsZero() && !time.Now().Before(tw.deadline) {
				// The route's deadline ran out while it still waited (a stalled
				// database, a lock): a dependency fault for the watchdog.
				errors.NoteFault(tw.ResponseWriter, tw.r, errors.FaultDependency)
			}
			if tw.Header().Get("Retry-After") == "" {
				tw.Header().Set("Retry-After", errors.RetryAfterSeconds)
			}
		}
	}
	tw.ResponseWriter.WriteHeader(code)
}

func IdempotencyMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get("Idempotency-Key")
			if key == "" {
				errors.WriteError(w, r, errors.New(http.StatusBadRequest, "Bad Request", "Idempotency-Key required"))
				return
			}
			if rateRedisUsable() {
				ctx, cancel := rateRedisCtx()
				ok, err := redisClient.SetNX(ctx, "idem:"+key, "1", time.Hour).Result()
				cancel()
				if err != nil {
					noteRateRedisFailure()
				} else if !ok {
					errors.WriteError(w, r, errors.New(http.StatusConflict, "Conflict", "Duplicate request"))
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *statusResponseWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// The headers that cost nothing and close off whole classes of attack: no
// MIME sniffing (an uploaded file that claims to be a PNG cannot be run as a
// script), no framing (clickjacking), and no full URL handed to third parties
// in the Referer. HSTS is deliberately absent — it belongs to whatever
// terminates TLS in front of this process, which is the only thing that knows
// the deployment really is HTTPS-only.
func SecurityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		header.Set("Cross-Origin-Opener-Policy", "same-origin")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

// SameOriginMiddleware refuses a state-changing request that a browser made
// from somewhere else, when the only thing authenticating it is a cookie.
//
// SameSite=Lax already stops the classic form post, and it is doing real work.
// But it is one setting, in the browser, decided by defaults that vary and
// change; it says nothing about a sibling subdomain; and if the session cookie
// ever has to relax to SameSite=None for an embed, the whole defence is gone
// with no other line behind it. This is that other line, on our side, where we
// can see it.
//
// It deliberately does not apply to requests carrying an Authorization header:
// those are API clients and integrations, which send no ambient cookie and so
// cannot be made to act on somebody else's behalf by a web page. A request
// with no Origin at all is likewise not a browser doing this.
func SameOriginMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		// A bearer request carries its own credential, not the browser's. With
		// opaque sessions a bearer header admits nothing (the request rides
		// the cookie like any other), so it exempts nothing either.
		if !opaqueSessionEnabled() && strings.TrimSpace(r.Header.Get("Authorization")) != "" {
			next.ServeHTTP(w, r)
			return
		}
		// Only a request carrying ambient credentials can be forged this way.
		// A public endpoint holding its own token in the body — a shop cart, a
		// share link — sends no cookie, so a page elsewhere gains nothing by
		// making the call, and refusing it would break embeds for no reason.
		if !hasAmbientSessionCookie(r) {
			next.ServeHTTP(w, r)
			return
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			// Fall back to the Referer: older browsers omit Origin on some
			// same-origin requests, and a cross-site post carries one either way.
			if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
				if parsed, err := url.Parse(referer); err == nil && parsed.Host != "" {
					origin = parsed.Scheme + "://" + parsed.Host
				}
			}
		}
		if origin == "" || originIsAllowed(origin, r) {
			next.ServeHTTP(w, r)
			return
		}
		errors.WriteError(w, r, errors.New(http.StatusForbidden, "CROSS_ORIGIN_REFUSED", "this request came from another site"))
	})
}

// hasAmbientSessionCookie reports whether the browser would attach credentials
// to this request by itself — which is the only situation a cross-site write
// can exploit.
func hasAmbientSessionCookie(r *http.Request) bool {
	for _, name := range []string{authSessionCookieName, authAccessCookieName, authRefreshCookieName} {
		if name == "" {
			continue
		}
		if c, err := r.Cookie(name); err == nil && strings.TrimSpace(c.Value) != "" {
			return true
		}
	}
	return false
}

// originIsAllowed accepts the origins CORS accepts, plus the host the request
// arrived on — which is what a same-origin request looks like when the app and
// the API are served together.
func originIsAllowed(origin string, r *http.Request) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	if strings.EqualFold(parsed.Host, r.Host) {
		return true
	}
	raw := strings.TrimSpace(os.Getenv("CORS_ORIGINS"))
	if raw == "" {
		return false
	}
	for _, allowed := range strings.Split(raw, ",") {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		if allowed == "*" || strings.EqualFold(allowed, origin) {
			return true
		}
		if candidate, cerr := url.Parse(allowed); cerr == nil && candidate.Host != "" && strings.EqualFold(candidate.Host, parsed.Host) {
			return true
		}
	}
	return false
}

// Carries the caller's address, User-Agent and Accept header into the context so the service
// layer can record them. It runs before authentication, because a failed login
// is exactly the event worth knowing the address of.
func ClientContextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := reqctx.WithClient(r.Context(), realClientIP(r), r.UserAgent())
		ctx = reqctx.WithAccept(ctx, r.Header.Get("Accept"))
		ctx = reqctx.WithWebhookSignature(ctx, webhookSignatureHeader(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func MaxBodySizeMiddleware(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > limit {
				errors.WriteError(w, r, errors.New(http.StatusRequestEntityTooLarge, "Payload Too Large", fmt.Sprintf("Request body too large (max %d bytes)", limit)))
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, r)
		})
	}
}

func CircuitBreakerMiddleware(threshold int, timeout string, halfOpenMax int) func(http.Handler) http.Handler {
	d, err := time.ParseDuration(timeout)
	if err != nil {
		d = 30 * time.Second
	}
	breaker := circuitbreaker.NewBreaker(threshold, d, halfOpenMax)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !breaker.Allow() {
				w.Header().Set("Retry-After", fmt.Sprintf("%d", int(d.Seconds())))
				errors.WriteError(w, r, errors.New(http.StatusServiceUnavailable, "Service Unavailable", "Circuit breaker is open"))
				return
			}

			sw := &statusResponseWriter{ResponseWriter: w}
			next.ServeHTTP(sw, r)

			if breakerCountsFailure(sw.status) {
				breaker.RecordFailure()
			} else {
				breaker.RecordSuccess()
			}
		})
	}
}

// breakerCountsFailure says whether a response is the kind of failure a
// circuit breaker exists for: the route broke (500), a dependency answered
// badly (502) or took too long (504). A 503 is the service itself saying a
// dependency is unavailable or unconfigured (a malware scanner without
// CLAMD_ADDR, a full concurrency limit): it already fails fast with its own
// code, so counting it would only replace that code with "Circuit breaker is
// open" and keep the route closed for everyone after the dependency is back.
// It counts as a success so a half-open breaker still closes.
func breakerCountsFailure(status int) bool {
	return status >= 500 && status != http.StatusServiceUnavailable
}

// ConcurrencyMiddleware limits simultaneous in-flight requests via a buffered-channel semaphore.
// When the limit is reached new requests get 503 Service Unavailable immediately (no queuing).
// This is true backpressure: fast fail instead of queuing → prevents latency cascade.
func ConcurrencyMiddleware(n int) func(http.Handler) http.Handler {
	sem := make(chan struct{}, n)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
				next.ServeHTTP(w, r)
			default:
				concurrencyShed.WithLabelValues(func() string {
					if route, _ := requestRoute(r); route != "" {
						return route
					}
					return "unmatched"
				}()).Inc()
				errors.WriteError(w, r, errors.New(http.StatusServiceUnavailable,
					"Service Unavailable", "Server is at capacity, please retry later"))
			}
		})
	}
}

// SingleflightMiddleware collapses identical in-flight GET requests into one handler call.
// All waiting callers get the same response — reduces load on DB/cache by orders of magnitude.
// Each call to SingleflightMiddleware() creates an independent group (one per route).
func SingleflightMiddleware() func(http.Handler) http.Handler {
	var group singleflight.Group
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			type captured struct {
				status  int
				body    []byte
				headers http.Header
			}
			v, _, _ := group.Do(r.URL.RequestURI(), func() (any, error) {
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				res := rec.Result()
				body, _ := io.ReadAll(res.Body)
				return &captured{status: res.StatusCode, body: body, headers: res.Header}, nil
			})
			res := v.(*captured)
			for k, vs := range res.headers {
				for _, hv := range vs {
					w.Header().Add(k, hv)
				}
			}
			w.WriteHeader(res.status)
			_, _ = w.Write(res.body)
		})
	}
}

// RetryMiddleware retries safe methods (GET/HEAD) on transient errors with exponential backoff + jitter.
// Uses httptest.ResponseRecorder to buffer the response so it can be replayed on retry.
func RetryMiddleware(maxAttempts, baseDelayMS int, retryStatuses []int) func(http.Handler) http.Handler {
	isRetryable := func(code int) bool {
		for _, s := range retryStatuses {
			if s == code {
				return true
			}
		}
		return false
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			delay := time.Duration(baseDelayMS) * time.Millisecond
			var lastStatus int
			var lastBody []byte
			var lastHeaders http.Header
			for attempt := 0; attempt < maxAttempts; attempt++ {
				rec := httptest.NewRecorder()
				next.ServeHTTP(rec, r)
				res := rec.Result()
				lastStatus = res.StatusCode
				lastBody, _ = io.ReadAll(res.Body)
				lastHeaders = res.Header
				if !isRetryable(lastStatus) || attempt == maxAttempts-1 {
					break
				}
				jitter := time.Duration(rand.Intn(50)) * time.Millisecond
				time.Sleep(delay + jitter)
				delay *= 2
			}
			for k, vs := range lastHeaders {
				for _, hv := range vs {
					w.Header().Add(k, hv)
				}
			}
			w.WriteHeader(lastStatus)
			_, _ = w.Write(lastBody)
		})
	}
}
