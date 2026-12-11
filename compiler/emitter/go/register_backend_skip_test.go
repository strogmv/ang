package goemitter

import (
	"strings"
	"testing"

	"github.com/strogmv/ang/compiler/emitter"
	"github.com/strogmv/ang/compiler/generator"
)

// The names target.backend_skip accepts are the registered steps that carry
// them, one to one, and each is its step's name in kebab case.
func TestBackendSkipNamesTheStepsThatCarryThem(t *testing.T) {
	reg := generator.NewStepRegistry()
	Register(reg, RegisterInput{})
	if err := reg.Err(); err != nil {
		t.Fatal(err)
	}
	carried := map[string]string{}
	for _, step := range reg.Steps() {
		if step.SkipKey != "" {
			carried[step.SkipKey] = step.Name
		}
	}
	if len(carried) != len(emitter.BackendOutputs) {
		t.Fatalf("steps with a SkipKey %v, BackendOutputs has %d entries", carried, len(emitter.BackendOutputs))
	}
	for _, o := range emitter.BackendOutputs {
		if carried[o.Key] != o.Step {
			t.Errorf("backend output %q: BackendOutputs names step %q, the registry %q", o.Key, o.Step, carried[o.Key])
		}
		if want := strings.ToLower(strings.ReplaceAll(o.Step, " ", "-")); o.Key != want {
			t.Errorf("backend output %q is not its step's name %q in kebab case (%q)", o.Key, o.Step, want)
		}
	}
}
