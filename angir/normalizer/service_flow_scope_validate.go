package normalizer

import (
	"go/token"
	"sort"
	"strings"
	"unicode"

	"github.com/strogmv/ang/angir/flowexpr"
)

func validateFlowVariableScope(steps []FlowStep, emit func(stepNum int, step FlowStep, code, message, hint string)) {
	baseScope := map[string]struct{}{}
	isSchemaScaffoldFile := func(file string) bool {
		f := strings.TrimSpace(strings.ReplaceAll(file, "\\", "/"))
		if f == "" {
			return false
		}
		return strings.Contains(f, "/cue/schema/") || strings.HasPrefix(f, "cue/schema/")
	}

	var walk func(items []FlowStep, scope map[string]struct{})
	walk = func(items []FlowStep, scope map[string]struct{}) {
		for i := range items {
			step := items[i]
			stepNum := i + 1
			if isSchemaScaffoldFile(step.File) {
				continue
			}

			inScope := func(name string) bool { _, ok := scope[name]; return ok }
			for _, u := range flowexpr.UndeclaredNames(step.Action, step.Args, inScope) {
				emit(
					stepNum,
					step,
					"UNDECLARED_FLOW_VAR",
					"undefined flow variable '"+u.Name+"' in "+step.Action+" arg '"+u.Arg+"'",
					"Declare '"+u.Name+"' in the same scope before usage, or move this step inside the branch where '"+u.Name+"' is declared.",
				)
			}

			switch step.Action {
			case "flow.If":
				if thenSteps, ok := step.Args["_then"].([]FlowStep); ok && len(thenSteps) > 0 {
					walk(thenSteps, cloneFlowScope(scope))
				}
				if elseSteps, ok := step.Args["_else"].([]FlowStep); ok && len(elseSteps) > 0 {
					walk(elseSteps, cloneFlowScope(scope))
				}
			case "flow.Switch":
				if cases, ok := step.Args["_cases"].(map[string][]FlowStep); ok && len(cases) > 0 {
					keys := make([]string, 0, len(cases))
					for k := range cases {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						walk(cases[k], cloneFlowScope(scope))
					}
				}
				if defaultSteps, ok := step.Args["_default"].([]FlowStep); ok && len(defaultSteps) > 0 {
					walk(defaultSteps, cloneFlowScope(scope))
				}
			case "flow.For":
				inner := cloneFlowScope(scope)
				if as, _ := step.Args["as"].(string); isSimpleIdent(strings.TrimSpace(as)) {
					inner[strings.TrimSpace(as)] = struct{}{}
				}
				if doSteps, ok := step.Args["_do"].([]FlowStep); ok && len(doSteps) > 0 {
					walk(doSteps, inner)
				}
			case "batch.Run", "tx.Block", "flow.Block", "flow.While", "flow.Try", "flow.Retry", "flow.Timeout", "flow.Catch", "flow.Fallback", "flow.Replay", "flow.Saga", "flow.Compensate", "flow.Defer", "event.Subscribe", "concurrency.Run", "bulkhead.Run", "circuit.Breaker", "trace.Span", "slo.Budget":
				for _, key := range []string{"_do", "_catch", "_fallback", "_onTimeout", "_onMissing", "_onMismatch"} {
					if child, ok := step.Args[key].([]FlowStep); ok && len(child) > 0 {
						walk(child, cloneFlowScope(scope))
					}
				}
			default:
				if ifNew, ok := step.Args["_ifNew"].([]FlowStep); ok && len(ifNew) > 0 {
					walk(ifNew, cloneFlowScope(scope))
				}
				if ifExists, ok := step.Args["_ifExists"].([]FlowStep); ok && len(ifExists) > 0 {
					walk(ifExists, cloneFlowScope(scope))
				}
				if branches, ok := step.Args["_branches"].(map[string][]FlowStep); ok && len(branches) > 0 {
					keys := make([]string, 0, len(branches))
					for k := range branches {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						walk(branches[k], cloneFlowScope(scope))
					}
				}
			}

			for _, name := range flowStepDeclaredVars(step) {
				scope[name] = struct{}{}
			}
		}
	}

	walk(steps, baseScope)
}

func flowStepDeclaredVars(step FlowStep) []string {
	var out []string
	add := func(raw string) {
		raw = strings.TrimSpace(raw)
		if !isSimpleIdent(raw) {
			return
		}
		out = append(out, raw)
	}

	for _, key := range []string{"output", "approvalId", "status", "decision", "decidedBy", "decidedAt", "reason", "effects", "ackToken", "statusVar", "exitCodeVar"} {
		if v, _ := step.Args[key].(string); v != "" {
			add(v)
		}
	}

	// flow.Parallel / flow.Join / flow.Race: branch outputs are available in outer scope
	if branches, ok := step.Args["_branches"].(map[string][]FlowStep); ok {
		for _, branchSteps := range branches {
			for _, bs := range branchSteps {
				for _, v := range flowStepDeclaredVars(bs) {
					add(v)
				}
			}
		}
	}

	// tx.Block, flow.Block, etc.: inner _do vars are visible after the block
	for _, childKey := range []string{"_do", "_catch", "_fallback", "_onTimeout", "_onMissing"} {
		if childSteps, ok := step.Args[childKey].([]FlowStep); ok {
			for _, cs := range childSteps {
				for _, v := range flowStepDeclaredVars(cs) {
					add(v)
				}
			}
		}
	}

	switch step.Action {
	case "mapping.Map":
		if v, _ := step.Args["output"].(string); v != "" {
			add(v)
		} else if v, _ := step.Args["to"].(string); v != "" {
			add(v)
		}
	case "mapping.Assign":
		if isDeclareArg(step.Args["declare"]) {
			if v, _ := step.Args["to"].(string); v != "" {
				add(v)
			}
		}
	case "auth.RequireRole":
		add("currentUser")
	}

	return out
}

func cloneFlowScope(src map[string]struct{}) map[string]struct{} {
	dst := make(map[string]struct{}, len(src))
	for k := range src {
		dst[k] = struct{}{}
	}
	return dst
}

func isSimpleIdent(s string) bool {
	if s == "" || strings.Contains(s, ".") {
		return false
	}
	if token.Lookup(s).IsKeyword() {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !(r == '_' || unicode.IsLetter(r)) {
				return false
			}
			continue
		}
		if !(r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

func isDeclareArg(v any) bool {
	switch raw := v.(type) {
	case bool:
		return raw
	case string:
		s := strings.TrimSpace(strings.ToLower(raw))
		return s == "true" || s == "1" || s == "yes"
	default:
		return false
	}
}
