package flowexpr

import (
	"reflect"
	"testing"
)

func TestStepRefs(t *testing.T) {
	render := func(refs []StepRef) []string {
		var out []string
		for _, r := range refs {
			s := r.Arg + "=" + r.Expr
			for name := range r.Local {
				s += "|" + name
			}
			out = append(out, s)
		}
		return out
	}
	cases := []struct {
		action string
		args   map[string]any
		want   []string
	}{
		// A map's values in key order; a list's items; text only from strings.
		{"http.Call", map[string]any{"url": "base", "timeout": 5, "headers": map[string]any{"b": "tok", "a": "id"}}, []string{"url=base", "headers=id", "headers=tok"}},
		{"logic.Call", map[string]any{"func": "s.Do", "args": []any{"ctx", " req ", "ctx"}}, []string{"args=ctx", "args=req"}},
		// value, else input.
		{"time.Parse", map[string]any{"value": "req.At", "input": "raw"}, []string{"value=req.At"}},
		{"time.Parse", map[string]any{"input": "raw"}, []string{"input=raw"}},
		// The step's own variable.
		{"list.Filter", map[string]any{"from": "items", "as": "item", "condition": "item.Active"}, []string{"from=items", "condition=item.Active|item"}},
		{"list.Filter", map[string]any{"from": "items", "as": "type", "condition": "type.Active"}, []string{"from=items", "condition=type.Active"}},
		// An action the table does not know reads the common arguments.
		{"custom.Thing", map[string]any{"input": "a", "headers": map[string]string{"k": "b"}, "flag": "c"}, []string{"input=a", "headers=b"}},
	}
	for _, tc := range cases {
		if got := render(StepRefs(tc.action, tc.args)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s %v: %v, want %v", tc.action, tc.args, got, tc.want)
		}
	}
}

func TestRefArgs(t *testing.T) {
	for action, want := range map[string][]string{
		"repo.Query":     {"input", "args"},
		"storage.Upload": {"data", "input", "key"},
		"list.Filter":    {"from", "condition"},
		"claude.Chat":    {"system", "system_context", "user_message", "history", "model"},
	} {
		if got := RefArgs(action); !reflect.DeepEqual(got, want) {
			t.Errorf("RefArgs(%s) = %v, want %v", action, got, want)
		}
	}
}

func TestUndeclaredNames(t *testing.T) {
	declared := map[string]bool{"items": true}
	got := UndeclaredNames("list.Filter", map[string]any{"from": "items", "as": "item", "condition": "item.Price > limit && strings.HasPrefix(item.Name, prefix)"}, func(name string) bool { return declared[name] })
	want := []Undeclared{{Arg: "condition", Name: "limit"}, {Arg: "condition", Name: "prefix"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UndeclaredNames = %v, want %v", got, want)
	}
}
