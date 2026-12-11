package flowexpr

import (
	"go/ast"
	"go/parser"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/strogmv/ang/compiler/rawgo"
)

// Roots returns, sorted, the names expr reads from the flow's scope: every
// identifier except
//   - a field or method name (x.Name), a composite literal key ({ID: …}), a
//     parameter or field name of a type;
//   - the function of a call (helper(…), len(…)): an undefined one fails go
//     build with its name;
//   - the package of a standard package call (utf8.RuneCountInString(…)),
//     which goimports adds to the generated file; a use of the same name as
//     a value still counts, and so does the root of any other x.Sel(…);
//   - anything inside a func literal, whose names are its own.
//
// An expression that does not parse has no roots (its syntax error is
// reported on its own).
func Roots(expr string) []string {
	parsed, err := parser.ParseExpr(strings.TrimSpace(expr))
	if err != nil {
		return nil
	}
	roots := make(map[string]struct{})
	var stack []ast.Node
	ast.Inspect(parsed, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		var parent ast.Node
		if len(stack) > 0 {
			parent = stack[len(stack)-1]
		}
		stack = append(stack, n)
		if _, isFuncLit := n.(*ast.FuncLit); isFuncLit {
			stack = stack[:len(stack)-1]
			return false
		}
		id, ok := n.(*ast.Ident)
		if !ok || id.Name == "_" {
			return true
		}
		switch p := parent.(type) {
		case *ast.CallExpr:
			if p.Fun == id {
				return true
			}
		case *ast.SelectorExpr:
			if p.Sel == id {
				return true
			}
			if p.X == id && len(stack) >= 3 {
				if call, isCall := stack[len(stack)-3].(*ast.CallExpr); isCall && call.Fun == p && rawgo.StdlibExports(id.Name, p.Sel.Name) {
					return true
				}
			}
		case *ast.KeyValueExpr:
			if p.Key == id {
				return true
			}
		case *ast.Field:
			if p.Names != nil {
				return true
			}
		}
		roots[id.Name] = struct{}{}
		return true
	})
	out := make([]string, 0, len(roots))
	for name := range roots {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// KnownRoot reports a root no flow step has to declare: the operation's own
// names (req, resp, ctx, s, tx, err), a package the generated service file
// imports or goimports adds for it, a predeclared identifier, or an exported
// name (a type or constant of the service's package).
func KnownRoot(name string) bool {
	if name == "" {
		return true
	}
	if r, _ := utf8.DecodeRuneInString(name); unicode.IsUpper(r) {
		return true
	}
	_, ok := knownRoots[name]
	return ok
}

var knownRoots = func() map[string]struct{} {
	names := []string{
		// The operation's own names.
		"req", "resp", "ctx", "s", "tx", "err",
		// Packages the generated file imports or goimports adds for it.
		"domain", "port", "helpers", "errors", "http", "context", "time", "uuid", "fmt", "strings",
		"strconv", "math", "json", "rand", "crypto", "sha256", "hmac", "hex", "base64", "sql", "os",
		"io", "bytes", "url", "path", "filepath", "regexp", "sort", "slices", "maps", "slog",
		// Predeclared identifiers.
		"true", "false", "nil", "iota",
		"len", "cap", "append", "copy", "delete", "new", "make", "clear",
		"complex", "real", "imag", "close", "panic", "recover", "print", "println", "min", "max",
		"string", "bool", "int", "int8", "int16", "int32", "int64",
		"uint", "uint8", "uint16", "uint32", "uint64", "uintptr",
		"float32", "float64", "complex64", "complex128", "byte", "rune", "error", "any", "comparable",
	}
	out := make(map[string]struct{}, len(names))
	for _, name := range names {
		out[name] = struct{}{}
	}
	return out
}()
