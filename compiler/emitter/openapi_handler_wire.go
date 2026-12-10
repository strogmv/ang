package emitter

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
)

// handlerWire is what a generated handler reads besides its path, its JSON
// body and the inputs the document already lists, found in the generated Go
// itself: the handler and every function of its package it calls,
// transitively. So the document follows the templates: a query parameter a
// template stops reading leaves the document with it.
type handlerWire struct {
	Query      []string // r.URL.Query().Get keys
	FormFiles  []string // r.FormFile parts
	FormFields []string // r.FormValue / r.PostFormValue keys
	// FormURLEncoded: the handler tells an application/x-www-form-urlencoded
	// body apart (and accepts it).
	FormURLEncoded bool
}

const formURLEncoded = "application/x-www-form-urlencoded"

// handlerWires renders the HTTP and WebSocket code of the endpoints that
// read more than JSON — WebSocket handshakes, multipart uploads, raw bodies
// — into a scratch directory, with the build's templates and auth, and reads
// what each handler reads. Keyed by operation (RPC).
func (e *Emitter) handlerWires(schema *ir.Schema, auth *normalizer.AuthDef, wanted map[string]bool) (map[string]handlerWire, error) {
	var endpoints []ir.Endpoint
	for _, ep := range schema.Endpoints {
		if wanted[ep.RPC] {
			endpoints = append(endpoints, ep)
		}
	}
	if len(endpoints) == 0 {
		return nil, nil
	}
	dir, err := os.MkdirTemp("", "ang-openapi-wire-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	render := New(dir, "", e.TemplatesDir)
	render.Version, render.GoModule, render.RBACDef = e.Version, e.GoModule, e.RBACDef
	// The schema only decides whether the shared code wires RBAC
	// (RBACUsed), which reads no request; deciding it from every flow of
	// a large project costs seconds.
	render.IRSchema = &ir.Schema{Endpoints: endpoints}
	render.WarningSink = func(normalizer.Warning) {}
	if render.GoModule == "" {
		render.GoModule = "github.com/strogmv/ang"
	}
	if err := render.EmitHTTP(endpoints, schema.Services, schema.Events, auth); err != nil {
		return nil, fmt.Errorf("render the handlers OpenAPI describes: %w", err)
	}
	pkg, err := readHandlerPackage(filepath.Join(dir, "internal", "transport", "http"))
	if err != nil {
		return nil, err
	}
	out := map[string]handlerWire{}
	for _, ep := range endpoints {
		name := "handler" + ep.RPC
		if strings.EqualFold(ep.Method, "WS") {
			name += "WS"
		}
		out[ep.RPC] = pkg.wire(name)
	}
	return out, nil
}

// handlerPackage is the generated transport package: its functions and its
// string constants.
type handlerPackage struct {
	funcs  map[string]*ast.FuncDecl
	consts map[string]string
}

func readHandlerPackage(dir string) (handlerPackage, error) {
	pkg := handlerPackage{funcs: map[string]*ast.FuncDecl{}, consts: map[string]string{}}
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return pkg, err
	}
	fset := token.NewFileSet()
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return pkg, fmt.Errorf("read the generated handlers: %w", err)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					pkg.funcs[d.Name.Name] = d
				}
			case *ast.GenDecl:
				if d.Tok != token.CONST && d.Tok != token.VAR {
					continue
				}
				for _, spec := range d.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, name := range vs.Names {
						if i < len(vs.Values) {
							if s, ok := stringLiteral(vs.Values[i]); ok {
								pkg.consts[name.Name] = s
							}
						}
					}
				}
			}
		}
	}
	return pkg, nil
}

func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// wire collects what the function named handler reads, following the calls
// of package functions.
func (p handlerPackage) wire(handler string) handlerWire {
	query, files, fields := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var w handlerWire
	seen := map[string]bool{}
	var visit func(name string)
	visit = func(name string) {
		fn := p.funcs[name]
		if seen[name] || fn == nil || fn.Body == nil {
			return
		}
		seen[name] = true
		// Values a name stands for in this function: constants, a range over
		// a literal map or slice of strings, a variable holding r.URL.Query().
		values := map[string][]string{}
		queryVars := map[string]bool{}
		keys := func(arg ast.Expr) []string {
			if s, ok := stringLiteral(arg); ok {
				return []string{s}
			}
			if id, ok := arg.(*ast.Ident); ok {
				if vs, ok := values[id.Name]; ok {
					return vs
				}
				if s, ok := p.consts[id.Name]; ok {
					return []string{s}
				}
			}
			return nil
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.RangeStmt:
				lit, ok := x.X.(*ast.CompositeLit)
				if !ok {
					break
				}
				var ks, vs []string
				for _, elt := range lit.Elts {
					if kv, ok := elt.(*ast.KeyValueExpr); ok {
						if s, ok := stringLiteral(kv.Key); ok {
							ks = append(ks, s)
						}
						if s, ok := stringLiteral(kv.Value); ok {
							vs = append(vs, s)
						}
					} else if s, ok := stringLiteral(elt); ok {
						vs = append(vs, s)
					}
				}
				if id, ok := x.Key.(*ast.Ident); ok && len(ks) > 0 {
					values[id.Name] = ks
				}
				if id, ok := x.Value.(*ast.Ident); ok {
					values[id.Name] = vs
				}
			case *ast.AssignStmt:
				if len(x.Lhs) == 1 && len(x.Rhs) == 1 && isQueryCall(x.Rhs[0]) {
					if id, ok := x.Lhs[0].(*ast.Ident); ok {
						queryVars[id.Name] = true
					}
				}
			case *ast.BasicLit:
				if s, ok := stringLiteral(x); ok && s == formURLEncoded {
					w.FormURLEncoded = true
				}
			case *ast.CallExpr:
				switch fun := x.Fun.(type) {
				case *ast.Ident:
					visit(fun.Name)
				case *ast.SelectorExpr:
					if len(x.Args) == 0 {
						break
					}
					switch fun.Sel.Name {
					case "Get":
						if id, ok := fun.X.(*ast.Ident); isQueryCall(fun.X) || (ok && queryVars[id.Name]) {
							for _, k := range keys(x.Args[0]) {
								query[k] = true
							}
						}
					case "FormFile":
						for _, k := range keys(x.Args[0]) {
							files[k] = true
						}
					case "FormValue", "PostFormValue":
						for _, k := range keys(x.Args[0]) {
							fields[k] = true
						}
					}
				}
			}
			return true
		})
	}
	visit(handler)
	w.Query, w.FormFiles, w.FormFields = sortedKeys(query), sortedKeys(files), sortedKeys(fields)
	return w
}

// isQueryCall: expr is <request>.URL.Query().
func isQueryCall(expr ast.Expr) bool {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Query" && len(call.Args) == 0
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
