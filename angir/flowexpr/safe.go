package flowexpr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
)

// Safe reports whether expr may stand where a flow step holds an expression:
// a logic.Check or flow.If condition, a mapping.Assign value, an argument of
// logic.Call, service.Call, flow.Call or a repository query, an event payload
// value. One rule for all of them:
//   - refs (req.UserID, items[i].Name) and literals; composite literals
//     (port.X{ID: req.ID}, []string{a, b}) whose parts are safe;
//   - unary !, -, +, & and *; arithmetic, comparisons, && and ||;
//   - calls of a helper, a builtin without effects (len, not append or
//     delete), pkg.Func, a method of a value (t.IsZero(), time.Now().UTC()),
//     s.Method or s.Other.Method, and conversions ([]byte(s)), with safe
//     arguments.
//
// Refused: anything that reaches a repository (s.XRepo…) or the transaction
// manager (s.Tx, s.txManager) — a step must not hide effects the flow's
// analysis does not see —, func literals, receives, type assertions.
func Safe(expr ast.Expr) bool {
	switch x := expr.(type) {
	case *ast.Ident:
		return x.Name != ""
	case *ast.BasicLit:
		return x.Kind == token.STRING || x.Kind == token.INT || x.Kind == token.FLOAT || x.Kind == token.CHAR
	case *ast.ParenExpr:
		return Safe(x.X)
	case *ast.SelectorExpr:
		return Safe(x.X)
	case *ast.IndexExpr:
		return Safe(x.X) && Safe(x.Index)
	case *ast.IndexListExpr:
		if !Safe(x.X) {
			return false
		}
		for _, index := range x.Indices {
			if !Safe(index) {
				return false
			}
		}
		return true
	case *ast.UnaryExpr:
		switch x.Op {
		case token.NOT, token.SUB, token.ADD, token.AND:
			return Safe(x.X)
		}
		return false
	case *ast.StarExpr:
		return Safe(x.X)
	case *ast.BinaryExpr:
		switch x.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM,
			token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ,
			token.LAND, token.LOR:
			return Safe(x.X) && Safe(x.Y)
		}
		return false
	case *ast.CompositeLit:
		if x.Type != nil && !safeType(x.Type) {
			return false
		}
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if !Safe(kv.Key) || !Safe(kv.Value) {
					return false
				}
				continue
			}
			if !Safe(elt) {
				return false
			}
		}
		return true
	case *ast.CallExpr:
		if !safeCallee(x.Fun) {
			return false
		}
		for _, arg := range x.Args {
			if !Safe(arg) {
				return false
			}
		}
		return true
	}
	return false
}

// SafeSource is Safe of the expression value; ok is false when it does not
// parse (err says why).
func SafeSource(value string) (ok bool, err error) {
	expr, err := parser.ParseExpr(strings.TrimSpace(value))
	if err != nil {
		return false, err
	}
	return Safe(expr), nil
}

// builtinsWithEffects are the builtins a step's expression must not call.
var builtinsWithEffects = map[string]bool{
	"append": true, "clear": true, "close": true, "copy": true, "delete": true,
	"panic": true, "print": true, "println": true, "recover": true,
}

// reachesStore: a selector of a repository or the transaction manager.
func reachesStore(name string) bool {
	return strings.HasSuffix(name, "Repo") || name == "Tx" || name == "txManager"
}

func safeCallee(fun ast.Expr) bool {
	switch f := fun.(type) {
	case *ast.ParenExpr:
		return safeCallee(f.X)
	case *ast.Ident:
		return !builtinsWithEffects[f.Name]
	case *ast.SelectorExpr:
		if reachesStore(f.Sel.Name) {
			return false
		}
		switch x := f.X.(type) {
		case *ast.Ident:
			return true
		case *ast.SelectorExpr, *ast.ParenExpr:
			return safeCallee(x)
		case *ast.CallExpr:
			return Safe(x)
		case *ast.IndexExpr:
			return safeCallee(x.X) && Safe(x.Index)
		}
	case *ast.ArrayType, *ast.MapType:
		return safeType(f)
	case *ast.StarExpr:
		return safeType(f.X)
	}
	return false
}

// safeType: a type of a composite literal or a conversion.
func safeType(t ast.Expr) bool {
	switch x := t.(type) {
	case *ast.Ident:
		return x.Name != ""
	case *ast.SelectorExpr:
		_, pkg := x.X.(*ast.Ident)
		return pkg
	case *ast.ParenExpr:
		return safeType(x.X)
	case *ast.StarExpr:
		return safeType(x.X)
	case *ast.ArrayType:
		if x.Len != nil {
			if _, ellipsis := x.Len.(*ast.Ellipsis); !ellipsis && !Safe(x.Len) {
				return false
			}
		}
		return safeType(x.Elt)
	case *ast.MapType:
		return safeType(x.Key) && safeType(x.Value)
	case *ast.StructType:
		for _, f := range x.Fields.List {
			if !safeType(f.Type) {
				return false
			}
		}
		return true
	case *ast.IndexExpr:
		return safeType(x.X) && safeType(x.Index)
	case *ast.InterfaceType:
		return x.Methods == nil || len(x.Methods.List) == 0
	}
	return false
}
