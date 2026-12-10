package flowexpr

import (
	"reflect"
	"testing"
)

// The cases item 50 fixed in three walkers, and what the walkers disagreed
// on (backlog 55): a func literal's own names, a composite literal key, the
// root of a non-standard package call, an index inside a selector.
func TestRoots(t *testing.T) {
	cases := map[string][]string{
		`isValidIBAN(req.Iban)`: {"req"},
		`utf8.RuneCountInString(strings.TrimSpace(req.Name)) <= max`: {"max", "req"},
		`quote.Total > 0 && quote.Valid()`:                           {"quote"},
		`helper(total) + total`:                                      {"total"},
		`pkgVar.Field.Call()`:                                        {"pkgVar"},
		`cfg.Limit(x) > cfg.Base`:                                    {"cfg", "x"},
		`unknownpkg.Thing(req.Name)`:                                 {"req", "unknownpkg"},
		`item.Valid()`:                                               {"item"},
		`len(items[idx].Name) > 0`:                                   {"idx", "items"},
		`port.X{ID: id, Name: struct{ name string }{name: n}.name}`:  {"id", "n", "port"},
		`apply(func(local int) bool { return local > outer })`:       nil,
		`time.Now().After(req.At)`:                                   {"req"},
		`strings == nil || strings.ToUpper(x) == ""`:                 {"nil", "strings", "x"},
		`time.RFC3339 != ""`:                                         {"time"},
	}
	for expr, want := range cases {
		got := Roots(expr)
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: roots %v, want %v", expr, got, want)
		}
	}
	if got := Roots("a +"); got != nil {
		t.Errorf("an expression that does not parse has no roots, got %v", got)
	}
}

func TestKnownRoot(t *testing.T) {
	for _, name := range []string{"req", "resp", "ctx", "s", "tx", "err", "time", "slog", "helpers", "len", "nil", "float64", "Status", ""} {
		if !KnownRoot(name) {
			t.Errorf("%q is known", name)
		}
	}
	for _, name := range []string{"item", "quote", "unknownpkg", "utf8"} {
		if KnownRoot(name) {
			t.Errorf("%q is not known", name)
		}
	}
}
