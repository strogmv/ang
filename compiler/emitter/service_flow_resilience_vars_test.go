package emitter

import (
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/normalizer"
)

// resilienceBlockDeclaringTotal is a flow.Retry, flow.Fallback or flow.Timeout
// whose body declares `total` (and whose second branch declares `note`), and
// steps after the block that read both (backlog 53, like 41 for flow.Try).
func resilienceBlockDeclaringTotal(action string, extraBodySteps ...normalizer.FlowStep) []normalizer.FlowStep {
	body := append([]normalizer.FlowStep{
		{Action: "mapping.Assign", Args: map[string]any{"to": "total", "declare": "true", "value": "len(req.Items)"}},
	}, extraBodySteps...)
	second := []normalizer.FlowStep{
		{Action: "mapping.Assign", Args: map[string]any{"to": "note", "declare": "true", "value": `"degraded"`}},
	}
	args := map[string]any{"_do": body}
	switch action {
	case "flow.Retry":
		args["attempts"] = 3
		args["_catch"] = second
	case "flow.Fallback":
		args["_fallback"] = second
	case "flow.Timeout":
		args["duration"] = "2 * time.Second"
		args["_onTimeout"] = second
	}
	return []normalizer.FlowStep{
		{Action: action, Args: args},
		{Action: "mapping.Assign", Args: map[string]any{"to": "resp.Total", "value": "total"}},
		{Action: "mapping.Assign", Args: map[string]any{"to": "resp.Note", "value": "note"}},
	}
}

// assertDeclaredBeforeBlock checks that each name is declared once, before
// the block's opening brace, and never with := inside it.
func assertDeclaredBeforeBlock(t *testing.T, code string, wantDecls ...string) {
	t.Helper()
	lines := strings.Split(code, "\n")
	open := -1
	for i, line := range lines {
		if line == "{" {
			open = i
			break
		}
	}
	if open < 0 {
		t.Fatalf("no block in:\n%s", code)
	}
	head := strings.Join(lines[:open], "\n")
	for _, want := range wantDecls {
		if !strings.Contains(head, want) {
			t.Fatalf("%q must come before the block:\n%s", want, code)
		}
		name := strings.TrimSpace(strings.TrimPrefix(want, "var "))
		if strings.Count(code, "var "+name+" ") != 1 || strings.Contains(code, name+" :=") {
			t.Fatalf("%s must be declared exactly once, outside the block:\n%s", name, code)
		}
	}
}

func TestFlowResilienceBlocksDeclareBodyVariablesWhereTheNextStepsSeeThem(t *testing.T) {
	for _, tc := range []struct{ action, marker string }{
		{"flow.Retry", "_retryRun_"},
		{"flow.Fallback", "_fbRun_"},
		{"flow.Timeout", "_toRun_"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			code := renderFlow(resilienceBlockDeclaringTotal(tc.action))
			if _, err := parseFlowStmtList(code); err != nil {
				t.Fatalf("generated flow does not parse: %v\n%s", err, code)
			}
			if !strings.Contains(code, tc.marker) {
				t.Fatalf("expected the %s block:\n%s", tc.action, code)
			}
			assertDeclaredBeforeBlock(t, code, "var total ", "var note ")
			for _, want := range []string{
				"helpers.Assign(&total, len(req.Items))",
				`helpers.Assign(&note, "degraded")`,
				"helpers.Assign(&resp.Total, total)",
				"helpers.Assign(&resp.Note, note)",
			} {
				if !strings.Contains(code, want) {
					t.Fatalf("missing %q:\n%s", want, code)
				}
			}
		})
	}
}

func TestFlowResilienceBlocksTextFallbackDeclaresBodyVariables(t *testing.T) {
	// A body that does not parse makes the AST renderer give up; the text
	// renderer must declare the same variables, once.
	broken := normalizer.FlowStep{Action: "mapping.Assign", Args: map[string]any{"to": "broken", "declare": "true", "value": "count(("}}
	for _, tc := range []struct{ action, marker string }{
		{"flow.Retry", "_retryRun_"},
		{"flow.Fallback", "_fbRun_"},
		{"flow.Timeout", "_toRun_"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			code := renderFlow(resilienceBlockDeclaringTotal(tc.action, broken))
			if !strings.Contains(code, tc.marker) || !strings.Contains(code, "count((") {
				t.Fatalf("expected the text renderer's output:\n%s", code)
			}
			assertDeclaredBeforeBlock(t, code, "var total ", "var note ", "var broken ")
			if !strings.Contains(code, "helpers.Assign(&resp.Total, total)") || !strings.Contains(code, "helpers.Assign(&resp.Note, note)") {
				t.Fatalf("the steps after the block must read total and note:\n%s", code)
			}
		})
	}
}
