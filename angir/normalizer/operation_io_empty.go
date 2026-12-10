package normalizer

import (
	"fmt"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/token"
)

// warnEmptyOperationIO reports an operation's input or output that is
// written as something — a struct with fields, a reference — and still
// resolves to no fields (backlog 61): the generated request or response is an
// empty struct, silently. `{}` written on purpose, and an input/output not
// written at all, are not reported.
func (n *Normalizer) warnEmptyOperationIO(opName, side string, v cue.Value, ent Entity) {
	if len(ent.Fields) > 0 {
		return
	}
	at, what := declaredOperationIO(v)
	if !at.Exists() {
		return
	}
	file, line := splitSourcePos(formatPos(at))
	var message, hint string
	switch what {
	case "":
		message = fmt.Sprintf("%s of %s declares fields, but none of them becomes a field of the %s: it is an empty struct", side, opName, ioTypeNoun(side))
		hint = "Hidden (_x) fields and definitions are not part of it; write {} if it is empty on purpose."
	default:
		message = fmt.Sprintf("%s of %s is %s, which resolves to no fields: the %s is an empty struct", side, opName, what, ioTypeNoun(side))
		hint = "While cue/api is evaluated other packages are stubs: only domain.#X is read from cue/domain. Write the fields inline, or move the definition into cue/api or cue/domain; write {} if it is empty on purpose."
	}
	n.Warn(Warning{
		Kind:     "service",
		Code:     "OPERATION_IO_EMPTY",
		Severity: "warn",
		Message:  message,
		Hint:     hint,
		Op:       opName,
		File:     file,
		Line:     line,
		CUEPath:  v.Path().String(),
	})
}

func ioTypeNoun(side string) string {
	if side == "input" {
		return "request"
	}
	return "response"
}

// declaredOperationIO finds, among the conjuncts of an operation's input or
// output, one that declares something: a reference (what is its CUE text) or
// a struct literal with fields (what is ""). It returns the zero Value when
// every conjunct is `_` (the stubbed schema) or an empty struct literal.
func declaredOperationIO(v cue.Value) (at cue.Value, what string) {
	if op, args := v.Expr(); op == cue.AndOp {
		var structAt cue.Value
		for _, arg := range args {
			argAt, argWhat := declaredOperationIO(arg)
			if !argAt.Exists() {
				continue
			}
			if argWhat != "" {
				return argAt, argWhat
			}
			if !structAt.Exists() {
				structAt = argAt
			}
		}
		return structAt, ""
	}
	declared, ref := declaredIONode(v.Source())
	if !declared {
		return cue.Value{}, ""
	}
	return v, ref
}

// declaredIONode classifies the CUE written for an input/output: declared is
// false for `_` and `{}`; ref is the text of a reference (or any other
// expression), "" for a struct literal with fields.
func declaredIONode(node ast.Node) (declared bool, ref string) {
	switch x := node.(type) {
	case nil:
		return false, ""
	case *ast.Field:
		return declaredIONode(x.Value)
	case *ast.ParenExpr:
		return declaredIONode(x.X)
	case *ast.Ident:
		if x.Name == "_" {
			return false, ""
		}
	case *ast.StructLit:
		for _, elt := range x.Elts {
			switch elt.(type) {
			case *ast.CommentGroup, *ast.Attribute:
				continue
			}
			return true, ""
		}
		return false, ""
	case *ast.BinaryExpr:
		if x.Op == token.AND {
			leftDeclared, leftRef := declaredIONode(x.X)
			rightDeclared, rightRef := declaredIONode(x.Y)
			switch {
			case leftRef != "":
				return true, leftRef
			case rightRef != "":
				return true, rightRef
			}
			return leftDeclared || rightDeclared, ""
		}
	}
	text, err := format.Node(node)
	if err != nil || len(text) == 0 {
		return true, "a reference"
	}
	return true, string(text)
}
