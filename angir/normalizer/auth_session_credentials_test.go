package normalizer

import (
	"strings"
	"testing"
)

// With opaque sessions the session store is the only judge of a request: a
// bearer JWT accepted next to it outlives logout-all, a password change, the
// idle timeout and a suspension for its whole lifetime. bearer_fallback is
// refused there; the other modes keep it.
func TestExtractAuth_OpaqueSessionsRefuseBearerFallback(t *testing.T) {
	t.Parallel()

	_, err := extractAuthFrom(t, `mode: "opaque_session_cookie", bearer_fallback: true`)
	if err == nil || !strings.Contains(err.Error(), "bearer_fallback") || !strings.Contains(err.Error(), "opaque_session_cookie") {
		t.Fatalf("err = %v, want bearer_fallback refused with opaque_session_cookie", err)
	}
	for _, jwt := range []string{
		`mode: "opaque_session_cookie"`,
		`mode: "opaque_session_cookie", bearer_fallback: false`,
		`mode: "web_session_cookie", bearer_fallback: true`,
	} {
		auth, err := extractAuthFrom(t, jwt)
		if err != nil {
			t.Fatalf("%s: %v", jwt, err)
		}
		if strings.Contains(jwt, "web_session_cookie") != auth.BearerFallback {
			t.Fatalf("%s: BearerFallback = %v", jwt, auth.BearerFallback)
		}
	}
}

// The WebSocket ticket route (a tab whose session cannot ride the handshake
// trades it for a single-use ticket) defaults to /auth/ws-ticket.
func TestExtractAuth_WSTicketPath(t *testing.T) {
	t.Parallel()

	for jwt, want := range map[string]string{
		`mode: "opaque_session_cookie"`:                                        "/auth/ws-ticket",
		`mode: "opaque_session_cookie", ws_ticket_path: "/api/auth/ws-ticket"`: "/api/auth/ws-ticket",
		`mode: "web_session_cookie"`:                                           "",
	} {
		auth, err := extractAuthFrom(t, jwt)
		if err != nil {
			t.Fatalf("%s: %v", jwt, err)
		}
		if auth.WSTicketPath != want {
			t.Fatalf("%s: WSTicketPath = %q, want %q", jwt, auth.WSTicketPath, want)
		}
	}
	for jwt, want := range map[string]string{
		`mode: "opaque_session_cookie", ws_ticket_path: "api/ws-ticket"`:   "must start with /",
		`mode: "opaque_session_cookie", ws_ticket_path: "/ws/{id}/ticket"`: "no path parameters",
		`mode: "web_session_cookie", ws_ticket_path: "/ws-ticket"`:         "opaque_session_cookie",
	} {
		if _, err := extractAuthFrom(t, jwt); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err = %v, want it to mention %q", jwt, err, want)
		}
	}
}
