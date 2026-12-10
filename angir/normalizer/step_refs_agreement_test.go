package normalizer

import (
	"reflect"
	"regexp"
	"sort"
	"testing"

	"github.com/strogmv/ang/angir/flowsem"
)

var undeclaredMessage = regexp.MustCompile(`undefined flow variable '([^']+)' in \S+ arg '([^']+)'`)

// The three scope checks of a step — the normalizer's scope walk
// (validateFlowVariableScope), its ValidateStep and flowsem's Validate —
// read the same expressions out of the same arguments (flowexpr.StepRefs):
// each had its own table of an action's expression arguments, and they
// disagreed on 53 of 175 actions (backlog 87).
func TestStepScopeChecksReadTheSameArguments(t *testing.T) {
	cases := []struct {
		step FlowStep
		want []string // arg:name
	}{
		// flowsem dropped the `as` variable of list.Filter and map.Build.
		{FlowStep{Action: "list.Filter", Args: map[string]any{"from": "items", "as": "item", "condition": "item.Active", "output": "active"}}, []string{"from:items"}},
		{FlowStep{Action: "map.Build", Args: map[string]any{"from": "items", "as": "it", "key": "it.ID", "value": "it", "output": "byID"}}, []string{"from:items"}},
		// Arguments only one table knew.
		{FlowStep{Action: "time.Add", Args: map[string]any{"input": "start", "duration": "step", "output": "end"}}, []string{"duration:step", "input:start"}},
		{FlowStep{Action: "value.Coalesce", Args: map[string]any{"values": []any{"first", "second"}, "output": "v"}}, []string{"values:first", "values:second"}},
		{FlowStep{Action: "template.Render", Args: map[string]any{"template": "tpl", "data": "vars", "output": "html"}}, []string{"data:vars", "template:tpl"}},
		{FlowStep{Action: "errors.New", Args: map[string]any{"message": "msg", "status": "400"}}, []string{"message:msg"}},
		{FlowStep{Action: "claude.Chat", Args: map[string]any{"system": "prompt", "user_message": "question", "output": "answer"}}, []string{"system:prompt", "user_message:question"}},
		// Already agreed.
		{FlowStep{Action: "logic.Check", Args: map[string]any{"condition": "len(req.Lines) > limit", "throw": "too many"}}, []string{"condition:limit"}},
	}
	for _, tc := range cases {
		var walk, step, sem []string
		validateFlowVariableScope([]FlowStep{tc.step}, func(_ int, _ FlowStep, code, message, _ string) {
			if code == "UNDECLARED_FLOW_VAR" {
				walk = append(walk, undeclared(t, message))
			}
		})
		for _, e := range ValidateStep(tc.step, nil) {
			if e.Code == "UNDECLARED_FLOW_VAR" {
				step = append(step, undeclared(t, e.Message))
			}
		}
		for _, issue := range flowsem.Validate([]flowsem.Step{{Action: tc.step.Action, Args: tc.step.Args}}) {
			if issue.Code == "UNDECLARED_FLOW_VAR" {
				sem = append(sem, undeclared(t, issue.Message))
			}
		}
		for name, got := range map[string][]string{"scope walk": walk, "ValidateStep": step, "flowsem": sem} {
			sort.Strings(got)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s %v: %s reports %v, want %v", tc.step.Action, tc.step.Args, name, got, tc.want)
			}
		}
	}
}

func undeclared(t *testing.T, message string) string {
	t.Helper()
	m := undeclaredMessage.FindStringSubmatch(message)
	if m == nil {
		t.Fatalf("unexpected UNDECLARED_FLOW_VAR message %q", message)
	}
	return m[2] + ":" + m[1]
}
