package normalizer

import (
	"fmt"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/token"
)

// domainWholeReference names the domain definition an operation's whole
// input or output is written as — `output: domain.#QuoteView`, alone or
// unified with an inline struct (`domain.#QuoteView & {currency: string}`) —
// or "". The loader stubs the domain package while it evaluates cue/api, so
// the value itself carries none of the definition's fields: they come from
// the extracted entity (withDomainFields).
func domainWholeReference(v cue.Value) string {
	if name := domainReferenceInNode(v.Source()); name != "" {
		return name
	}
	if op, args := v.Expr(); op == cue.AndOp {
		for _, arg := range args {
			if name := domainWholeReference(arg); name != "" {
				return name
			}
		}
	}
	return ""
}

func domainReferenceInNode(node ast.Node) string {
	switch n := node.(type) {
	case *ast.Field:
		return domainReferenceInNode(n.Value)
	case *ast.ParenExpr:
		return domainReferenceInNode(n.X)
	case *ast.SelectorExpr:
		return domainSelectorName(n)
	case *ast.BinaryExpr:
		if n.Op == token.AND {
			if name := domainReferenceInNode(n.X); name != "" {
				return name
			}
			return domainReferenceInNode(n.Y)
		}
	}
	return ""
}

// withDomainFields puts the fields of the domain entity the value refers to
// in front of the fields parsed from the value itself (an inline part of the
// unification); a field written inline wins.
func withDomainFields(ent Entity, v cue.Value, entities []Entity, opName, side string) (Entity, error) {
	name := domainWholeReference(v)
	if name == "" {
		return ent, nil
	}
	fields, ok := mergeDomainFields(name, ent.Fields, entities)
	if !ok {
		return ent, fmt.Errorf("%s of %s is domain.#%s, which cue/domain does not declare", side, opName, name)
	}
	ent.Fields = fields
	return ent, nil
}

// withDomainEntityFields does for an inline object of an operation type — a
// field's value, a list item, a map value written `domain.#X & {…}` — what
// withDomainFields does for the whole input or output: the same stubbed
// package left only the inline fields (backlog 58). A value that names no
// domain definition keeps its fields.
func (n *Normalizer) withDomainEntityFields(v cue.Value, inline []Field) ([]Field, error) {
	name := domainWholeReference(v)
	if name == "" {
		return inline, nil
	}
	fields, ok := mergeDomainFields(name, inline, n.domainEntities)
	if !ok {
		return nil, fmt.Errorf("%s: domain.#%s is not declared in cue/domain", formatPos(v), name)
	}
	return fields, nil
}

// mergeDomainFields returns the fields of entity name not written inline,
// then the inline ones; ok is false when entities have no such entity.
func mergeDomainFields(name string, inline []Field, entities []Entity) ([]Field, bool) {
	var source *Entity
	for i := range entities {
		if entities[i].Name == name {
			source = &entities[i]
			break
		}
	}
	if source == nil {
		return nil, false
	}
	written := make(map[string]bool, len(inline))
	for _, f := range inline {
		written[f.Name] = true
	}
	fields := make([]Field, 0, len(source.Fields)+len(inline))
	for _, f := range source.Fields {
		if !written[f.Name] {
			fields = append(fields, f)
		}
	}
	return append(fields, inline...), true
}
