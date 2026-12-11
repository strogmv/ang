package flowir

import (
	"reflect"
	"regexp"
	"sort"
	"testing"

	"github.com/strogmv/ang/angir/flowsem"
	"github.com/strogmv/ang/angir/normalizer"
)

var quotedName = regexp.MustCompile(`["']([A-Za-z_][A-Za-z0-9_]*)["']`)

// The three scope checks — the normalizer's (UNDECLARED_FLOW_VAR), flowsem's
// (UNDECLARED_FLOW_VAR) and this checker's (FLOW_VARIABLE_UNKNOWN) — report
// the same names for the same condition: they share flowexpr.Roots and
// flowexpr.KnownRoot instead of three walkers with three lists of known
// names (backlog 55).
func TestScopeChecksAgreeOnFlowVariables(t *testing.T) {
	cases := map[string][]string{
		`utf8.RuneCountInString(req.Name) > 0`:             nil,
		`helper(req.Name)`:                                 nil,
		`time.Now().After(req.At) && time.RFC3339 != ""`:   nil,
		`slog.LevelInfo > 0`:                               nil,
		`struct{ a string }{a: req.Name}.a != ""`:          nil,
		`unknownpkg.Thing(req.Name)`:                       {"unknownpkg"},
		`item.Valid()`:                                     {"item"},
		`len(items[idx].Name) > 0`:                         {"idx", "items"},
		`max(limit, 1) > 0`:                                {"limit"},
		`apply(func(local int) bool { return local > 0 })`: nil,
	}
	for condition, want := range cases {
		step := normalizer.FlowStep{Action: "logic.Check", Args: map[string]any{"condition": condition, "throw": "bad"}}

		var fromNormalizer []string
		for _, e := range normalizer.ValidateStep(step, nil) {
			if e.Code == "UNDECLARED_FLOW_VAR" {
				fromNormalizer = append(fromNormalizer, quotedName.FindStringSubmatch(e.Message)[1])
			}
		}
		var fromFlowsem []string
		for _, issue := range flowsem.Validate([]flowsem.Step{{Action: step.Action, Args: step.Args}}) {
			if issue.Code == "UNDECLARED_FLOW_VAR" {
				fromFlowsem = append(fromFlowsem, quotedName.FindStringSubmatch(issue.Message)[1])
			}
		}
		var fromChecker []string
		service := normalizer.Service{Methods: []normalizer.Method{{
			Name: "Run",
			Input: normalizer.Entity{Name: "RunRequest", Fields: []normalizer.Field{
				{Name: "name", Type: "string"}, {Name: "at", Type: "time.Time"},
			}},
			Output: normalizer.Entity{Name: "RunResponse"},
			Flow:   []normalizer.FlowStep{step},
		}}}
		for _, issue := range Check(Program{Services: []normalizer.Service{service}}) {
			if issue.Code == "FLOW_VARIABLE_UNKNOWN" {
				fromChecker = append(fromChecker, quotedName.FindStringSubmatch(issue.Message)[1])
			}
		}
		for name, got := range map[string][]string{"normalizer": fromNormalizer, "flowsem": fromFlowsem, "flowir": fromChecker} {
			sort.Strings(got)
			if len(got) == 0 && len(want) == 0 {
				continue
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s reports %v, want %v", condition, name, got, want)
			}
		}
	}
}
