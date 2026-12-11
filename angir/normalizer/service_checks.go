package normalizer

import (
	"fmt"
	"go/parser"
	"strings"

	"cuelang.org/go/cue"

	"github.com/strogmv/ang/angir/flowexpr"
)

func addPaginationFields(method *Method) {
	if method == nil || method.Pagination == nil {
		return
	}
	exists := func(name string) bool {
		for _, f := range method.Input.Fields {
			if f.Name == name {
				return true
			}
		}
		return false
	}
	switch method.Pagination.Type {
	case "offset":
		if !exists("limit") {
			method.Input.Fields = append(method.Input.Fields, Field{Name: "limit", Type: "int", IsOptional: true})
		}
		if !exists("offset") {
			method.Input.Fields = append(method.Input.Fields, Field{Name: "offset", Type: "int", IsOptional: true})
		}
	case "cursor":
		if !exists("cursor") {
			method.Input.Fields = append(method.Input.Fields, Field{Name: "cursor", Type: "string", IsOptional: true})
		}
		if !exists("limit") {
			method.Input.Fields = append(method.Input.Fields, Field{Name: "limit", Type: "int", IsOptional: true})
		}
	}
}

func validateImplAntiPatterns(serviceName, methodName string, method Method, codeVal cue.Value) []Warning {
	if method.Impl == nil || strings.TrimSpace(method.Impl.Code) == "" {
		return nil
	}

	file, baseLine, baseCol := cuePosition(codeVal)
	lines := strings.Split(method.Impl.Code, "\n")
	var out []Warning
	appendWarning := func(code, message, hint string, lineOffset int, col int) {
		line := baseLine
		if lineOffset > 0 {
			line += lineOffset
		}
		if line <= 0 {
			line = baseLine
		}
		if col <= 0 {
			col = baseCol
		}
		out = append(out, Warning{
			Kind:     "impl",
			Code:     code,
			Severity: "error",
			Message:  fmt.Sprintf("%s.%s: %s", serviceName, methodName, message),
			Hint:     hint,
			File:     file,
			Line:     line,
			Column:   col,
			CUEPath:  codeVal.Path().String(),
		})
	}

	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if idx := strings.Index(line, "http://"); idx >= 0 || strings.Contains(line, "https://") {
			if idx < 0 {
				idx = strings.Index(line, "https://")
			}
			appendWarning(
				"IMPL_HARDCODED_URL_LITERAL",
				"do not hardcode external URLs in impls.go.code",
				"Move URL to cue/infra config or template variables and inject via service logic.",
				i,
				baseCol+idx,
			)
		}
	}
	return out
}

func cuePosition(v cue.Value) (file string, line int, col int) {
	pos := v.Pos()
	if pos.IsValid() {
		return pos.Filename(), pos.Line(), pos.Column()
	}
	return "", 0, 0
}

func isFlowFirstCandidate(methodName string) bool {
	name := strings.ToLower(strings.TrimSpace(methodName))
	prefixes := []string{
		"create",
		"get",
		"list",
		"update",
		"patch",
		"delete",
		"remove",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func validateFlowFirstImplCode(serviceName, methodName string, method Method, codeVal cue.Value, bypassReasonVal cue.Value, bypass bool, bypassReason string) []Warning {
	if method.Impl == nil || strings.TrimSpace(method.Impl.Code) == "" {
		return nil
	}
	if len(method.Flow) > 0 {
		return nil
	}
	if !isFlowFirstCandidate(methodName) {
		return nil
	}
	if bypass {
		if strings.TrimSpace(bypassReason) != "" {
			return nil
		}

		pos := bypassReasonVal.Pos()
		warnFile := ""
		warnLine := 0
		warnCol := 0
		if pos.IsValid() {
			warnFile = pos.Filename()
			warnLine = pos.Line()
			warnCol = pos.Column()
		}
		path := bypassReasonVal.Path().String()
		if strings.TrimSpace(path) == "" {
			path = "impls.go.flowFirstBypassReason"
		}
		return []Warning{
			{
				Kind:     "flow",
				Code:     "FLOW_FIRST_BYPASS_REASON_REQUIRED",
				Severity: "error",
				Message:  fmt.Sprintf("%s.%s: flowFirstBypass=true requires non-empty flowFirstBypassReason", serviceName, methodName),
				Hint:     "Set impls.go.flowFirstBypassReason with concrete rationale (e.g. external SDK orchestration, complex branching not expressible in flow yet).",
				File:     warnFile,
				Line:     warnLine,
				Column:   warnCol,
				CUEPath:  path,
			},
		}
	}

	pos := codeVal.Pos()
	warnFile := ""
	warnLine := 0
	warnCol := 0
	if pos.IsValid() {
		warnFile = pos.Filename()
		warnLine = pos.Line()
		warnCol = pos.Column()
	}

	return []Warning{
		{
			Kind:     "flow",
			Code:     "FLOW_FIRST_IMPL_REQUIRED",
			Severity: "error",
			Message:  fmt.Sprintf("%s.%s: CRUD/listing methods must use flow DSL instead of impls.go.code", serviceName, methodName),
			Hint:     "Move method logic into 'flow'. For exceptional complex cases set impls.go.flowFirstBypass: true with clear rationale.",
			File:     warnFile,
			Line:     warnLine,
			Column:   warnCol,
			CUEPath:  codeVal.Path().String(),
		},
	}
}

// unsafeExprRule is what flowexpr.Safe allows, for the messages of the
// checks that apply it.
const unsafeExprRule = "refs, literals, composite literals, arithmetic, comparisons, &&, ||, ! and calls of functions and methods are allowed; a call into a repository or the transaction manager, a func literal, a receive or a type assertion is not"

// safeExprHint is the hint of every check that applies flowexpr.Safe.
const safeExprHint = "Calls of helpers, builtins, packages and methods are fine; a call into a repository or the transaction manager, a func literal or a statement is not: compute it with logic.Call (or a repo action) first and use the result."

// validateSafeExpr applies flowexpr.Safe to value, which what names in the
// message ("condition expression", "mapping.Assign value", …).
//
// A value containing "{{" is checked like any other (backlog 88): a flow
// expression is Go, where "{{" opens a composite literal with an elided type
// ([]T{{ID: x}}) or sits in a string literal; text/template syntax anywhere
// else does not parse.
func validateSafeExpr(what, value string) string {
	if value == "" {
		return ""
	}
	safe, err := flowexpr.SafeSource(value)
	if err != nil {
		return invalidExprMessage("Invalid "+what, value, err)
	}
	if safe {
		return ""
	}
	return fmt.Sprintf("Unsafe %s %q: %s", what, value, unsafeExprRule)
}

func validateSafeConditionExpr(value string) string {
	if err := validateValueExpr(value); err != "" {
		return strings.Replace(err, "Invalid Go expression", "Invalid condition expression", 1)
	}
	return validateSafeExpr("condition expression", value)
}

func validateValueExpr(value string) string {
	if value == "" {
		return ""
	}
	if _, err := parser.ParseExpr(value); err != nil {
		return invalidExprMessage("Invalid Go expression", value, err)
	}
	return ""
}

// invalidExprMessage reports a value that does not parse as Go; one holding
// "{{" is most likely text/template syntax written as an expression.
func invalidExprMessage(title, value string, err error) string {
	msg := fmt.Sprintf("%s %q: %v", title, value, err)
	if strings.Contains(value, "{{") {
		msg += " (a flow expression is Go: {{ }} template text belongs inside a string literal, e.g. the template of template.Render)"
	}
	return msg
}

// validateMappingAssignSafeValue: a value that does not parse is reported by
// validateValueExpr (GO_SYNTAX_ERROR), not here.
func validateMappingAssignSafeValue(value string) string {
	if validateValueExpr(value) != "" {
		return ""
	}
	return validateSafeExpr("mapping.Assign value", value)
}

func validateSafeCallArgExpr(value string) string {
	return validateSafeExpr("argument expression", value)
}

func flowStringMap(v any) map[string]string {
	if v == nil {
		return nil
	}
	switch raw := v.(type) {
	case map[string]string:
		out := make(map[string]string, len(raw))
		for k, val := range raw {
			out[k] = val
		}
		return out
	case map[string]any:
		out := make(map[string]string, len(raw))
		for k, val := range raw {
			if s, ok := val.(string); ok {
				out[k] = s
				continue
			}
			out[k] = fmt.Sprint(val)
		}
		return out
	default:
		return nil
	}
}

func isCrossServiceAllowed(allow map[string]map[string]struct{}, serviceName, entityName string) bool {
	if len(allow) == 0 {
		return false
	}
	serviceKey := strings.ToLower(normalizeServiceName(strings.TrimSpace(serviceName)))
	entityKey := strings.ToLower(strings.TrimSpace(entityName))
	if serviceKey == "" || entityKey == "" {
		return false
	}
	entities, ok := allow[serviceKey]
	if !ok {
		return false
	}
	_, ok = entities[entityKey]
	return ok
}
