package main

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// sessionCredentialsAuthCUE: an opaque-session project with a cookie login, a
// header session (support access) and logout-all.
const sessionCredentialsAuthCUE = `package infra

#Auth: {
	service: "auth"
	jwt: {
		mode: "opaque_session_cookie"
		alg:  "HS256"
		tokens: {access_ttl: "15m", refresh_ttl: "168h", store: "redis"}
		ops: {
			login: {op: "LoginUser", access_field: "accessToken", refresh_field: "refreshToken"}
			logout_all: {op: "LogoutAllSessions"}
			sessions: support: {op: "ExchangeSupportCode", access_field: "accessToken", refresh_field: "refreshToken", credential: "header", session_field: "sessionToken"}
		}
	}
}
`

const sessionCredentialsAPICUE = `package api

LoginUser: {
	service: "auth"
	input: {email: string}
	output: {accessToken: string, refreshToken: string}
	flow: [{action: "mapping.Assign", to: "resp.AccessToken", value: "req.Email"}]
}

ExchangeSupportCode: {
	service: "auth"
	input: {code: string}
	output: {sessionToken: string, accessToken: string, refreshToken: string}
	flow: [{action: "mapping.Assign", to: "resp.AccessToken", value: "req.Code"}]
}

LogoutAllSessions: {
	service: "auth"
	input: {userID: string}
	output: {ok: bool}
	flow: [{action: "mapping.Assign", to: "resp.Ok", value: "true"}]
}

WhoAmI: {
	service: "auth"
	input: {userID: string}
	output: {userID: string}
	flow: [{action: "mapping.Assign", to: "resp.UserID", value: "req.UserID"}]
}

CheckRoomAccess: {
	service: "auth"
	input: {roomID: string, userID: string}
	output: {allowed: bool}
	flow: [{action: "mapping.Assign", to: "resp.Allowed", value: "req.UserID != \"\""}]
}

StreamMe: {
	service: "auth"
	input: {userID: string}
	output: {}
	flow: [{action: "logic.Check", condition: "req.UserID != \"\"", throw: "userId is required"}]
}

StreamRoom: {
	service: "auth"
	input: {roomID: string}
	output: {}
	flow: [{action: "logic.Check", condition: "req.RoomID != \"\"", throw: "roomId is required"}]
}

HTTP: {
	LoginUser: {method: "POST", path: "/auth/login", auth: {public: true, reason: "sign-in"}}
	ExchangeSupportCode: {method: "POST", path: "/auth/support", auth: {public: true, reason: "one-time support code"}}
	LogoutAllSessions: {method: "POST", path: "/auth/logout-all", auth: {type: "jwt", inject: ["userId"]}}
	WhoAmI: {method: "GET", path: "/me", auth: {type: "jwt", inject: ["userId"]}}
	CheckRoomAccess: {method: "POST", path: "/rooms/check", auth: {type: "jwt", inject: ["userId"]}}
	StreamMe: {method: "WS", path: "/ws/me", room: "userId", auth: {type: "jwt", inject: ["userId"]}}
	StreamRoom: {method: "WS", path: "/ws/rooms/{roomId}", room: "roomId", auth: {type: "jwt", check: "CheckRoomAccess", inject: ["userId"]}}
}
`

// sessionCredentialsFixture is shared by the generated tests: a session store
// whose clock the test moves, a refresh-token store, an auth service stub and
// helpers to sign in and to open sockets.
const sessionCredentialsFixture = `package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/example/credapp/internal/config"
	"github.com/example/credapp/internal/pkg/auth"
	"github.com/example/credapp/internal/port"
)

// clockStore is the session store: a map whose keys expire on a clock the
// test moves.
type clockStore struct {
	mu   sync.Mutex
	now  time.Time
	data map[string][]byte
	exp  map[string]time.Time
}

func newClockStore() *clockStore {
	return &clockStore{now: time.Now(), data: map[string][]byte{}, exp: map[string]time.Time{}}
}

func (s *clockStore) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.exp[key]; ok && !s.now.Before(e) {
		delete(s.data, key)
		delete(s.exp, key)
	}
	return s.data[key], nil
}

func (s *clockStore) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
	if ttl > 0 {
		s.exp[key] = s.now.Add(ttl)
	} else {
		delete(s.exp, key)
	}
	return nil
}

func (s *clockStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	delete(s.exp, key)
	return nil
}

func (s *clockStore) advance(d time.Duration) {
	s.mu.Lock()
	s.now = s.now.Add(d)
	s.mu.Unlock()
}

type refreshStore struct {
	mu   sync.Mutex
	recs map[string]*port.RefreshTokenRecord
}

func (s *refreshStore) Save(_ context.Context, token, userID string, expiresAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recs[token] = &port.RefreshTokenRecord{Token: token, UserID: userID, ExpiresAt: expiresAt}
	return nil
}

func (s *refreshStore) Rotate(ctx context.Context, oldToken, newToken, userID string, expiresAt time.Time) error {
	_ = s.Revoke(ctx, oldToken)
	return s.Save(ctx, newToken, userID, expiresAt)
}

func (s *refreshStore) Revoke(_ context.Context, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec := s.recs[token]; rec != nil {
		rec.Revoked = true
	}
	return nil
}

func (s *refreshStore) RevokeAll(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.recs {
		if rec.UserID == userID {
			rec.Revoked = true
		}
	}
	return nil
}

func (s *refreshStore) Find(_ context.Context, token string) (*port.RefreshTokenRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if rec := s.recs[token]; rec != nil {
		cp := *rec
		return &cp, nil
	}
	return nil, nil
}

// authStub issues the token pair it holds per user and records whom the
// room check was asked about.
type authStub struct {
	port.Auth
	cfg     *config.Config
	t       *testing.T
	refresh *refreshStore
	mu      sync.Mutex
	checked []string
}

func (a *authStub) pair(userID string) (string, string) {
	access, err := auth.IssueAccessToken(a.cfg, userID, "c-"+userID, []string{"owner"}, nil)
	if err != nil {
		a.t.Fatal(err)
	}
	refresh := "refresh-" + userID + "-" + time.Now().Format("150405.000000000")
	_ = a.refresh.Save(context.Background(), refresh, userID, time.Now().Add(time.Hour))
	return access, refresh
}

func (a *authStub) LoginUser(_ context.Context, req port.LoginUserRequest) (port.LoginUserResponse, error) {
	access, refresh := a.pair(req.Email)
	return port.LoginUserResponse{AccessToken: access, RefreshToken: refresh}, nil
}

func (a *authStub) ExchangeSupportCode(_ context.Context, req port.ExchangeSupportCodeRequest) (port.ExchangeSupportCodeResponse, error) {
	access, refresh := a.pair(req.Code)
	return port.ExchangeSupportCodeResponse{AccessToken: access, RefreshToken: refresh}, nil
}

func (a *authStub) LogoutAllSessions(context.Context, port.LogoutAllSessionsRequest) (port.LogoutAllSessionsResponse, error) {
	return port.LogoutAllSessionsResponse{Ok: true}, nil
}

func (a *authStub) WhoAmI(_ context.Context, req port.WhoAmIRequest) (port.WhoAmIResponse, error) {
	return port.WhoAmIResponse{UserID: req.UserID}, nil
}

func (a *authStub) CheckRoomAccess(_ context.Context, req port.CheckRoomAccessRequest) (port.CheckRoomAccessResponse, error) {
	a.mu.Lock()
	a.checked = append(a.checked, req.UserID)
	a.mu.Unlock()
	return port.CheckRoomAccessResponse{Allowed: req.UserID != ""}, nil
}

func (a *authStub) lastChecked() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.checked) == 0 {
		return ""
	}
	return a.checked[len(a.checked)-1]
}

type credFixture struct {
	t        *testing.T
	cfg      *config.Config
	sessions *clockStore
	stub     *authStub
	router   chi.Router
	srv      *httptest.Server
}

func newCredFixture(t *testing.T) *credFixture {
	t.Helper()
	cfg := &config.Config{JWTAlg: "HS256", JWTPrivateKey: "cred-test-secret-cred-test-secret", JWTAccessTTL: "15m", JWTRefreshTTL: "168h"}
	if err := SetAuthConfigFromConfig(cfg); err != nil {
		t.Fatal(err)
	}
	f := &credFixture{t: t, cfg: cfg, sessions: newClockStore()}
	refresh := &refreshStore{recs: map[string]*port.RefreshTokenRecord{}}
	SetAuthSessionStore(f.sessions)
	SetAuthRefreshStore(refresh)
	t.Cleanup(func() {
		SetAuthSessionStore(nil)
		SetAuthRefreshStore(nil)
	})
	f.stub = &authStub{cfg: cfg, t: t, refresh: refresh}
	r := chi.NewRouter()
	RegisterAuthRoutes(r, f.stub)
	RegisterAuthWSRoutes(r, f.stub)
	f.router = r
	return f
}

// serve starts the HTTP server for socket tests (after every route is on).
func (f *credFixture) serve() {
	f.srv = httptest.NewServer(f.router)
	f.t.Cleanup(f.srv.Close)
}

func (f *credFixture) do(method, path, body string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, vs := range header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// login signs userID in over the cookie and returns the sid and the answer.
func (f *credFixture) login(userID string) (string, map[string]any) {
	rec := f.do(http.MethodPost, "/auth/login", ` + "`" + `{"email":"` + "`" + `+userID+` + "`" + `"}` + "`" + `, nil)
	if rec.Code != http.StatusOK {
		f.t.Fatalf("login %s: %d %s", userID, rec.Code, rec.Body.String())
	}
	var sid string
	for _, c := range rec.Result().Cookies() {
		if c.Name == authSessionCookieName && c.MaxAge > 0 {
			sid = c.Value
		}
	}
	if sid == "" {
		f.t.Fatalf("login %s: no session cookie", userID)
	}
	body := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return sid, body
}

// support starts a header session for userID and returns its id.
func (f *credFixture) support(userID string) string {
	rec := f.do(http.MethodPost, "/auth/support", ` + "`" + `{"code":"` + "`" + `+userID+` + "`" + `"}` + "`" + `, nil)
	var body struct {
		SessionToken string ` + "`json:\"sessionToken\"`" + `
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.SessionToken == "" {
		f.t.Fatalf("support session %s: %d %s", userID, rec.Code, rec.Body.String())
	}
	return body.SessionToken
}

func cookieHeader(sid string) http.Header {
	return http.Header{"Cookie": {authSessionCookieName + "=" + sid}}
}

// stolenJWT is the access token the session of userID was issued with, as a
// thief would hold it.
func (f *credFixture) stolenJWT(userID string) string {
	access, err := auth.IssueAccessToken(f.cfg, userID, "c-"+userID, []string{"owner"}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	return access
}

// dial opens a socket; status is the handshake's HTTP status.
func (f *credFixture) dial(path string, header http.Header) (*websocket.Conn, int) {
	url := "ws" + strings.TrimPrefix(f.srv.URL, "http") + path
	conn, resp, err := websocket.DefaultDialer.Dial(url, header)
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	if err != nil {
		return nil, status
	}
	f.t.Cleanup(func() { conn.Close() })
	return conn, status
}

// admitted: the socket stays open instead of being closed at once (the server
// sends nothing to an admitted socket; a refused one gets a close frame). It
// takes dial's results as they come.
func admitted(conn *websocket.Conn, _ int) (bool, int) {
	if conn == nil {
		return false, 0
	}
	_ = conn.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
	_, _, err := conn.ReadMessage()
	if ce, ok := err.(*websocket.CloseError); ok {
		return false, ce.Code
	}
	if ne, ok := err.(interface{ Timeout() bool }); ok && ne.Timeout() {
		return true, 0
	}
	return false, -1
}
`

// sessionCredentialsTest: in opaque-session mode only a live session admits a
// request. A JWT (stolen, or simply still within its 15 minutes) is refused on
// HTTP and on sockets, in a header, in ?token= or in a socket's auth frame;
// the session id never travels in a URL; the login answer carries no token.
const sessionCredentialsTest = `package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSessionLoginAnswerCarriesNoTokens(t *testing.T) {
	f := newCredFixture(t)
	sid, body := f.login("u1")
	if body["accessToken"] != "" || body["refreshToken"] != "" {
		t.Fatalf("the login answer carries the token pair: %v", body)
	}
	rec := f.do(http.MethodGet, "/me", "", cookieHeader(sid))
	var me struct {
		UserID string ` + "`json:\"userID\"`" + `
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &me) != nil || me.UserID != "u1" {
		t.Fatalf("the cookie session: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSessionRevokedSessionRefusesStillValidJWT(t *testing.T) {
	f := newCredFixture(t)
	sid, _ := f.login("u1")
	jwt := f.stolenJWT("u1")

	// Not even before the revocation: a JWT is no session credential.
	for name, req := range map[string]struct {
		path   string
		header http.Header
	}{
		"bearer":       {"/me", http.Header{"Authorization": {"Bearer " + jwt}}},
		"query token":  {"/me?token=" + jwt, nil},
		"query bearer": {"/me?token=Bearer%20" + jwt, nil},
	} {
		if rec := f.do(http.MethodGet, req.path, "", req.header); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d %s, want 401", name, rec.Code, rec.Body.String())
		}
	}

	RevokeAllUserSessions(t.Context(), httptestRecorder(), httpRequest(), "u1")
	if rec := f.do(http.MethodGet, "/me", "", cookieHeader(sid)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked cookie session: %d %s", rec.Code, rec.Body.String())
	}
	header := cookieHeader(sid)
	header.Set("Authorization", "Bearer "+jwt)
	if rec := f.do(http.MethodGet, "/me", "", header); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session + still-valid JWT: %d %s, want 401", rec.Code, rec.Body.String())
	}
}

func TestSessionSocketsRefuseJWTs(t *testing.T) {
	f := newCredFixture(t)
	f.serve()
	sid, _ := f.login("u1")
	jwt := f.stolenJWT("u1")

	// The cookie session opens both sockets.
	if ok, code := admitted(f.dial("/ws/me", cookieHeader(sid))); !ok {
		t.Fatalf("cookie session on /ws/me: closed with %d", code)
	}
	if conn, status := f.dial("/ws/rooms/r1", cookieHeader(sid)); conn == nil || f.stub.lastChecked() != "u1" {
		t.Fatalf("cookie session on a checked room: status %d, checked %q", status, f.stub.lastChecked())
	}

	RevokeAllUserSessions(t.Context(), httptestRecorder(), httpRequest(), "u1")

	// ?token= on a plain room.
	if ok, _ := admitted(f.dial("/ws/me?token="+jwt, nil)); ok {
		t.Fatal("?token= opened a socket")
	}
	// The auth frame of a plain room.
	conn, _ := f.dial("/ws/me", nil)
	if conn != nil {
		_ = conn.WriteJSON(map[string]string{"type": "auth", "token": jwt})
	}
	if ok, _ := admitted(conn, 0); ok {
		t.Fatal("a JWT in the auth frame opened a socket")
	}
	// A checked room runs its check on the handshake: Bearer and ?token=.
	if conn, status := f.dial("/ws/rooms/r1", http.Header{"Authorization": {"Bearer " + jwt}}); conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("Bearer on a checked room: status %d, want 401", status)
	}
	if conn, status := f.dial("/ws/rooms/r1?token="+jwt, nil); conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("?token= on a checked room: status %d, want 401", status)
	}
	// The revoked cookie itself.
	if conn, status := f.dial("/ws/rooms/r1", cookieHeader(sid)); conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("revoked cookie on a checked room: status %d, want 401", status)
	}
}

// A bearer header is no credential beside opaque sessions, so it no longer
// exempts a cookie-carrying write from the Origin check: a page elsewhere
// (allowed by a loose CORS rule to set headers) gains nothing by adding one.
func TestSessionBearerDoesNotExemptTheCookieFromTheOriginCheck(t *testing.T) {
	f := newCredFixture(t)
	sid, _ := f.login("u1")
	h := SameOriginMiddleware(f.router)
	write := func(header http.Header) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/auth/logout-all", strings.NewReader("{}"))
		for k, vs := range header {
			req.Header[k] = vs
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	forged := cookieHeader(sid)
	forged.Set("Origin", "https://evil.example")
	forged.Set("Authorization", "Bearer anything")
	if rec := write(forged); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "CROSS_ORIGIN_REFUSED") {
		t.Fatalf("a cross-site cookie write with a bearer header: %d %s", rec.Code, rec.Body.String())
	}
	if rec := write(cookieHeader(sid)); rec.Code == http.StatusForbidden {
		t.Fatalf("a cookie write without Origin (non-browser client): %d %s", rec.Code, rec.Body.String())
	}
}

func TestSessionIDNeverInTheURL(t *testing.T) {
	f := newCredFixture(t)
	f.serve()
	headerSession := f.support("u2")

	// The header session works as the header…
	if rec := f.do(http.MethodGet, "/me", "", http.Header{"X-Auth-Session": {headerSession}}); rec.Code != http.StatusOK {
		t.Fatalf("header session as the header: %d %s", rec.Code, rec.Body.String())
	}
	// …and nowhere in a URL: not on a request, not on a socket.
	if rec := f.do(http.MethodGet, "/me?auth_session="+headerSession, "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("?auth_session= on a request: %d", rec.Code)
	}
	if ok, _ := admitted(f.dial("/ws/me?auth_session="+headerSession, nil)); ok {
		t.Fatal("?auth_session= opened a plain socket")
	}
	if conn, status := f.dial("/ws/rooms/r1?auth_session="+headerSession, nil); conn != nil {
		t.Fatalf("?auth_session= opened a checked room (status %d)", status)
	}
}
`

// sessionCredentialsHelpers: a recorder and request for RevokeAllUserSessions,
// which clears the cookies of the response it is given.
const sessionCredentialsHelpers = `package http

import (
	"net/http"
	"net/http/httptest"
)

func httptestRecorder() *httptest.ResponseRecorder { return httptest.NewRecorder() }

func httpRequest() *http.Request { return httptest.NewRequest(http.MethodPost, "/auth/logout-all", nil) }
`

// wsTicketTest: a tab whose session cannot ride the handshake (a header
// session; the browser sends only cookies) trades it for a ticket: random,
// single-use, good for one socket of that session for 30 seconds, and no
// credential anywhere else.
const wsTicketTest = `package http

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func (f *credFixture) ticket(header http.Header) (string, int) {
	rec := f.do(http.MethodPost, authWSTicketPath, "{}", header)
	var body struct {
		Ticket string ` + "`json:\"ticket\"`" + `
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Ticket, rec.Code
}

func newTicketFixture(t *testing.T) *credFixture {
	f := newCredFixture(t)
	RegisterWSTicketRoute(f.router)
	f.serve()
	return f
}

func TestWSTicketOpensOneSocketOfItsSession(t *testing.T) {
	f := newTicketFixture(t)
	adminCookie, _ := f.login("admin")
	supportTab := f.support("u2")

	if _, code := f.ticket(nil); code != http.StatusUnauthorized {
		t.Fatalf("a ticket without a session: %d, want 401", code)
	}
	// The support tab trades its header session for a ticket. The socket is
	// the header session's (u2), not the cookie's (admin) that the browser
	// sends along.
	ticket, code := f.ticket(http.Header{"X-Auth-Session": {supportTab}})
	if code != http.StatusOK || ticket == "" || strings.Contains(ticket, supportTab) {
		t.Fatalf("ticket: %d %q", code, ticket)
	}
	if conn, status := f.dial("/ws/rooms/r1?ws_ticket="+ticket, cookieHeader(adminCookie)); conn == nil || f.stub.lastChecked() != "u2" {
		t.Fatalf("ticket on a checked room: status %d, checked as %q, want u2", status, f.stub.lastChecked())
	}
	// Spent.
	if conn, status := f.dial("/ws/rooms/r1?ws_ticket="+ticket, cookieHeader(adminCookie)); conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("a spent ticket: status %d, want 401", status)
	}
	if ok, _ := admitted(f.dial("/ws/me?ws_ticket="+ticket, nil)); ok {
		t.Fatal("a spent ticket opened a plain socket")
	}
	// A fresh one opens a plain socket.
	ticket, _ = f.ticket(http.Header{"X-Auth-Session": {supportTab}})
	if ok, code := admitted(f.dial("/ws/me?ws_ticket="+ticket, nil)); !ok {
		t.Fatalf("a fresh ticket on a plain socket: closed with %d", code)
	}
}

func TestWSTicketExpires(t *testing.T) {
	f := newTicketFixture(t)
	sid, _ := f.login("u1")
	ticket, code := f.ticket(cookieHeader(sid))
	if code != http.StatusOK || ticket == "" {
		t.Fatalf("ticket of a cookie session: %d", code)
	}
	f.sessions.advance(31 * time.Second)
	if conn, status := f.dial("/ws/rooms/r1?ws_ticket="+ticket, nil); conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("an expired ticket: status %d, want 401", status)
	}
}

func TestWSTicketDiesWithItsSession(t *testing.T) {
	f := newTicketFixture(t)
	sid, _ := f.login("u1")
	ticket, _ := f.ticket(cookieHeader(sid))
	RevokeAllUserSessions(t.Context(), httptestRecorder(), httpRequest(), "u1")
	if conn, status := f.dial("/ws/rooms/r1?ws_ticket="+ticket, nil); conn != nil || status != http.StatusUnauthorized {
		t.Fatalf("a ticket of an ended session: status %d, want 401", status)
	}
}

func TestWSTicketIsNoSessionCredential(t *testing.T) {
	f := newTicketFixture(t)
	sid, _ := f.login("u1")
	ticket, _ := f.ticket(cookieHeader(sid))
	for name, header := range map[string]http.Header{
		"query":  nil,
		"header": {"X-Auth-Session": {ticket}},
		"cookie": cookieHeader(ticket),
		"bearer": {"Authorization": {"Bearer " + ticket}},
	} {
		if rec := f.do(http.MethodGet, "/me?ws_ticket="+ticket, "", header); rec.Code != http.StatusUnauthorized {
			t.Fatalf("ticket as a request credential (%s): %d", name, rec.Code)
		}
	}
	if _, code := f.ticket(http.Header{"X-Auth-Session": {ticket}}); code != http.StatusUnauthorized {
		t.Fatalf("a ticket bought with a ticket: %d", code)
	}
	// None of that spent it.
	if conn, status := f.dial("/ws/rooms/r1?ws_ticket="+ticket, nil); conn == nil {
		t.Fatalf("the ticket after the refused uses: status %d", status)
	}
}

func TestWSTicketRedeemedOnceUnderRace(t *testing.T) {
	f := newTicketFixture(t)
	sid, _ := f.login("u1")
	ticket, _ := f.ticket(cookieHeader(sid))
	var wg sync.WaitGroup
	var mu sync.Mutex
	opened := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if conn, _ := f.dial("/ws/rooms/r1?ws_ticket="+ticket, nil); conn != nil {
				mu.Lock()
				opened++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if opened != 1 {
		t.Fatalf("one ticket opened %d sockets, want 1", opened)
	}
}
`

func buildSessionCredentialsProject(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("builds and tests a generated project")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	projectDir := filepath.Join(t.TempDir(), "credapp")
	if err := initFromTemplate(initTemplateOptions{
		TemplateName: "saas",
		TargetDir:    projectDir,
		ProjectName:  "credapp",
		Lang:         "go",
		DB:           "postgres",
		ModulePath:   "github.com/example/credapp",
		Force:        true,
	}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(projectDir, "cue", "infra", "auth.cue"), sessionCredentialsAuthCUE)
	writeTestFile(t, filepath.Join(projectDir, "cue", "api", "session.cue"), sessionCredentialsAPICUE)
	if err := runBuild([]string{projectDir, "--mode=in_place", "--backend-dir=.", "--skip-go-verify", "--skip-frontend"}); err != nil {
		t.Fatalf("build: %v", err)
	}
	transport := filepath.Join(projectDir, "internal", "transport", "http")
	writeTestFile(t, filepath.Join(transport, "cred_fixture_test.go"), sessionCredentialsFixture)
	writeTestFile(t, filepath.Join(transport, "cred_helpers_test.go"), sessionCredentialsHelpers)
	return projectDir
}

// The audit of dealingi-back (2026-12): in opaque-session mode AuthMiddleware
// fell back to a JWT in Authorization or ?token=, and sockets took a JWT from
// Authorization, ?token= or the auth frame. A stolen access token kept working
// for its 15 minutes after logout-all, a password change, an idle timeout or a
// suspension; ?token= and ?auth_session= put credentials into proxy logs; the
// login answer handed the token pair to page script.
func TestOpaqueSessionsAdmitOnlyLiveSessions(t *testing.T) {
	projectDir := buildSessionCredentialsProject(t)
	writeTestFile(t, filepath.Join(projectDir, "internal", "transport", "http", "cred_session_test.go"), sessionCredentialsTest)
	runGoOffline(t, projectDir, "github.com/example/credapp", "test", "-count=1", "-run", "TestSession", "./internal/transport/http/")
}

func TestWebSocketTicketIsSingleUseAndExpires(t *testing.T) {
	projectDir := buildSessionCredentialsProject(t)
	writeTestFile(t, filepath.Join(projectDir, "internal", "transport", "http", "cred_ticket_test.go"), wsTicketTest)
	runGoOffline(t, projectDir, "github.com/example/credapp", "test", "-count=1", "-run", "TestWSTicket", "./internal/transport/http/")
}
