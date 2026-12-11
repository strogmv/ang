package emitter

import (
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
)

// A GET input without @query and a path parameter are parsed for every
// scalar a request field can have; int64 and time.Time used to be assigned
// the raw string (`req.Limit = v`), which did not compile (backlog 60).
func TestEmitHTTPParsesEveryScalarWithoutQueryAttribute(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	em := New(root, filepath.Join(root, "sdk"), "templates")
	em.GoModule = "example.com/shop"
	schema := &ir.Schema{
		Services: []ir.Service{{
			Name: "Orders",
			Methods: []ir.Method{{
				Name: "ListOrders",
				Input: &ir.Entity{Name: "ListOrdersRequest", Fields: []ir.Field{
					{Name: "shopId", Type: ir.TypeRef{Kind: ir.KindInt64}},
					{Name: "limit", Type: ir.TypeRef{Kind: ir.KindInt64}},
					{Name: "since", Type: ir.TypeRef{Kind: ir.KindTime}},
					{Name: "page", Type: ir.TypeRef{Kind: ir.KindInt}},
					{Name: "status", Type: ir.TypeRef{Kind: ir.KindString}},
				}},
				Output: &ir.Entity{Name: "ListOrdersResponse", Fields: []ir.Field{{Name: "total", Type: ir.TypeRef{Kind: ir.KindInt}}}},
			}},
		}, {
			// Only a time: the handler needs time, not strconv.
			Name: "Feed",
			Methods: []ir.Method{{
				Name: "ListFeed",
				Input: &ir.Entity{Name: "ListFeedRequest", Fields: []ir.Field{
					{Name: "since", Type: ir.TypeRef{Kind: ir.KindTime}},
				}},
				Output: &ir.Entity{Name: "ListFeedResponse", Fields: []ir.Field{{Name: "total", Type: ir.TypeRef{Kind: ir.KindInt}}}},
			}, {
				// A POST parses its path parameter; its body fields come
				// from JSON and need no strconv.
				Name: "MarkFeed",
				Input: &ir.Entity{Name: "MarkFeedRequest", Fields: []ir.Field{
					{Name: "at", Type: ir.TypeRef{Kind: ir.KindTime}},
					{Name: "count", Type: ir.TypeRef{Kind: ir.KindInt}},
				}},
				Output: &ir.Entity{Name: "MarkFeedResponse", Fields: []ir.Field{{Name: "ok", Type: ir.TypeRef{Kind: ir.KindBool}}}},
			}},
		}},
		Endpoints: []ir.Endpoint{
			{Method: "GET", Path: "/shops/{shopId}/orders", Service: "Orders", RPC: "ListOrders"},
			{Method: "GET", Path: "/feed", Service: "Feed", RPC: "ListFeed"},
			{Method: "POST", Path: "/feed/{at}", Service: "Feed", RPC: "MarkFeed"},
		},
	}
	if err := em.EmitServiceFromIR(schema); err != nil {
		t.Fatal(err)
	}
	if err := em.EmitHTTPFromIR(schema, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "internal", "transport", "http", "orders.go"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	for _, want := range []string{
		`if i, err := strconv.ParseInt(v, 10, 64); err == nil {`,
		`req.Limit = i`,
		`if t, err := time.Parse(time.RFC3339, v); err == nil {`,
		`req.Since = t`,
		`map[string]string{"since": "must be an RFC 3339 time"}`,
		`if v := chi.URLParam(r, "shopId"); v != "" {`,
		`errors.NewValidationError("Invalid path", map[string]string{"shopId": "must be integer"})`,
		// The types that always parsed keep their code.
		`if i, err := strconv.Atoi(v); err == nil {`,
		`req.Status = v`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("handler lacks %q:\n%s", want, src)
		}
	}
	for _, bad := range []string{"req.Limit = v", "req.Since = v", "req.ShopID = v"} {
		if strings.Contains(src, bad) {
			t.Fatalf("handler assigns a raw string to a typed field (%s):\n%s", bad, src)
		}
	}
	// The handler files are only gofmt'ed: the template's imports must be
	// exactly the packages the parse code uses.
	for _, file := range []string{"orders.go", "feed.go"} {
		requireImportsMatchReferences(t, filepath.Join(root, "internal", "transport", "http", file), nil, "validate")
	}
}

// A WebSocket handler and an auth.check request read a path parameter the
// way an HTTP handler does (backlog 86): an int64 tenderId used to be
// assigned the raw string, in a file that imported neither strconv nor, without
// an auth.check, errors.
func TestEmitWebSocketParsesPathParameters(t *testing.T) {
	t.Parallel()
	for _, check := range []string{"", "CheckTenderAccess"} {
		endpoints, services := wsAuthCheckFixture(check)
		for _, m := range services[0].Methods {
			m.Input.Fields[0].Type = ir.TypeRef{Kind: ir.KindInt64}
		}
		src, err := emitWS(t, endpoints, services)
		if err != nil {
			t.Fatalf("check %q: %v", check, err)
		}
		wants := []string{
			`if v := chi.URLParam(r, "tenderId"); v != "" {`,
			`if i, err := strconv.ParseInt(v, 10, 64); err == nil {`,
			`req.TenderID = i`,
			`errors.NewValidationError("Invalid path", map[string]string{"tenderId": "must be integer"})`,
		}
		if check != "" {
			wants = append(wants, `authReq.TenderID = i`)
		}
		for _, want := range wants {
			if !strings.Contains(src, want) {
				t.Fatalf("check %q: handler lacks %q:\n%s", check, want, src)
			}
		}
		if strings.Contains(src, "TenderID = chi.URLParam") {
			t.Fatalf("check %q: handler assigns the raw path text to an int64:\n%s", check, src)
		}
		requireImportsMatchReferences(t, "ws_bids.go", []byte(src), "wsUpgrader", "wsDroppedBroadcasts")
	}
}

// An HTTP endpoint's auth.check request is filled from the path with the
// check's own field types, parsed (backlog 86).
func TestEmitHTTPParsesAuthCheckPathParameters(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	em := New(root, filepath.Join(root, "sdk"), "templates")
	em.GoModule = "example.com/shop"
	i64 := ir.TypeRef{Kind: ir.KindInt64}
	schema := &ir.Schema{
		Services: []ir.Service{{
			Name: "Bids",
			Methods: []ir.Method{{
				Name: "ListBids",
				Input: &ir.Entity{Name: "ListBidsRequest", Fields: []ir.Field{
					{Name: "tenderId", Type: i64},
				}},
				Output: &ir.Entity{Name: "ListBidsResponse", Fields: []ir.Field{{Name: "total", Type: ir.TypeRef{Kind: ir.KindInt}}}},
			}, {
				Name: "CanSeeBids",
				Input: &ir.Entity{Name: "CanSeeBidsRequest", Fields: []ir.Field{
					{Name: "tenderId", Type: i64},
				}},
				Output: &ir.Entity{Name: "CanSeeBidsResponse", Fields: []ir.Field{{Name: "allowed", Type: ir.TypeRef{Kind: ir.KindBool}}}},
			}},
		}},
		Endpoints: []ir.Endpoint{{
			Method: "GET", Path: "/tenders/{tenderId}/bids", Service: "Bids", RPC: "ListBids",
			Auth: &ir.EndpointAuth{Type: "jwt", Check: "CanSeeBids"},
		}},
	}
	if err := em.EmitServiceFromIR(schema); err != nil {
		t.Fatal(err)
	}
	if err := em.EmitHTTPFromIR(schema, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "internal", "transport", "http", "bids.go")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	if !strings.Contains(src, "authReq.TenderID = i") || strings.Contains(src, "authReq.TenderID = chi.URLParam") {
		t.Fatalf("auth.check request does not parse its int64 path parameter:\n%s", src)
	}
	requireImportsMatchReferences(t, path, nil, "validate")
}

// requireImportsMatchReferences fails when the Go file at path (or src, when
// given) uses a package it does not import or imports one it does not use.
// siblings are package-level variables of the other files of the package
// (validate, wsUpgrader), not packages.
func requireImportsMatchReferences(t *testing.T, path string, src []byte, siblings ...string) {
	t.Helper()
	var source any
	if src != nil {
		source = src
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
	if err != nil {
		t.Fatal(err)
	}
	used := packageReferences(file)
	for _, name := range siblings {
		delete(used, name)
	}
	imported := map[string]bool{}
	for _, spec := range file.Imports {
		name := importIdentifier(spec)
		imported[name] = true
		if !used[name] && !keptWithoutReference(spec) {
			t.Errorf("%s imports %s without using it", filepath.Base(path), importPath(spec))
		}
	}
	for name := range used {
		if !imported[name] {
			t.Errorf("%s uses %s without importing it", filepath.Base(path), name)
		}
	}
}

// A GET input of a type the query string cannot carry fails the build with
// the field's name instead of generating a handler that does not compile.
func TestEmitHTTPRefusesAGetInputTheQueryCannotCarry(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	em := New(root, filepath.Join(root, "sdk"), "templates")
	em.GoModule = "example.com/shop"
	str := ir.TypeRef{Kind: ir.KindString}
	schema := &ir.Schema{
		Services: []ir.Service{{
			Name: "Orders",
			Methods: []ir.Method{{
				Name: "ListOrders",
				Input: &ir.Entity{Name: "ListOrdersRequest", Fields: []ir.Field{
					{Name: "ids", Type: ir.TypeRef{Kind: ir.KindList, ItemType: &str}},
				}},
				Output: &ir.Entity{Name: "ListOrdersResponse", Fields: []ir.Field{{Name: "total", Type: ir.TypeRef{Kind: ir.KindInt}}}},
			}},
		}},
		Endpoints: []ir.Endpoint{{Method: "GET", Path: "/orders", Service: "Orders", RPC: "ListOrders"}},
	}
	if err := em.EmitServiceFromIR(schema); err != nil {
		t.Fatal(err)
	}
	err := em.EmitHTTPFromIR(schema, nil)
	if err == nil || !strings.Contains(err.Error(), "ids") || !strings.Contains(err.Error(), "@query") {
		t.Fatalf("expected an error naming ids and @query, got %v", err)
	}
}

// The parse code of every scalar, compiled and run against requests.
func TestPlainParamsParseEveryScalar(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("runs go test in a temporary module")
	}
	field := func(name, goType string, nullable bool) normalizer.Field {
		f := normalizer.Field{Name: name, Type: goType}
		if nullable {
			f.Metadata = map[string]any{normalizer.FieldMetaNullable: true}
		}
		return f
	}
	var code []string
	for _, p := range []struct {
		f      normalizer.Field
		in     string
		source string
	}{
		{field("count", "int", false), "query", "count"},
		{field("limit", "int64", false), "query", "limit"},
		{field("price", "float64", false), "query", "price"},
		{field("open", "bool", false), "query", "open"},
		{field("since", "time.Time", false), "query", "since"},
		{field("note", "string", false), "query", "note"},
		{field("cap", "int64", true), "query", "cap"},
		{field("shopId", "int64", false), "path", "shopId"},
	} {
		snippet, err := renderPlainParamCode(p.f, p.in, p.source)
		if err != nil {
			t.Fatal(err)
		}
		code = append(code, snippet)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module example.com/shop\n\ngo 1.22\n",
		"internal/pkg/errors/errors.go": `package errors

import (
	"encoding/json"
	"net/http"
)

type Problem struct {
	Title  string            ` + "`json:\"title\"`" + `
	Errors map[string]string ` + "`json:\"errors\"`" + `
}

func NewValidationError(title string, fields map[string]string) *Problem {
	return &Problem{Title: title, Errors: fields}
}

func WriteError(w http.ResponseWriter, r *http.Request, p *Problem) {
	w.WriteHeader(http.StatusBadRequest)
	_ = json.NewEncoder(w).Encode(p)
}
`,
		"internal/transport/http/handler_test.go": `package http

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/pkg/errors"
)

// chi stands in for github.com/go-chi/chi/v5: the path parameter comes
// from a header here.
var chi = struct{ URLParam func(*http.Request, string) string }{
	URLParam: func(r *http.Request, name string) string { return r.Header.Get("X-Path-" + name) },
}

var _ = strconv.Itoa

type request struct {
	Count  int
	Limit  int64
	Price  float64
	Open   bool
	Since  time.Time
	Note   string
	Cap    *int64
	ShopID int64
}

func handle(w http.ResponseWriter, r *http.Request) {
	var req request
` + strings.Join(code, "\n") + `
	capText := "nil"
	if req.Cap != nil {
		capText = strconv.FormatInt(*req.Cap, 10)
	}
	fmt.Fprintf(w, "%d|%d|%g|%v|%s|%s|%s|%d", req.Count, req.Limit, req.Price, req.Open, req.Since.UTC().Format(time.RFC3339), req.Note, capText, req.ShopID)
}

func call(query, shop string) (int, string) {
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/orders?"+query, nil)
	if shop != "" {
		r.Header.Set("X-Path-shopId", shop)
	}
	handle(rec, r)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func TestParams(t *testing.T) {
	_ = errors.NewValidationError
	cases := []struct{ query, shop string; code int; body string }{
		{"count=2&limit=9000000000&price=1.5&open=true&since=2026-10-14T10:00:00.000Z&note=hi&cap=7", "42", 200, "2|9000000000|1.5|true|2026-10-14T10:00:00Z|hi|7|42"},
		{"", "", 200, "0|0|0|false|0001-01-01T00:00:00Z||nil|0"},
		{"limit=many", "", 400, ` + "`" + `{"title":"Invalid query","errors":{"limit":"must be integer"}}` + "`" + `},
		{"since=14.10.2026", "", 400, ` + "`" + `{"title":"Invalid query","errors":{"since":"must be an RFC 3339 time"}}` + "`" + `},
		{"", "x1", 400, ` + "`" + `{"title":"Invalid path","errors":{"shopId":"must be integer"}}` + "`" + `},
	}
	for _, c := range cases {
		code, body := call(c.query, c.shop)
		if code != c.code || body != c.body {
			t.Errorf("?%s /%s: %d %s, want %d %s", c.query, c.shop, code, body, c.code, c.body)
		}
	}
}
`,
	}
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated parameter code: %v\n%s", err, out)
	}
}
