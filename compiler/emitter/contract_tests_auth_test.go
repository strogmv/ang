package emitter

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/ir"
)

// The generated contract tests sign in the way the server lets them: the
// cookies the registration sets (an opaque session answers with no token),
// else a bearer token; never a token in a WebSocket URL.
func TestContractTestsAuthenticateWithTheSessionCookie(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	em := New(root, "", "templates")
	str := ir.TypeRef{Kind: ir.KindString}
	services := []ir.Service{{
		Name: "Auth",
		Methods: []ir.Method{
			{Name: "RegisterUser", Input: &ir.Entity{Name: "RegisterUserRequest", Fields: []ir.Field{{Name: "email", Type: str}}}, Output: &ir.Entity{Name: "RegisterUserResponse"}},
			{Name: "RenameMe", Input: &ir.Entity{Name: "RenameMeRequest", Fields: []ir.Field{{Name: "name", Type: str}}}, Output: &ir.Entity{Name: "RenameMeResponse"}},
			{Name: "StreamMe", Input: &ir.Entity{Name: "StreamMeRequest"}, Output: &ir.Entity{Name: "StreamMeResponse"}},
		},
	}}
	endpoints := []ir.Endpoint{
		{Method: "POST", Path: "/auth/register", Service: "Auth", RPC: "RegisterUser"},
		{Method: "POST", Path: "/me/name", Service: "Auth", RPC: "RenameMe", Auth: &ir.EndpointAuth{Type: "jwt"}},
		{Method: "WS", Path: "/ws/me", Service: "Auth", RPC: "StreamMe", Auth: &ir.EndpointAuth{Type: "jwt"}},
	}
	if err := em.EmitContractTests(endpoints, services); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "tests", "contract", "contract_test.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.ParseFile(token.NewFileSet(), path, data, 0); err != nil {
		t.Fatalf("generated contract tests do not parse: %v", err)
	}
	src := string(data)
	for _, want := range []string{
		"authCtx.cookie = cookieHeader(resp.Cookies())",
		"contractCredentials(t).apply(req.Header)",
		"contractCredentials(t).apply(header)",
		"websocket.DefaultDialer.Dial(url, header)",
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("generated contract tests are missing %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, `"?token="`) {
		t.Fatal("a contract test puts the token into a WebSocket URL")
	}
}
