package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/normalizer"
)

// format2Contract is a format-2 document with one GET whose parameters are
// params (YAML list items at the parameters indent) and one response schema.
func format2Contract(params, responseProps string) []byte {
	return []byte(`openapi: 3.0.3
info:
  x-ang-openapi-format: 2
paths:
  /orders/{orderId}:
    get:
      operationId: GetOrder
      parameters:
        - in: path
          name: orderId
          required: true
          schema: {type: string}
` + params + `      responses:
        '200':
          description: OK
          content:
            application/json:
              schema:
                $ref: '#/components/schemas/GetOrderResponse'
components:
  schemas:
    GetOrderResponse:
      type: object
      properties:
` + responseProps)
}

const orderStatusParam = `        - in: query
          name: status
          schema: {type: string}
`

// Item 57 of docs/tech-debt-backlog.md: GET inputs exist in OpenAPI only as
// parameters, and the gate read none of them.
func TestContractGateReportsParameterChanges(t *testing.T) {
	props := "        id: {type: string}\n"
	cases := []struct {
		name      string
		after     string
		breaking  []string
		additions []string
	}{
		{"unchanged", orderStatusParam, nil, nil},
		{"removed query parameter", "", []string{"removed parameter GET /orders/{orderId} query status"}, nil},
		{"optional parameter becomes required", `        - in: query
          name: status
          required: true
          schema: {type: string}
`, []string{"parameter became required GET /orders/{orderId} query status"}, nil},
		{"parameter changes type", `        - in: query
          name: status
          schema: {type: integer}
`, []string{"changed parameter type GET /orders/{orderId} query status (string -> integer)"}, nil},
		{"new required header", orderStatusParam + `        - in: header
          name: X-Tenant
          required: true
          schema: {type: string}
`, []string{"added required parameter GET /orders/{orderId} header X-Tenant"}, nil},
		{"new optional query parameter", orderStatusParam + `        - in: query
          name: page
          schema: {type: integer}
`, nil, []string{"added parameter GET /orders/{orderId} query page"}},
		{"query parameter moves to a header", `        - in: header
          name: status
          schema: {type: string}
`, []string{"removed parameter GET /orders/{orderId} query status"}, []string{"added parameter GET /orders/{orderId} header status"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diff, err := diffOpenAPIContracts(format2Contract(orderStatusParam, props), format2Contract(tc.after, props))
			if err != nil {
				t.Fatal(err)
			}
			if diff.Transition {
				t.Fatal("two format-2 documents are no transition")
			}
			if got, want := strings.Join(diff.BreakingChanges, "\n"), strings.Join(tc.breaking, "\n"); got != want {
				t.Errorf("breaking:\n%s\nwant:\n%s", got, want)
			}
			if got, want := strings.Join(diff.Additions, "\n"), strings.Join(tc.additions, "\n"); got != want {
				t.Errorf("additions:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// Item 54: format 1 lower-cased every name, so a rename that only changed
// case was invisible to the gate. Format 2 compares the JSON names.
func TestContractGateSeesARenameThatOnlyChangesCase(t *testing.T) {
	before := format2Contract(orderStatusParam, "        legalName: {type: string}\n")
	after := format2Contract(orderStatusParam, "        legalname: {type: string}\n")
	diff, err := diffOpenAPIContracts(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(diff.BreakingChanges, "\n"); got != "removed field GetOrderResponse.legalName" {
		t.Fatalf("breaking: %q", got)
	}
}

// The first build with format 2 compares the format-1 document the previous
// generator wrote for the same API (testdata/openapi_format1.yaml) as format 1
// described it: the new names, $refs, path parameters, the body without its
// path and injected fields and the WebSocket as a GET are no change, so no
// --accept-contract is needed and nothing real is waved through.
func TestContractGateComparesFormat1AsFormat1DescribedIt(t *testing.T) {
	format1, err := os.ReadFile(filepath.Join("testdata", "openapi_format1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	format2 := emitShopOpenAPI(t)
	if !bytes.Contains(format2, []byte("x-ang-openapi-format: 2")) {
		t.Fatalf("the generator writes format 2:\n%s", format2)
	}
	for name, pair := range map[string][2][]byte{"format 1 -> 2": {format1, format2}, "format 2 -> 1": {format2, format1}} {
		diff, err := diffOpenAPIContracts(pair[0], pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if !diff.Transition {
			t.Fatalf("%s: a format change is a transition", name)
		}
		if len(diff.BreakingChanges) != 0 {
			t.Fatalf("%s: the change of format alone is no breaking change:\n%s", name, strings.Join(diff.BreakingChanges, "\n"))
		}
	}
	// Format 1 had neither the WebSocket operation nor entity schemas, so
	// the comparison leaves them out.
	diff, _ := diffOpenAPIContracts(format1, format2)
	if len(diff.Additions) != 0 {
		t.Fatalf("additions:\n%s", strings.Join(diff.Additions, "\n"))
	}

	// Real breaks made in the same build are still refused.
	endpoints, services, entities := shopAPIModel()
	methods := services[0].Methods
	methods[0].Input.Fields = append(methods[0].Input.Fields[:1], methods[0].Input.Fields[2])                   // GetCompany drops includeUsers
	methods[2].Input.Fields[1].Type = "int"                                                                     // UpdateCompany.name becomes a number
	methods[2].Output.Fields = methods[2].Output.Fields[:1]                                                     // UpdateCompanyResponse drops company
	methods[1].Input.Fields[0].IsOptional = false                                                               // ListCompanies.status becomes required
	methods[3].Input.Fields = append(methods[3].Input.Fields, normalizer.Field{Name: "reason", Type: "string"}) // DeleteCompany needs a reason
	broken := emitOpenAPIFor(t, endpoints, services, entities)
	diff, err = diffOpenAPIContracts(format1, broken)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"added required field DeleteCompanyRequest.reason",
		"changed field type UpdateCompanyRequest.name (string -> integer)",
		"parameter became required GET /companies query status",
		"removed field GetCompanyRequest.includeusers",
		"removed field UpdateCompanyResponse.company",
		"removed parameter GET /companies/{companyId} query includeusers",
	}
	if got := strings.Join(diff.BreakingChanges, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("breaking:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
}

// While the release baseline is still format 1 and the previous generation
// already format 2, the two comparisons would not see the same things; the
// gate then judges every change since the previous generation.
func TestContractGateWithAFormat1ReleaseGatesAgainstThePreviousGeneration(t *testing.T) {
	format1, err := os.ReadFile(filepath.Join("testdata", "openapi_format1.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	backend := releaseRepo(t, map[string]string{"api/openapi.yaml": string(format1)})
	contract := filepath.Join(backend, "api", "openapi.yaml")
	previous := emitShopOpenAPI(t)
	endpoints, services, entities := shopAPIModel()
	services[0].Methods[0].Input.Fields[1].Metadata = map[string]any{normalizer.FieldMetaHeader: "X-Include-Users"}
	current := emitOpenAPIFor(t, endpoints, services, entities)

	var log []string
	logf := func(format string, args ...any) { log = append(log, format) }
	refusal := checkContractGate(contract, previous, current, resolveReleaseBaseline("HEAD"), false, logf)
	if refusal == nil || !strings.Contains(refusal.err.Error(), "removed parameter GET /companies/{companyId} query includeUsers") {
		t.Fatalf("a query parameter that became a header must be refused, got %v", refusal)
	}
	if !strings.Contains(strings.Join(log, "\n"), "differ in OpenAPI format") {
		t.Fatalf("the gate says why it does not use the release baseline:\n%s", strings.Join(log, "\n"))
	}
	// The transition build itself (previous = release = format 1) passes.
	if refusal := checkContractGate(contract, format1, previous, resolveReleaseBaseline("HEAD"), false, func(string, ...any) {}); refusal != nil {
		t.Fatalf("the transition build needs no --accept-contract: %v", refusal.err)
	}
}

// Item 55 (second half): `ang api-diff` had its own line-based YAML reader
// and rules; it now prints the gate's diff. A request field that becomes
// required and a removed parameter break clients; a response that gains a
// required field does not.
func TestAPIDiffUsesTheContractGateRules(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.yaml")
	current := filepath.Join(dir, "current.yaml")
	writeTestFile(t, base, string(contractWith(quoteSchemasBefore)))
	writeTestFile(t, current, string(contractWith(`    QuoteRequest:
      required: [id, note]
      properties:
        id: {type: string}
        note: {type: string}
    QuoteResponse:
      required: [id, total, currency]
      properties:
        id: {type: string}
        total: {type: number}
        currency: {type: string}
        lines: {type: array, items: {$ref: '#/components/schemas/QuoteLine'}}
    QuoteLine:
      required: [sku]
      properties:
        sku: {type: string}
    SharedLine:
      required: [sku]
      properties:
        sku: {type: string}
`)))
	var out bytes.Buffer
	if err := apiDiff(&out, base, current); err != nil {
		t.Fatal(err)
	}
	want := `API Diff Report
--------------
Breaking changes:
  - field became required QuoteRequest.note
Additions:
  - added field QuoteResponse.currency
Recommended semver bump: major
`
	if out.String() != want {
		t.Fatalf("api-diff:\n%s\nwant:\n%s", out.String(), want)
	}

	writeTestFile(t, base, string(format2Contract(orderStatusParam, "        id: {type: string}\n")))
	writeTestFile(t, current, string(format2Contract("", "        id: {type: string}\n")))
	out.Reset()
	if err := apiDiff(&out, base, current); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "  - removed parameter GET /orders/{orderId} query status") {
		t.Fatalf("api-diff reports parameters:\n%s", out.String())
	}
}
