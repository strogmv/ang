package compiler_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler"
)

func runPipelineFiles(t *testing.T, files map[string]string) ([]normalizer.Entity, []normalizer.Service, error) {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entities, services, _, _, _, _, _, _, _, err := compiler.RunPipeline(root)
	return entities, services, err
}

func methodByName(services []normalizer.Service, name string) *normalizer.Method {
	for si := range services {
		for mi := range services[si].Methods {
			if services[si].Methods[mi].Name == name {
				return &services[si].Methods[mi]
			}
		}
	}
	return nil
}

func fieldNames(e normalizer.Entity) string {
	names := make([]string, 0, len(e.Fields))
	for _, f := range e.Fields {
		names = append(names, f.Name+":"+f.Type)
	}
	return strings.Join(names, ",")
}

// An operation whose whole input or output is a domain DTO (domain.#X) gets
// its fields; the loader stubs the domain package while it reads cue/api, so
// the response used to be an empty struct (backlog 48).
func TestPipelineReadsWholeDomainInputAndOutput(t *testing.T) {
	_, services, err := runPipelineFiles(t, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/app\"\nlanguage: version: \"v0.9.0\"\n",
		"cue/domain/quote.cue": `package domain

#QuoteView: {
	@dto(only="true")
	id:    string
	total: float
	lines: [...#QuoteLine]
}

#QuoteLine: {
	@dto(only="true")
	sku: string
	qty: int
}
`,
		"cue/api/quotes.cue": `package api

import "example.com/app/cue/domain"

#Op: {
	service: string
	input?:  _
	output?: _
	...
}

GetQuote: #Op & {
	service: "quotes"
	input: {id: string}
	output: domain.#QuoteView
}

GetQuoteMerged: #Op & {
	service: "quotes"
	input: {id: string}
	output: domain.#QuoteView & {currency: string}
}

PutQuote: {
	service: "quotes"
	input: domain.#QuoteView
	output: {ok: bool}
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"GetQuote.output":       "id:string,total:float64,lines:[]domain.QuoteLine",
		"GetQuoteMerged.output": "id:string,total:float64,lines:[]domain.QuoteLine,currency:string",
		"PutQuote.input":        "id:string,total:float64,lines:[]domain.QuoteLine",
	} {
		op, side, _ := strings.Cut(name, ".")
		m := methodByName(services, op)
		if m == nil {
			t.Fatalf("no operation %s", op)
		}
		ent := m.Output
		if side == "input" {
			ent = m.Input
		}
		if got := fieldNames(ent); got != want {
			t.Errorf("%s fields = %s, want %s", name, got, want)
		}
	}
}

func TestPipelineRefusesWholeOutputOfNoDomainDTO(t *testing.T) {
	_, _, err := runPipelineFiles(t, map[string]string{
		"cue.mod/module.cue":   "module: \"example.com/app\"\nlanguage: version: \"v0.9.0\"\n",
		"cue/domain/quote.cue": "package domain\n\n#QuoteView: {\n\t@dto(only=\"true\")\n\tid: string\n}\n",
		"cue/api/quotes.cue": `package api

import "example.com/app/cue/domain"

GetQuote: {
	service: "quotes"
	input: {id: string}
	output: domain.#QuoteViw
}
`,
	})
	if err == nil || !strings.Contains(err.Error(), "QuoteViw") {
		t.Fatalf("expected an error naming domain.#QuoteViw, got %v", err)
	}
}

// A definition of cue/api used as a field type is a DTO of its own; it used
// to be "unknown entity type" unless moved to cue/domain (backlog 45).
func TestPipelineRegistersAPIDefinitionsUsedAsTypes(t *testing.T) {
	entities, services, err := runPipelineFiles(t, map[string]string{
		"cue/domain/quote.cue": "package domain\n\nQuote: {\n\tid: string\n}\n",
		"cue/api/quotes.cue": `package api

#QuoteLine: {
	sku: string
	qty: int
	tax?: #TaxLine
}

#TaxLine: {
	rate: float
}

#Unused: {x: string}

SubmitQuote: {
	service: "quotes"
	input: {
		quoteId: string
		lines: [...#QuoteLine]
	}
	output: {ok: bool}
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]normalizer.Entity{}
	for _, e := range entities {
		byName[e.Name] = e
	}
	for name, want := range map[string]string{
		"QuoteLine": "sku:string,qty:int,tax:domain.TaxLine",
		"TaxLine":   "rate:float64",
	} {
		e, ok := byName[name]
		if !ok {
			t.Fatalf("%s is not registered; entities: %v", name, entities)
		}
		if dto, _ := e.Metadata["dto"].(bool); !dto {
			t.Errorf("%s must be a DTO (no table)", name)
		}
		if got := fieldNames(e); got != want {
			t.Errorf("%s fields = %s, want %s", name, got, want)
		}
	}
	if _, ok := byName["Unused"]; ok {
		t.Error("a definition no operation uses stays out")
	}
	m := methodByName(services, "SubmitQuote")
	if got := fieldNames(m.Input); got != "quoteId:string,lines:[]domain.QuoteLine" {
		t.Errorf("SubmitQuote input = %s", got)
	}
}

func fieldByName(fields []normalizer.Field, name string) *normalizer.Field {
	for i := range fields {
		if fields[i].Name == name {
			return &fields[i]
		}
	}
	return nil
}

// A field written `domain.#X & {…}` — an object, a list item, a map value,
// at any depth — and a cue/api definition written that way get the
// definition's fields in front of the inline ones; the stubbed domain
// package left only the inline fields (backlog 58, the field-level half of
// item 48). A map value written `domain.#X` alone is a domain.X.
func TestPipelineReadsFieldLevelDomainUnification(t *testing.T) {
	entities, services, err := runPipelineFiles(t, map[string]string{
		"cue.mod/module.cue": "module: \"example.com/app\"\nlanguage: version: \"v0.9.0\"\n",
		"cue/domain/quote.cue": `package domain

#QuoteView: {
	@dto(only="true")
	id:    string
	total: float
}
`,
		"cue/api/quotes.cue": `package api

import "example.com/app/cue/domain"

#Wrapped: domain.#QuoteView & {note: string}

GetQuote: {
	service: "quotes"
	input: {id: string}
	output: {
		plain:  domain.#QuoteView
		quote:  domain.#QuoteView & {extra: string}
		quotes: [...domain.#QuoteView & {extra: string}]
		nested: [...{q: domain.#QuoteView & {extra: string}}]
		byId:   [string]: domain.#QuoteView & {extra: string}
		views:  [string]: domain.#QuoteView
		wrapped: [...{w: #Wrapped}]
	}
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	m := methodByName(services, "GetQuote")
	if m == nil {
		t.Fatal("no operation GetQuote")
	}
	out := m.Output.Fields
	items := func(path ...string) string {
		fields := out
		var f *normalizer.Field
		for _, name := range path {
			if f = fieldByName(fields, name); f == nil {
				t.Fatalf("no field %v in %s", path, fieldNames(normalizer.Entity{Fields: fields}))
			}
			fields = f.ItemFields
		}
		return f.ItemTypeName + "{" + fieldNames(normalizer.Entity{Fields: f.ItemFields}) + "}"
	}
	for _, c := range []struct {
		path []string
		want string
	}{
		{[]string{"quote"}, "GetQuoteResponseQuote{id:string,total:float64,extra:string}"},
		{[]string{"quotes"}, "GetQuoteResponseQuotesItem{id:string,total:float64,extra:string}"},
		{[]string{"nested", "q"}, "GetQuoteResponseNestedItemQ{id:string,total:float64,extra:string}"},
		{[]string{"byId"}, "GetQuoteResponseByIdValue{id:string,total:float64,extra:string}"},
	} {
		if got := items(c.path...); got != c.want {
			t.Errorf("%v = %s, want %s", c.path, got, c.want)
		}
	}
	if f := fieldByName(out, "plain"); f == nil || f.Type != "domain.QuoteView" {
		t.Errorf("plain = %+v, want domain.QuoteView", f)
	}
	if f := fieldByName(out, "views"); f == nil || normalizer.FieldShape(*f) != "map[string]domain.QuoteView" {
		t.Errorf("views shape = %q, want map[string]domain.QuoteView", normalizer.FieldShape(*f))
	}
	for _, e := range entities {
		if e.Name == "Wrapped" {
			if got, want := fieldNames(e), "id:string,total:float64,note:string"; got != want {
				t.Errorf("Wrapped = %s, want %s", got, want)
			}
		}
	}
}

// A cue/api definition used as a field type (#Card) is typed like an
// operation's own output (backlog 89): its objects and maps get their shapes,
// domain.#X & {…} keeps the definition's fields (item 58), and its nested
// types are entities, so the domain package and the SDK declare them (go
// build and tsc failed on []CardLinesItem; objects were any in TypeScript).
func TestPipelineTypesNestedFieldsOfAPIDefinitions(t *testing.T) {
	entities, _, err := runPipelineFiles(t, map[string]string{
		"cue.mod/module.cue":   "module: \"example.com/app\"\nlanguage: version: \"v0.9.0\"\n",
		"cue/domain/quote.cue": "package domain\n\n#QuoteView: {\n\t@dto(only=\"true\")\n\tid:    string\n\ttotal: float\n}\n",
		"cue/api/cards.cue": `package api

import "example.com/app/cue/domain"

#Card: {
	title: string
	meta: {color: string, size: int}
	lines: [...{sku: string, qty: int}]
	quotes: [...domain.#QuoteView & {extra: string}]
	quote: domain.#QuoteView & {extra: string}
	byKey: [string]: {n: int}
}

GetCards: {
	service: "cards"
	input: {id: string}
	output: {cards: [...#Card]}
}
`,
	})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]normalizer.Entity{}
	for _, e := range entities {
		byName[e.Name] = e
	}
	card, ok := byName["Card"]
	if !ok {
		t.Fatal("#Card is not registered")
	}
	names := func(fs []normalizer.Field) []string {
		var out []string
		for _, f := range fs {
			out = append(out, f.Name)
		}
		return out
	}
	for field, want := range map[string]string{"meta": "CardMeta", "quote": "CardQuote", "byKey": "map[string]CardByKeyValue"} {
		if f := fieldByName(card.Fields, field); f == nil || normalizer.FieldShape(*f) != want {
			t.Errorf("Card.%s shape = %v, want %s", field, f, want)
		}
	}
	if got := names(fieldByName(card.Fields, "quote").ItemFields); !reflect.DeepEqual(got, []string{"id", "total", "extra"}) {
		t.Errorf("Card.quote fields = %v, want the definition's and extra", got)
	}
	for item, want := range map[string][]string{
		"CardLinesItem":  {"sku", "qty"},
		"CardQuotesItem": {"id", "total", "extra"},
		"CardMeta":       {"color", "size"},
		"CardQuote":      {"id", "total", "extra"},
		"CardByKeyValue": {"n"},
	} {
		e, ok := byName[item]
		if !ok {
			t.Errorf("%s is not an entity: nothing declares it", item)
			continue
		}
		if got := names(e.Fields); !reflect.DeepEqual(got, want) {
			t.Errorf("%s fields = %v, want %v", item, got, want)
		}
		if e.Metadata["dto"] != true {
			t.Errorf("%s is not a DTO: %v", item, e.Metadata)
		}
	}
}
