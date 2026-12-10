package compiler_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler"
)

// emptyIOFiles: operations whose input or output is written as something —
// fields, a reference — that ends up with no fields, next to operations whose
// input/output is empty on purpose ({}) or not written at all.
var emptyIOFiles = map[string]string{
	"cue.mod/module.cue":   "module: \"example.com/app\"\nlanguage: version: \"v0.9.0\"\n",
	"cue/shared/page.cue":  "package shared\n\n#Page: {\n\titems: [...string]\n\ttotal: int\n}\n",
	"cue/domain/quote.cue": "package domain\n\n#QuoteView: {\n\t@dto(only=\"true\")\n\tid: string\n}\n",
	"cue/api/quotes.cue": `package api

import (
	"example.com/app/cue/domain"
	"example.com/app/cue/shared"
)

#Nothing: {}

// Empty on purpose, or not written: silent.
Ping: {
	service: "quotes"
	input: {}
	output: {}
}

Tick: {
	service: "quotes"
}

// A domain DTO is read from cue/domain (backlog 48): silent.
GetQuote: {
	service: "quotes"
	input: {id: string}
	output: domain.#QuoteView
}

// Another package is a stub while cue/api is evaluated: no fields.
ListPage: {
	service: "quotes"
	input: {id: string}
	output: shared.#Page
}

// Fields written, none of them a field of the response.
HiddenOnly: {
	service: "quotes"
	input: {
		_internal: string
	}
	output: {ok: bool}
}

// A reference to an empty definition.
ByRef: {
	service: "quotes"
	input: {id: string}
	output: #Nothing
}
`,
}

// An operation's input or output that resolves to no fields was silent: the
// root of backlog 48 (output: domain.#ContractView became an empty response).
// A struct with fields or a reference that ends up empty is reported; {} and
// an absent input/output are not (backlog 61).
func TestPipelineWarnsWhenADeclaredInputOrOutputHasNoFields(t *testing.T) {
	root := t.TempDir()
	for rel, text := range emptyIOFiles {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var diags []normalizer.Warning
	if _, err := compiler.RunSemanticPhasesWithOptions(root, compiler.PipelineOptions{
		WarningSink: func(w normalizer.Warning) { diags = append(diags, w) },
	}); err != nil {
		t.Fatalf("RunSemanticPhases: %v", err)
	}
	var got []string
	for _, d := range diags {
		if d.Code != "OPERATION_IO_EMPTY" {
			continue
		}
		got = append(got, d.Op+"."+strings.Fields(d.Message)[0])
		if d.Severity != "warn" || !strings.HasSuffix(d.File, "quotes.cue") || d.Line == 0 || d.Hint == "" {
			t.Errorf("diagnostic lacks severity/position/hint: %+v", d)
		}
		if d.Op == "ListPage" && !strings.Contains(d.Message, "shared.#Page") {
			t.Errorf("ListPage message should name the reference: %q", d.Message)
		}
	}
	sort.Strings(got)
	want := []string{"ByRef.output", "HiddenOnly.input", "ListPage.output"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("OPERATION_IO_EMPTY for %v, want %v; all diagnostics: %+v", got, want, diags)
	}
}
