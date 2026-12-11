package emitter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
)

func emitCommon(t *testing.T, auth *normalizer.AuthDef) string {
	t.Helper()
	tmp := t.TempDir()
	em := New(tmp, "", "templates")
	if err := em.EmitHTTPCommon(auth); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(tmp, "internal", "transport", "http", "common.go"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The cookie branch of AuthMiddleware: from the opaque-session lookup to the
// pure-JWT branch (`} else {` of cookieAuthEnabled).
func cookieAuthBranch(t *testing.T, common string) string {
	t.Helper()
	body := handlerBody(t, common, "AuthMiddleware")
	start := strings.Index(body, "if cookieAuthEnabled() {")
	end := strings.Index(body, "\n\t\t} else {\n\t\t\ttoken := r.Header.Get(\"Authorization\")")
	if start < 0 || end < start {
		t.Fatalf("AuthMiddleware has no cookie branch:\n%s", body)
	}
	return body[start:end]
}

// A JWT never stands in for an opaque session, whatever bearer_fallback says
// (the normalizer refuses the combination; the template does not rely on it).
// A cookie mode never reads a credential from the URL.
func TestEmitHTTPCommon_SessionAuthTakesNoJWTFromTheURLOrBesideOpaqueSessions(t *testing.T) {
	t.Parallel()

	opaque := cookieAuthBranch(t, emitCommon(t, &normalizer.AuthDef{Mode: "opaque_session_cookie", BearerFallback: true}))
	for _, refused := range []string{`r.Header.Get("Authorization")`, `r.URL.Query().Get("token")`, "parseAndVerifyJWT(token)"} {
		if strings.Contains(opaque, refused) {
			t.Fatalf("opaque sessions: AuthMiddleware still reads %s:\n%s", refused, opaque)
		}
	}
	web := cookieAuthBranch(t, emitCommon(t, &normalizer.AuthDef{Mode: "web_session_cookie", BearerFallback: true}))
	if !strings.Contains(web, `r.Header.Get("Authorization")`) {
		t.Fatalf("web_session_cookie with bearer_fallback keeps the Authorization header:\n%s", web)
	}
	if strings.Contains(web, `r.URL.Query().Get("token")`) {
		t.Fatalf("web_session_cookie reads a JWT from ?token=:\n%s", web)
	}
}

// The ticket path, the ticket store and the session lookup that puts a
// redeemed ticket first; the handshake's query parameter is gone.
func TestEmitHTTPCommon_WSTicket(t *testing.T) {
	t.Parallel()

	common := emitCommon(t, &normalizer.AuthDef{Mode: "opaque_session_cookie", WSTicketPath: "/api/auth/ws-ticket"})
	for _, want := range []string{
		`authWSTicketPath = "/api/auth/ws-ticket"`,
		"func issueWSTicket(",
		"func takeWSTicket(",
		"Take(ctx context.Context, key string) ([]byte, error)",
		"r.Context().Value(wsTicketSessionKey{}).(wsTicketSession)",
	} {
		if !strings.Contains(common, want) {
			t.Fatalf("generated common.go is missing %q", want)
		}
	}
	if strings.Contains(common, "authSessionQueryParam") || strings.Contains(common, `"auth_session"`) {
		t.Fatal("the header session is still read from the URL")
	}
	wsCommon := readTemplateFile(t, "websocket_common.tmpl")
	for _, want := range []string{"func wsRedeemTicket(", "func RegisterWSTicketRoute("} {
		if !strings.Contains(wsCommon, want) {
			t.Fatalf("websocket_common.tmpl is missing %q", want)
		}
	}
	ws := readTemplateFile(t, "websocket.tmpl")
	if !strings.Contains(ws, "wsRedeemTicket(w, r)") {
		t.Fatal("a WebSocket handler must redeem the handshake's ticket first")
	}
	services := readTemplateFile(t, "main_server/services.tmpl")
	if !strings.Contains(services, "transport.RegisterWSTicketRoute(r)") {
		t.Fatal("main must register the ticket route")
	}
	if !strings.Contains(readTemplateFile(t, "statestore_redis.tmpl"), "GetDel(") {
		t.Fatal("the Redis state store must take a ticket in one step (GETDEL)")
	}
}

func loginSchema() *ir.Schema {
	tokenFields := []ir.Field{
		{Name: "accessToken", Type: ir.TypeRef{Kind: ir.KindString}},
		{Name: "refreshToken", Type: ir.TypeRef{Kind: ir.KindString}},
	}
	return &ir.Schema{
		Services: []ir.Service{{
			Name: "Auth",
			Methods: []ir.Method{{
				Name:   "LoginUser",
				Input:  &ir.Entity{Name: "LoginUserRequest", Fields: []ir.Field{{Name: "email", Type: ir.TypeRef{Kind: ir.KindString}}}},
				Output: &ir.Entity{Name: "LoginUserResponse", Fields: tokenFields},
			}},
		}},
		Endpoints: []ir.Endpoint{{Method: "POST", Path: "/api/auth/login", Service: "Auth", RPC: "LoginUser"}},
	}
}

// An opaque session is the sid cookie: the answer that started it keeps the
// token pair server-side. web_session_cookie still answers with it.
func TestEmitHTTP_OpaqueSessionAnswerCarriesNoTokens(t *testing.T) {
	t.Parallel()

	login := func(mode string) string {
		root := t.TempDir()
		em := New(root, filepath.Join(root, "sdk"), "templates")
		schema := loginSchema()
		if err := em.EmitServiceFromIR(schema); err != nil {
			t.Fatal(err)
		}
		auth := &normalizer.AuthDef{Mode: mode, LoginOp: "LoginUser", LoginAccessField: "accessToken", LoginRefreshField: "refreshToken"}
		if err := em.EmitHTTPFromIR(schema, auth); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(root, "internal", "transport", "http", "auth.go"))
		if err != nil {
			t.Fatal(err)
		}
		return handlerBody(t, string(data), "handlerLoginUser")
	}
	opaque := login("opaque_session_cookie")
	cookie := strings.Index(opaque, "writeAuthCookies(w, r, resp.AccessToken, resp.RefreshToken)")
	blank := strings.Index(opaque, `resp.AccessToken = ""`)
	if cookie < 0 || blank < cookie || !strings.Contains(opaque, `resp.RefreshToken = ""`) {
		t.Fatalf("opaque sessions: the tokens must be blanked after the cookie is written:\n%s", opaque)
	}
	if web := login("web_session_cookie"); strings.Contains(web, `resp.AccessToken = ""`) {
		t.Fatalf("web_session_cookie keeps its answer:\n%s", web)
	}
}

// The SDK opens a socket of a header session with a ticket and never puts the
// session into the URL.
func TestEmitFrontendSDK_WebSocketTicket(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	em := New("", tmp, "templates")
	em.Version = "0.1.0"
	em.InfraValues = map[string]any{normalizer.InfraKeyAuth: &normalizer.AuthDef{Mode: "opaque_session_cookie", WSTicketPath: "/api/auth/ws-ticket"}}
	services := []ir.Service{{Name: "Chat", Methods: []ir.Method{{Name: "StreamAppEvents", Input: &ir.Entity{Name: "StreamAppEventsRequest"}, Output: &ir.Entity{Name: "StreamAppEventsResponse"}}}}}
	endpoints := []ir.Endpoint{{Method: "WS", Path: "/ws/app", Service: "Chat", RPC: "StreamAppEvents", Messages: []string{"ChatListUpdated"}}}
	if err := em.EmitFrontendSDK(nil, services, endpoints, []ir.Event{{Name: "ChatListUpdated"}}, nil, nil); err != nil {
		t.Fatal(err)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(tmp, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	websocket, authStore := read("websocket.ts"), read("auth-store.ts")
	for _, want := range []string{
		"export const WS_TICKET_PATH = '/api/auth/ws-ticket';",
		"export const webSocketUrlWithTicket = async (url: string): Promise<string> => {",
		"url = await webSocketUrlWithTicket(this.url);",
		"this.ws = new WebSocket(url);",
		"if (error instanceof WebSocketSessionEndedError) {",
	} {
		if !strings.Contains(websocket, want) {
			t.Fatalf("websocket.ts is missing %q:\n%s", want, websocket)
		}
	}
	for _, text := range []string{websocket, authStore} {
		if strings.Contains(text, "auth_session") || strings.Contains(text, "withHeaderAuthSession") {
			t.Fatal("the SDK still puts the header session into a socket's URL")
		}
	}
}
