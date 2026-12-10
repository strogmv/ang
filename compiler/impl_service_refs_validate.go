package compiler

import (
	"fmt"
	"go/scanner"
	"go/token"
	"strings"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/pkg/names"
)

// emitServiceReferenceDiagnostics reports Go of an operation (a logic.Call
// func, any other flow argument, the impl code) that reaches s.<X>Service
// when the field does not exist: the service implementation has one such
// field per service its operations declare in uses: (emitter
// renderServiceImplTypeDecl), none for itself. service.Call and flow.Call get
// MISSING_SERVICE_DEP from the flow validator; Go text got only "s.XService
// undefined" from go build. Method helpers are checked by ResolveHelpers.
func emitServiceReferenceDiagnostics(services []normalizer.Service, opts PipelineOptions) {
	known := map[string]string{} // Go field prefix → service name as uses: takes it
	for _, svc := range services {
		known[names.ToGoName(svc.Name)] = cueServiceName(svc.Name)
	}
	for _, svc := range services {
		self := names.ToGoName(svc.Name)
		uses := map[string]bool{}
		for _, dep := range svc.Uses {
			uses[names.ToGoName(dep)] = true
		}
		ownMethods := map[string]bool{}
		for _, m := range svc.Methods {
			ownMethods[m.Name] = true
		}
		for _, method := range svc.Methods {
			report := func(code, file string, line, column int, cuePath string) {
				for _, field := range goServiceFieldReferences(code) {
					if ownMethods[field+"Service"] {
						continue // s.XService is an operation of the service itself
					}
					if field != self && uses[field] {
						continue
					}
					message, hint := serviceReferenceProblem(cueServiceName(svc.Name), field, self, known)
					recordPipelineDiagnostic(normalizer.Warning{
						Kind:     "flow",
						Code:     "MISSING_SERVICE_DEP",
						Severity: "error",
						Op:       method.Name,
						Message:  message,
						Hint:     hint,
						File:     file,
						Line:     line,
						Column:   column,
						CUEPath:  cuePath,
					}, opts)
				}
			}
			methodFile, methodLine := splitSource(method.Source)
			walkFlowSteps(method.Flow, func(step normalizer.FlowStep) {
				if step.File == "" {
					report(normalizer.FlowStepText(step), methodFile, methodLine, 0, step.CUEPath)
					return
				}
				report(normalizer.FlowStepText(step), step.File, step.Line, step.Column, step.CUEPath)
			})
			if method.Impl != nil {
				report(method.Impl.Code, methodFile, methodLine, 0, "")
			}
		}
	}
}

func serviceReferenceProblem(svcName, field, self string, known map[string]string) (message, hint string) {
	switch target, ok := known[field]; {
	case field == self:
		return fmt.Sprintf("s.%sService is the operation's own service %q: it has no such field", field, svcName),
			fmt.Sprintf("Call the operation directly: s.<Operation>(ctx, req) instead of s.%sService.<Operation>(…).", field)
	case !ok:
		message = fmt.Sprintf("s.%sService: there is no service %s, so service %q has no such field", field, field, svcName)
		candidates := make(map[string]string, len(known))
		for goName := range known {
			if goName != self {
				candidates[goName] = goName
			}
		}
		if near := nearestField(field, candidates); near != "" && levenshteinDistance(field, near) <= 3 {
			return message, fmt.Sprintf("Did you mean s.%sService? It needs uses: [%q] on an operation of %s.", near, known[near], svcName)
		}
		return message, "Name a declared service: s.<Service>Service, with uses: [\"<service>\"] on an operation of " + svcName + "."
	default:
		return fmt.Sprintf("Go reaches s.%sService, but service %q does not declare uses: [%q], so it has no such field", field, svcName, target),
			fmt.Sprintf("Add uses: [%q] to an operation of %s (it gives every operation of the service the field), or call it with service.Call.", target, svcName)
	}
}

// cueServiceName writes a normalized service name (Stock, B2bCatalog) the way
// operations name it in service: and uses: (stock, b2bCatalog); both forms
// normalize to the same service.
func cueServiceName(name string) string {
	if name == "" {
		return name
	}
	return strings.ToLower(name[:1]) + name[1:]
}

// goServiceFieldReferences lists X of each s.XService in Go code, once each,
// in order; comments, string literals and x.s.XService do not count.
func goServiceFieldReferences(code string) []string {
	var sc scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(code))
	sc.Init(file, []byte(code), func(token.Position, string) {}, 0)
	var out []string
	seen := map[string]bool{}
	// The last three tokens: an identifier's name, "." or "" for any other.
	var prev [3]string
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.IDENT && prev[2] == "." && prev[1] == "s" && prev[0] != "." {
			if field, ok := strings.CutSuffix(lit, "Service"); ok && field != "" && field[0] >= 'A' && field[0] <= 'Z' && !seen[field] {
				seen[field] = true
				out = append(out, field)
			}
		}
		text := ""
		switch tok {
		case token.IDENT:
			text = lit
		case token.PERIOD:
			text = "."
		}
		prev = [3]string{prev[1], prev[2], text}
	}
	return out
}
