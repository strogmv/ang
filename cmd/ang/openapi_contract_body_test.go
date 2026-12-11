package main

import (
	"strings"
	"testing"
)

// updateOrderContract is a format-2 document with one PUT: body is its
// requestBody block (at the operation's indent, "" for none), response the
// media types of its 200 answer, request and response the properties of
// UpdateOrderRequest and UpdateOrderResponse.
func updateOrderContract(body, response, request, responseProps string) []byte {
	return []byte(`openapi: 3.0.3
info:
  x-ang-openapi-format: 2
paths:
  /orders/{orderId}:
    put:
      operationId: UpdateOrder
      parameters:
        - in: path
          name: orderId
          required: true
          schema: {type: string}
` + body + `      responses:
        '200':
          description: OK
          content:
` + response + `components:
  schemas:
    UpdateOrderRequest:
      type: object
      properties:
` + request + `    UpdateOrderResponse:
      type: object
      properties:
` + responseProps + `    OrderPatch:
      type: object
      properties:
        note: {type: string}
`)
}

const (
	jsonBody = `      requestBody:
        content:
          application/json:
            schema: {$ref: '#/components/schemas/UpdateOrderRequest'}
`
	jsonResponse = `            application/json:
              schema: {$ref: '#/components/schemas/UpdateOrderResponse'}
`
	orderRequestProps  = "        note: {type: string}\n"
	orderResponseProps = "        ok: {type: boolean}\n"
)

type contractCase struct {
	name      string
	before    []byte
	after     []byte
	breaking  []string
	additions []string
}

func runContractCases(t *testing.T, cases []contractCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			diff, err := diffOpenAPIContracts(tc.before, tc.after)
			if err != nil {
				t.Fatal(err)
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

// Item 82 of docs/tech-debt-backlog.md: the gate compared what the schemas
// of a body held, not the body itself: whether one must be sent, which
// schema it is, the content types it may come in; nor the answer's schema.
func TestContractGateReportsBodyChanges(t *testing.T) {
	base := updateOrderContract(jsonBody, jsonResponse, orderRequestProps, orderResponseProps)
	with := func(body, response string) []byte {
		return updateOrderContract(body, response, orderRequestProps, orderResponseProps)
	}
	required := strings.Replace(jsonBody, "requestBody:\n", "requestBody:\n        required: true\n", 1)
	multipart := jsonBody + `          multipart/form-data:
            schema:
              type: object
              properties:
                file: {type: string, format: binary}
`
	runContractCases(t, []contractCase{
		{name: "unchanged", before: base, after: base},
		{name: "body becomes required", before: base, after: with(required, jsonResponse),
			breaking: []string{"request body became required PUT /orders/{orderId}"}},
		{name: "body no longer required", before: with(required, jsonResponse), after: base,
			additions: []string{"request body no longer required PUT /orders/{orderId}"}},
		{name: "body is another schema", before: base, after: with(strings.Replace(jsonBody, "UpdateOrderRequest", "OrderPatch", 1), jsonResponse),
			breaking: []string{"changed request body PUT /orders/{orderId} application/json (#/components/schemas/UpdateOrderRequest -> #/components/schemas/OrderPatch)"}},
		{name: "content type dropped", before: with(multipart, jsonResponse), after: base,
			breaking: []string{"request body no longer accepts multipart/form-data PUT /orders/{orderId}"}},
		{name: "content type added", before: base, after: with(multipart, jsonResponse),
			additions: []string{"request body accepts multipart/form-data PUT /orders/{orderId}"}},
		{name: "body removed", before: base, after: with("", jsonResponse),
			breaking: []string{"removed request body PUT /orders/{orderId}"}},
		{name: "optional body added", before: with("", jsonResponse), after: base,
			additions: []string{"added request body PUT /orders/{orderId}"}},
		{name: "required body added", before: with("", jsonResponse), after: with(required, jsonResponse),
			breaking: []string{"request body became required PUT /orders/{orderId}"}},
		{name: "answer is another schema", before: base, after: with(jsonBody, strings.Replace(jsonResponse, "UpdateOrderResponse", "OrderPatch", 1)),
			breaking: []string{"changed response PUT /orders/{orderId} 200 application/json (#/components/schemas/UpdateOrderResponse -> #/components/schemas/OrderPatch)"}},
		{name: "answer changes content type", before: base, after: with(jsonBody, `            application/pdf:
              schema: {type: string, format: binary}
`),
			breaking:  []string{"response no longer sends application/json PUT /orders/{orderId} 200"},
			additions: []string{"response sends application/pdf PUT /orders/{orderId} 200"}},
	})
}

// Item 82: a field's format and nullability were not compared. A request
// that may now carry less (a format added, null no longer allowed) and an
// answer that may now carry more (a format dropped, null allowed) break a
// client; the other directions do not.
func TestContractGateReportsFormatAndNullableChanges(t *testing.T) {
	doc := func(request, response string) []byte {
		return updateOrderContract(jsonBody, jsonResponse, request, response)
	}
	plain := doc(orderRequestProps, orderResponseProps)
	runContractCases(t, []contractCase{
		{name: "request field gains a format", before: plain, after: doc("        note: {type: string, format: email}\n", orderResponseProps),
			breaking: []string{"changed field format UpdateOrderRequest.note (none -> email)"}},
		{name: "request field loses its format", before: doc("        note: {type: string, format: email}\n", orderResponseProps), after: plain,
			additions: []string{"changed field format UpdateOrderRequest.note (email -> none)"}},
		{name: "answer field loses its format", before: doc(orderRequestProps, "        at: {type: string, format: date-time}\n"), after: doc(orderRequestProps, "        at: {type: string}\n"),
			breaking: []string{"changed field format UpdateOrderResponse.at (date-time -> none)"}},
		{name: "answer field gains a format", before: doc(orderRequestProps, "        at: {type: string}\n"), after: doc(orderRequestProps, "        at: {type: string, format: date-time}\n"),
			additions: []string{"changed field format UpdateOrderResponse.at (none -> date-time)"}},
		{name: "answer integer widens", before: doc(orderRequestProps, "        n: {type: integer, format: int32}\n"), after: doc(orderRequestProps, "        n: {type: integer, format: int64}\n"),
			breaking: []string{"changed field format UpdateOrderResponse.n (int32 -> int64)"}},
		{name: "list items gain a format", before: doc("        tags: {type: array, items: {type: string}}\n", orderResponseProps), after: doc("        tags: {type: array, items: {type: string, format: uuid}}\n", orderResponseProps),
			breaking: []string{"changed field format UpdateOrderRequest.tags (none -> []uuid)"}},
		{name: "answer field becomes nullable", before: plain, after: doc(orderRequestProps, "        ok: {type: boolean, nullable: true}\n"),
			breaking: []string{"field became nullable UpdateOrderResponse.ok"}},
		{name: "request field becomes nullable", before: plain, after: doc("        note: {type: string, nullable: true}\n", orderResponseProps),
			additions: []string{"field became nullable UpdateOrderRequest.note"}},
		{name: "request field no longer nullable", before: doc("        note: {type: string, nullable: true}\n", orderResponseProps), after: plain,
			breaking: []string{"field no longer nullable UpdateOrderRequest.note"}},
		{name: "nullable entity reference", before: doc(orderRequestProps, "        patch: {$ref: '#/components/schemas/OrderPatch'}\n"), after: doc(orderRequestProps, "        patch:\n          nullable: true\n          allOf:\n            - $ref: '#/components/schemas/OrderPatch'\n"),
			breaking: []string{"field became nullable UpdateOrderResponse.patch"}},
		{name: "parameter gains a format", before: format2Contract(orderStatusParam, "        id: {type: string}\n"), after: format2Contract(`        - in: query
          name: status
          schema: {type: string, format: date}
`, "        id: {type: string}\n"),
			breaking: []string{"changed parameter format GET /orders/{orderId} query status (none -> date)"}},
	})
}
