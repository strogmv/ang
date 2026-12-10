package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/strogmv/ang/compiler/emitter"
	"gopkg.in/yaml.v3"
)

// The one OpenAPI comparison of ANG: the build's contract gate, `ang
// api-diff` and `ang doctor` all read diffOpenAPIContracts.

type openAPIContractDiff struct {
	AddedOperations   []string
	RemovedOperations []string
	// BreakingChanges are the messages of Breaking, sorted.
	BreakingChanges []string
	Breaking        []contractChange
	// Additions break no client: operations, schemas, fields, optional
	// parameters.
	Additions []string
	// Transition: one document predates OpenAPI format 2, so both were
	// compared as format 1 described the API (see legacy below).
	Transition bool
}

// contractChange is one breaking change: At names what it touches (an
// operation, a schema, schema.field or operation+parameter), Message
// describes it.
type contractChange struct {
	At      string
	Message string
}

// diffOpenAPIContractsWithRecovery lets a fixed generator replace a malformed
// generated baseline. The current contract is still parsed strictly; only the
// unusable previous baseline is discarded.
func diffOpenAPIContractsWithRecovery(previous, current []byte) (openAPIContractDiff, bool, error) {
	diff, err := diffOpenAPIContracts(previous, current)
	if err == nil || !strings.HasPrefix(err.Error(), "parse previous OpenAPI") {
		return diff, false, err
	}
	diff, currentErr := diffOpenAPIContracts(nil, current)
	if currentErr != nil {
		return openAPIContractDiff{}, false, currentErr
	}
	return diff, true, nil
}

// openAPIDocumentFormat is a document's info.x-ang-openapi-format: 1 when it
// has none, 0 for an empty document.
func openAPIDocumentFormat(data []byte) int {
	if len(strings.TrimSpace(string(data))) == 0 {
		return 0
	}
	var doc struct {
		Info struct {
			Format int `yaml:"x-ang-openapi-format"`
		} `yaml:"info"`
	}
	if yaml.Unmarshal(data, &doc) != nil || doc.Info.Format == 0 {
		return 1
	}
	return doc.Info.Format
}

// diffOpenAPIContracts lists what changed between two contracts and what of
// it breaks a client built against the previous one.
//
// Format 1 (no info.x-ang-openapi-format) lower-cased every name and wrote
// entity, any and map fields as strings, listed no path parameter, and put
// path, header, query and auth-injected inputs into the request schema. When
// one document is format 1 and the other is not, both are read as format 1
// would have written the API (legacy): names compared case- and
// separator-blind, $refs to entities, any and untyped objects as the string
// format 1 wrote, the inputs format 2 lists as parameters or x-ang-inject
// put back into <Op>Request, and WebSocket operations left out (format 1 had
// none). So the change of format itself is no change, and everything format
// 1 could see is still judged; the next build compares format 2 in full.
func diffOpenAPIContracts(previous, current []byte) (openAPIContractDiff, error) {
	beforeDoc, err := parseOpenAPIDocument(previous)
	if err != nil {
		return openAPIContractDiff{}, fmt.Errorf("parse previous OpenAPI: %w", err)
	}
	afterDoc, err := parseOpenAPIDocument(current)
	if err != nil {
		return openAPIContractDiff{}, fmt.Errorf("parse generated OpenAPI: %w", err)
	}
	beforeFormat, afterFormat := openAPIDocumentFormat(previous), openAPIDocumentFormat(current)
	legacy := beforeFormat > 0 && afterFormat > 0 && (beforeFormat < emitter.OpenAPIFormat) != (afterFormat < emitter.OpenAPIFormat)
	before := readOpenAPIContract(beforeDoc, beforeFormat, legacy)
	after := readOpenAPIContract(afterDoc, afterFormat, legacy)
	if legacy {
		// Format 1 wrote a WebSocket as method "ws", which is no operation;
		// its input and output schemas go with it.
		for _, id := range append(before.websockets, after.websockets...) {
			for _, name := range []string{id + "Request", id + "Response"} {
				delete(before.schemas, name)
				delete(after.schemas, name)
			}
		}
	}
	uses := openAPISchemaUses(beforeDoc)
	for name, use := range openAPISchemaUses(afterDoc) {
		uses[name] |= use
	}

	diff := openAPIContractDiff{Transition: legacy}
	breaking := func(at, format string, args ...any) {
		diff.Breaking = append(diff.Breaking, contractChange{At: at, Message: fmt.Sprintf(format, args...)})
	}
	addition := func(format string, args ...any) {
		diff.Additions = append(diff.Additions, fmt.Sprintf(format, args...))
	}
	for key := range after.operations {
		if _, exists := before.operations[key]; !exists {
			diff.AddedOperations = append(diff.AddedOperations, key)
			addition("added operation %s", key)
		}
	}
	for key, oldOp := range before.operations {
		newOp, exists := after.operations[key]
		if !exists {
			diff.RemovedOperations = append(diff.RemovedOperations, key)
			breaking(key, "removed operation %s", key)
			continue
		}
		diffOpenAPIParameters(key, oldOp, newOp, breaking, addition)
	}
	diffOpenAPISchemas(before.schemas, after.schemas, uses, breaking, addition)

	sort.Strings(diff.AddedOperations)
	sort.Strings(diff.RemovedOperations)
	sort.Strings(diff.Additions)
	sort.Slice(diff.Breaking, func(i, j int) bool { return diff.Breaking[i].Message < diff.Breaking[j].Message })
	for _, change := range diff.Breaking {
		diff.BreakingChanges = append(diff.BreakingChanges, change.Message)
	}
	return diff, nil
}

func parseOpenAPIDocument(data []byte) (map[string]any, error) {
	doc := map[string]any{}
	if len(strings.TrimSpace(string(data))) == 0 {
		return doc, nil
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// openAPIContract is what a client depends on: operations with their
// parameters, and component schemas with their fields.
type openAPIContract struct {
	operations map[string]contractOperation // "GET /path"
	schemas    map[string]contractSchema
	// websockets are the operationIds of WebSocket operations a format-2
	// document has and a format-1 comparison leaves out.
	websockets []string
}

type contractOperation struct {
	id        string
	method    string
	websocket bool                     // x-ang-websocket
	params    map[string]contractParam // by parameterKey
}

type contractParam struct {
	in, name string
	// field is the input field a header fills (x-ang-field), else name.
	field    string
	required bool
	// unknown: rebuilt for a format-1 comparison without its required flag
	// or type (legacy); those are not judged.
	requiredUnknown bool
	sig             string // "" = type unknown
}

type contractSchema struct {
	properties map[string]contractProperty // by propertyKey
	synthetic  bool                        // rebuilt for a format-1 comparison
}

type contractProperty struct {
	name     string
	sig      string // "" = type unknown
	required bool
	// rebuilt: a format-1 request field that format 2 lists as a
	// parameter or as x-ang-inject (legacy); its required flag is unknown.
	rebuilt bool
}

// contractKey is how a name is matched: as written, or for a format-1
// comparison lower-cased and without separators (format 1 lower-cased the
// CUE name, format 2 writes the JSON name: legal_name → legalName).
func contractKey(name string, legacy bool) string {
	if !legacy {
		return name
	}
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parameterKey(in, name string, legacy bool) string {
	if legacy {
		// Format 1 listed path inputs of a GET as query parameters.
		return "parameter " + contractKey(name, true)
	}
	if in == "header" {
		name = strings.ToLower(name)
	}
	return in + " " + name
}

var openAPIMethods = map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}

func readOpenAPIContract(doc map[string]any, format int, legacy bool) openAPIContract {
	contract := openAPIContract{operations: map[string]contractOperation{}, schemas: map[string]contractSchema{}}
	components, _ := doc["components"].(map[string]any)
	rawSchemas, _ := components["schemas"].(map[string]any)
	entities := map[string]bool{}
	for name, raw := range rawSchemas {
		if schema, ok := raw.(map[string]any); ok && schema["x-ang-entity"] == true {
			entities[name] = true
		}
	}
	rebuild := legacy && format >= emitter.OpenAPIFormat
	for name, raw := range rawSchemas {
		if rebuild && entities[name] {
			continue // format 1 wrote entities as strings, it had no schema for them
		}
		schema, _ := raw.(map[string]any)
		required := map[string]bool{}
		if list, ok := schema["required"].([]any); ok {
			for _, item := range list {
				if field, ok := item.(string); ok {
					required[contractKey(field, legacy)] = true
				}
			}
		}
		out := contractSchema{properties: map[string]contractProperty{}}
		properties, _ := schema["properties"].(map[string]any)
		for field, definition := range properties {
			key := contractKey(field, legacy)
			out.properties[key] = contractProperty{name: field, sig: schemaSignature(definition, legacy, entities), required: required[key]}
		}
		contract.schemas[name] = out
	}

	paths, _ := doc["paths"].(map[string]any)
	for path, rawItem := range paths {
		item, _ := rawItem.(map[string]any)
		shared := readParameters(item["parameters"], legacy, entities)
		for method, rawOp := range item {
			method = strings.ToLower(strings.TrimSpace(method))
			if !openAPIMethods[method] {
				continue
			}
			fields, _ := rawOp.(map[string]any)
			op := contractOperation{method: method, params: map[string]contractParam{}}
			op.id, _ = fields["operationId"].(string)
			op.websocket = fields["x-ang-websocket"] == true
			for key, param := range shared {
				op.params[key] = param
			}
			for key, param := range readParameters(fields["parameters"], legacy, entities) {
				op.params[key] = param
			}
			if rebuild && op.websocket {
				contract.websockets = append(contract.websockets, op.id)
				continue
			}
			if rebuild {
				rebuildFormat1Inputs(&contract, &op, fields)
			}
			contract.operations[strings.ToUpper(method)+" "+path] = op
		}
	}
	return contract
}

func readParameters(node any, legacy bool, entities map[string]bool) map[string]contractParam {
	out := map[string]contractParam{}
	list, _ := node.([]any)
	for _, raw := range list {
		param, _ := raw.(map[string]any)
		in, _ := param["in"].(string)
		name, _ := param["name"].(string)
		if in == "" || name == "" {
			continue
		}
		required, _ := param["required"].(bool)
		p := contractParam{in: in, name: name, field: name, required: required, sig: schemaSignature(param["schema"], legacy, entities)}
		if field, ok := param["x-ang-field"].(string); ok && field != "" {
			p.field = field
		}
		out[parameterKey(in, name, legacy)] = p
	}
	return out
}

// rebuildFormat1Inputs makes a format-2 operation read like format 1 wrote
// it: <Op>Request held every input (path, query, header, injected and body
// fields), a GET listed its path and injected inputs as query parameters,
// and no other method listed path parameters.
func rebuildFormat1Inputs(contract *openAPIContract, op *contractOperation, fields map[string]any) {
	var inject []string
	if list, ok := fields["x-ang-inject"].([]any); ok {
		for _, item := range list {
			if name, ok := item.(string); ok {
				inject = append(inject, name)
			}
		}
	}
	if op.id != "" && !op.websocket {
		name := op.id + "Request"
		schema, exists := contract.schemas[name]
		if !exists {
			schema = contractSchema{properties: map[string]contractProperty{}, synthetic: true}
		}
		add := func(field, sig string) {
			key := contractKey(field, true)
			if _, present := schema.properties[key]; !present {
				schema.properties[key] = contractProperty{name: field, sig: sig, rebuilt: true}
			}
		}
		for _, param := range op.params {
			add(param.field, param.sig)
		}
		for _, field := range inject {
			add(field, "")
		}
		// A raw body fills one input field (x-ang-field) with the whole body.
		if body, ok := fields["requestBody"].(map[string]any); ok {
			if field, ok := body["x-ang-field"].(string); ok && field != "" {
				content, _ := body["content"].(map[string]any)
				media, _ := content["application/json"].(map[string]any)
				add(field, schemaSignature(media["schema"], true, nil))
			}
		}
		contract.schemas[name] = schema
	}
	for key, param := range op.params {
		if param.in != "path" {
			continue
		}
		if op.method != "get" {
			delete(op.params, key)
			continue
		}
		param.requiredUnknown = true
		op.params[key] = param
	}
	if op.method == "get" {
		for _, field := range inject {
			key := parameterKey("query", field, true)
			if _, present := op.params[key]; !present {
				op.params[key] = contractParam{in: "query", name: field, field: field, requiredUnknown: true}
			}
		}
	}
}

// schemaSignature is what a client relies on of a schema: its type, an
// array's items, a map's values, a $ref. For a format-1 comparison (legacy)
// it is what format 1 wrote: a string for an entity, any value or untyped
// object.
func schemaSignature(node any, legacy bool, entities map[string]bool) string {
	schema, ok := node.(map[string]any)
	if !ok {
		if legacy {
			return "string"
		}
		return "any"
	}
	if ref, ok := schema["$ref"].(string); ok {
		if legacy && entities[strings.TrimPrefix(ref, "#/components/schemas/")] {
			return "string"
		}
		return ref
	}
	if all, ok := schema["allOf"].([]any); ok && len(all) == 1 {
		return schemaSignature(all[0], legacy, entities)
	}
	typeName, _ := schema["type"].(string)
	switch typeName {
	case "":
		if legacy {
			return "string"
		}
		return "any"
	case "array":
		return "array" + schemaSignature(schema["items"], legacy, entities)
	case "object":
		if values, ok := schema["additionalProperties"].(map[string]any); ok && len(values) > 0 {
			return "map[" + schemaSignature(values, legacy, entities) + "]"
		}
		if legacy {
			return "string"
		}
	case "string":
		if format, _ := schema["format"].(string); format == "byte" && legacy {
			return "arraystring" // format 1 wrote []byte as an array of strings
		}
	}
	return typeName
}

// schemaUse says where a schema travels: in requests (body, parameters), in
// responses, or both.
type schemaUse uint8

const (
	useRequest schemaUse = 1 << iota
	useResponse
)

// openAPISchemaUses finds, for every component schema an operation reaches
// (through $ref, at any depth), whether it is read from a request or written
// in a response.
func openAPISchemaUses(doc map[string]any) map[string]schemaUse {
	uses := map[string]schemaUse{}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	var queue []string
	mark := func(name string, use schemaUse) {
		if uses[name]&use != use {
			uses[name] |= use
			queue = append(queue, name)
		}
	}
	paths, _ := doc["paths"].(map[string]any)
	for _, rawItem := range paths {
		item, _ := rawItem.(map[string]any)
		for key, operation := range item {
			if key == "parameters" {
				for _, ref := range openAPIRefs(operation) {
					mark(ref, useRequest)
				}
				continue
			}
			fields, ok := operation.(map[string]any)
			if !ok {
				continue
			}
			for _, ref := range openAPIRefs(fields["requestBody"]) {
				mark(ref, useRequest)
			}
			for _, ref := range openAPIRefs(fields["parameters"]) {
				mark(ref, useRequest)
			}
			for _, ref := range openAPIRefs(fields["responses"]) {
				mark(ref, useResponse)
			}
		}
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		for _, ref := range openAPIRefs(schemas[name]) {
			mark(ref, uses[name])
		}
	}
	return uses
}

// openAPIRefs lists the component schemas `$ref`erenced anywhere under node.
func openAPIRefs(node any) []string {
	var refs []string
	var walk func(any)
	walk = func(n any) {
		switch v := n.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				if name, found := strings.CutPrefix(ref, "#/components/schemas/"); found {
					refs = append(refs, name)
				}
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(node)
	return refs
}

type changeFunc func(at, format string, args ...any)

// diffOpenAPIParameters judges an operation's parameters: a client of the
// previous contract sends what it listed, so a parameter that goes, or one
// that becomes required or new and required, or that changes type, breaks it.
func diffOpenAPIParameters(operation string, before, after contractOperation, breaking changeFunc, addition func(string, ...any)) {
	for key, old := range before.params {
		at := operation + " " + key
		now, exists := after.params[key]
		if !exists {
			breaking(at, "removed parameter %s %s %s", operation, old.in, old.name)
			continue
		}
		if old.sig != "" && now.sig != "" && old.sig != now.sig {
			breaking(at, "changed parameter type %s %s %s (%s -> %s)", operation, now.in, now.name, old.sig, now.sig)
		}
		if !old.required && now.required && !old.requiredUnknown && !now.requiredUnknown {
			breaking(at, "parameter became required %s %s %s", operation, now.in, now.name)
		}
	}
	for key, now := range after.params {
		if _, existed := before.params[key]; existed {
			continue
		}
		if now.required && !now.requiredUnknown {
			breaking(operation+" "+key, "added required parameter %s %s %s", operation, now.in, now.name)
		} else {
			addition("added parameter %s %s %s", operation, now.in, now.name)
		}
	}
}

// diffOpenAPISchemas lists the changes that break a client built against the
// previous contract. A field a response gains (required or not) breaks no
// client; one a request must now carry does. A schema no operation reaches
// is judged by its name (<Op>Request, <Op>Response), else both ways.
func diffOpenAPISchemas(before, after map[string]contractSchema, uses map[string]schemaUse, breaking changeFunc, addition func(string, ...any)) {
	for name, newSchema := range after {
		if _, existed := before[name]; !existed && !newSchema.synthetic {
			addition("added schema %s", name)
		}
	}
	for name, oldSchema := range before {
		newSchema, exists := after[name]
		if !exists {
			breaking(name, "removed schema %s", name)
			continue
		}
		use := uses[name]
		if use == 0 {
			// A GET's inputs are parameters, so no operation references a
			// <Op>Request a format-1 document wrote for it; ANG names both ends.
			switch {
			case strings.HasSuffix(name, "Request"):
				use = useRequest
			case strings.HasSuffix(name, "Response"):
				use = useResponse
			default:
				use = useRequest | useResponse
			}
		}
		for key, old := range oldSchema.properties {
			at := name + "." + key
			now, exists := newSchema.properties[key]
			if !exists {
				breaking(at, "removed field %s.%s", name, old.name)
				continue
			}
			if old.sig != "" && now.sig != "" && old.sig != now.sig {
				breaking(at, "changed field type %s.%s (%s -> %s)", name, now.name, old.sig, now.sig)
			}
			if old.rebuilt || now.rebuilt {
				continue
			}
			if !old.required && now.required && use&useRequest != 0 {
				breaking(at, "field became required %s.%s", name, now.name)
			}
			if old.required && !now.required && use&useResponse != 0 {
				breaking(at, "response field no longer required %s.%s", name, now.name)
			}
		}
		for key, now := range newSchema.properties {
			if _, existed := oldSchema.properties[key]; existed || now.rebuilt {
				continue
			}
			if now.required && use&useRequest != 0 {
				breaking(name+"."+key, "added required field %s.%s", name, now.name)
			} else {
				addition("added field %s.%s", name, now.name)
			}
		}
	}
}
