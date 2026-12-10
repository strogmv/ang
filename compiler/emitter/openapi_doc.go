package emitter

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/rawbody"
)

// OpenAPIFormat is the version of what api/openapi.yaml describes, written as
// info.x-ang-openapi-format. A document without it is format 1: property and
// GET query names lower-cased (companyid), fields of entity, any or map type
// written as strings, no path parameters, auth-injected inputs listed as
// query parameters and required body fields. Format 2 describes the wire: the
// JSON names, $refs to the entity schemas (x-ang-entity), path parameters,
// a request body that holds only what the handler reads from the body, and
// x-ang-inject for the inputs the server takes from the session. The contract
// gate compares a format-1 document with a format-2 one as format 1 described
// the API (cmd/ang/contract_diff.go), so the change of format is no change.
const OpenAPIFormat = 2

// openAPIDoc builds the parts of the OpenAPI document that depend on the
// model: operations' parameters and bodies, and every component schema, as
// YAML lines the template places.
type openAPIDoc struct {
	entities map[string]normalizer.Entity
	// schemas are the component schemas by name; order is the output order.
	schemas map[string]OpenAPISchema
	order   []string
	// entityQueue holds entities referenced but not yet written.
	entityQueue []string
	err         error
}

// OpenAPISchema is one component schema: Lines go under its name.
type OpenAPISchema struct {
	Name  string
	Lines []string
}

// OpenAPIBody is an operation's request body: the content types it may come
// in. Field is the raw-body input field the whole body fills (x-ang-field),
// "" for an object of the body fields.
type OpenAPIBody struct {
	Required bool
	Media    []OpenAPIMedia
	Field    string
}

// OpenAPIMedia is one content type of a body: Lines are its media type
// object (schema: …).
type OpenAPIMedia struct {
	Type  string
	Lines []string
}

func newOpenAPIDoc(entities []normalizer.Entity) *openAPIDoc {
	doc := &openAPIDoc{entities: map[string]normalizer.Entity{}, schemas: map[string]OpenAPISchema{}}
	for _, ent := range entities {
		doc.entities[ent.Name] = ent
	}
	return doc
}

// add records a component schema. A name written twice with different
// content is an error: a $ref could only point at one of them.
func (d *openAPIDoc) add(name string, lines []string) {
	if existing, ok := d.schemas[name]; ok {
		if d.err == nil && strings.Join(existing.Lines, "\n") != strings.Join(lines, "\n") {
			d.err = fmt.Errorf("openapi: two different schemas are named %s (an entity and an operation type, or two operations' types)", name)
		}
		return
	}
	d.schemas[name] = OpenAPISchema{Name: name, Lines: lines}
	d.order = append(d.order, name)
}

// addObject writes an operation type (input, output or a nested type of
// theirs) and the nested types of its fields.
func (d *openAPIDoc) addObject(ent normalizer.Entity) {
	d.add(ent.Name, d.objectLines(ent.Fields, false))
	for _, nested := range normalizer.CollectNestedTypes(ent.Fields) {
		d.add(nested.Name, d.objectLines(nested.Fields, false))
	}
}

// flushEntities writes every entity a written schema references, and the
// entities those reference.
func (d *openAPIDoc) flushEntities() {
	for len(d.entityQueue) > 0 {
		name := d.entityQueue[0]
		d.entityQueue = d.entityQueue[1:]
		if _, done := d.schemas[name]; done {
			continue
		}
		ent := d.entities[name]
		var fields []normalizer.Field
		for _, f := range ent.Fields {
			// The domain struct writes neither: a secret is json:"-", a
			// DTO-only field is not in the struct at all.
			if f.IsSecret || f.SkipDomain {
				continue
			}
			fields = append(fields, f)
		}
		d.add(name, d.objectLines(fields, true))
		for _, nested := range normalizer.CollectNestedTypes(fields) {
			d.add(nested.Name, d.objectLines(nested.Fields, false))
		}
	}
}

// sorted returns the component schemas: operation types by name, then their
// nested types, then entities, each group sorted, as before entities existed.
func (d *openAPIDoc) sorted(groups ...[]string) []OpenAPISchema {
	var out []OpenAPISchema
	seen := map[string]bool{}
	for _, group := range groups {
		names := append([]string(nil), group...)
		sort.Strings(names)
		for _, name := range names {
			if schema, ok := d.schemas[name]; ok && !seen[name] {
				seen[name] = true
				out = append(out, schema)
			}
		}
	}
	return out
}

// objectLines is an object schema: its JSON properties and the required ones.
func (d *openAPIDoc) objectLines(fields []normalizer.Field, entity bool) []string {
	lines := []string{"type: object"}
	if entity {
		lines = append(lines, "x-ang-entity: true")
	}
	if len(fields) == 0 {
		return append(lines, "properties: {}")
	}
	lines = append(lines, "properties:")
	var required []string
	for _, f := range fields {
		name := yamlName(JSONName(f.Name))
		lines = append(lines, indentLines(keyed(name, d.fieldSchema(f)), "  ")...)
		if openAPIRequired(f) {
			required = append(required, name)
		}
	}
	if len(required) > 0 {
		lines = append(lines, "required:")
		for _, name := range required {
			lines = append(lines, "  - "+name)
		}
	}
	return lines
}

// fieldSchema is a field's schema: its type, nullability, enum and bounds.
func (d *openAPIDoc) fieldSchema(f normalizer.Field) []string {
	named := ""
	if len(f.ItemFields) > 0 {
		named = f.ItemTypeName
	}
	lines := d.typeLines(normalizer.FieldShape(f), named)
	if normalizer.IsNullable(f) {
		lines = nullableLines(lines)
	}
	if f.Constraints != nil && len(f.Constraints.Enum) > 0 && !isAnySchema(lines) {
		lines = append(lines, "enum:")
		for _, v := range f.Constraints.Enum {
			lines = append(lines, "  - "+strconv.Quote(v))
		}
	}
	if !isAnySchema(lines) {
		lines = append(lines, openAPIRuleLines(f)...)
	}
	return lines
}

// typeLines is the schema of a Go type: named is the nested type an inline
// object or list item of this field has.
func (d *openAPIDoc) typeLines(goType, named string) []string {
	goType = strings.TrimPrefix(strings.TrimSpace(goType), "*")
	if elem, ok := strings.CutPrefix(goType, "map[string]"); ok {
		if elem == "any" || elem == "interface{}" {
			return []string{"type: object"}
		}
		return append([]string{"type: object"}, keyed("additionalProperties", d.typeLines(elem, named))...)
	}
	if elem, ok := strings.CutPrefix(goType, "[]"); ok {
		if elem == "byte" {
			return []string{"type: string", "format: byte"}
		}
		return append([]string{"type: array"}, keyed("items", d.typeLines(elem, named))...)
	}
	if named != "" && goType == named {
		return []string{"$ref: '#/components/schemas/" + named + "'"}
	}
	if entity, ok := strings.CutPrefix(goType, "domain."); ok {
		if _, known := d.entities[entity]; known {
			if _, queued := d.schemas[entity]; !queued {
				d.entityQueue = append(d.entityQueue, entity)
			}
			return []string{"$ref: '#/components/schemas/" + entity + "'"}
		}
		// A domain type the model does not declare as an entity.
		return []string{"type: object"}
	}
	switch goType {
	case "string":
		return []string{"type: string"}
	case "int", "int64":
		return []string{"type: integer", "format: int64"}
	case "int32":
		return []string{"type: integer", "format: int32"}
	case "float64":
		return []string{"type: number", "format: double"}
	case "float32", "float":
		return []string{"type: number", "format: float"}
	case "bool":
		return []string{"type: boolean"}
	case "time.Time":
		return []string{"type: string", "format: date-time"}
	case "", "any", "interface{}", "json.RawMessage":
		return []string{"{}"}
	}
	if _, known := d.entities[goType]; known {
		// A bare entity name (inside an entity's own fields).
		return d.typeLines("domain."+goType, named)
	}
	// A type the model does not describe: any JSON value.
	return []string{"{}"}
}

func isAnySchema(lines []string) bool {
	return len(lines) == 1 && lines[0] == "{}"
}

// nullableLines lets a schema also be null. A $ref takes no siblings in
// OpenAPI 3.0, so it is wrapped in allOf; any value already allows null.
func nullableLines(lines []string) []string {
	if isAnySchema(lines) {
		return lines
	}
	if len(lines) == 1 && strings.HasPrefix(lines[0], "$ref:") {
		return []string{"nullable: true", "allOf:", "  - " + lines[0]}
	}
	return append(lines, "nullable: true")
}

// keyed writes a schema under key: on the key's line when it is {} (any).
// yamlName writes a name as a YAML string every parser reads as that string:
// plain when it is an identifier, quoted when YAML 1.1 (PyYAML, SnakeYAML 1)
// would read it as a boolean or null (on, off, yes, no, y, n, …) or when it
// has other characters.
func yamlName(name string) string {
	switch strings.ToLower(name) {
	case "y", "n", "yes", "no", "on", "off", "true", "false", "null":
		return strconv.Quote(name)
	}
	for i, r := range name {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || !(r == '-' || r == '.' || (r >= '0' && r <= '9'))) {
			return strconv.Quote(name)
		}
	}
	if name == "" {
		return `""`
	}
	return name
}

func keyed(key string, schema []string) []string {
	if isAnySchema(schema) {
		return []string{key + ": {}"}
	}
	return append([]string{key + ":"}, indentLines(schema, "  ")...)
}

func indentLines(lines []string, indent string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = indent + line
	}
	return out
}

// openAPIOperation is the wire of one endpoint: its parameters (path, query,
// header), its request body and the inputs the server injects.
type openAPIOperation struct {
	Parameters [][]string
	Inject     []string
	Body       *OpenAPIBody
	// BodySchema is the component the body references ("" = none or inline).
	BodySchema string
	BodyFields []normalizer.Field
}

// operation describes ep's inputs as they travel. method is the endpoint's
// service method (zero when the endpoint has none); wire is what its
// generated handler reads besides the inputs (handlerWires).
func (d *openAPIDoc) operation(ep normalizer.Endpoint, method normalizer.Method, websocket bool, wire handlerWire) openAPIOperation {
	var op openAPIOperation
	input := method.Input
	isGet := strings.EqualFold(ep.Method, "GET")
	pathBound := map[string]bool{}
	for _, param := range pathParams(ep.Path) {
		schema := []string{"type: string"}
		for _, f := range input.Fields {
			// An injected field ignores the path: the handler sets it from
			// the session (the segment still has to be there to match).
			if pathParamMatches(param, f.Name) && !injectedField(ep, f.Name) {
				pathBound[f.Name] = true
				schema = d.paramSchema(f)
				break
			}
		}
		op.Parameters = append(op.Parameters, append([]string{"- in: path", "  name: " + yamlName(param), "  required: true"}, indentLines(keyed("schema", schema), "  ")...))
	}
	if websocket {
		// What the handshake reads from the query (a token, a live room's
		// ?live=1&since=…): optional strings, read from the generated code.
		for _, name := range wire.Query {
			if !pathParamNamed(ep.Path, name) {
				op.Parameters = append(op.Parameters, []string{"- in: query", "  name: " + yamlName(name), "  schema:", "    type: string"})
			}
		}
	}
	paginated := isGet && ep.Pagination != nil && (ep.Pagination.Type == "offset" || ep.Pagination.Type == "cursor")
	for _, f := range input.Fields {
		switch {
		case injectedField(ep, f.Name):
			op.Inject = append(op.Inject, yamlName(JSONName(f.Name)))
		case pathBound[f.Name]:
		case websocket:
			// A socket's handshake reads only the path.
		case normalizer.FieldHeaderName(f.Metadata) != "" || normalizer.FieldQueryParam(f.Metadata) != nil:
			op.Parameters = append(op.Parameters, openAPIQueryParamLines(f))
		case !isGet:
			op.BodyFields = append(op.BodyFields, f)
		case paginated && (f.Name == "limit" || f.Name == "offset" || f.Name == "cursor"):
		default:
			op.Parameters = append(op.Parameters, d.queryParam(f))
		}
	}
	if paginated {
		op.Parameters = append(op.Parameters, paginationParams(ep.Pagination)...)
	}
	if isGet || websocket {
		return op
	}
	if rawbody.Passthrough(method, ep.Path) {
		// The handler decodes the body into the raw-body field itself, or
		// leaves a form-encoded one to the operation (payment webhooks).
		for _, f := range op.BodyFields {
			if strings.EqualFold(f.Name, rawbody.FieldName) {
				op.Body = &OpenAPIBody{Required: true, Field: yamlName(JSONName(f.Name)),
					Media: []OpenAPIMedia{{Type: "application/json", Lines: keyed("schema", d.fieldSchema(f))}}}
				if wire.FormURLEncoded {
					op.Body.Media = append(op.Body.Media, OpenAPIMedia{Type: formURLEncoded,
						Lines: []string{"schema:", "  type: object", "  additionalProperties:", "    type: string"}})
				}
			}
		}
		op.BodyFields = nil
		return op
	}
	if len(op.BodyFields) > 0 && input.Name != "" {
		op.BodySchema = input.Name
		op.Body = &OpenAPIBody{Media: []OpenAPIMedia{{Type: "application/json", Lines: []string{"schema:", "  $ref: '#/components/schemas/" + input.Name + "'"}}}}
		for _, f := range op.BodyFields {
			if openAPIRequired(f) {
				op.Body.Required = true
			}
		}
	}
	if len(wire.FormFiles) > 0 {
		// An upload (request_body: multipart_form) also takes a form: its
		// file parts and the text fields the handler reads into the request.
		if op.Body == nil {
			op.Body = &OpenAPIBody{}
		}
		op.Body.Required = true
		op.Body.Media = append(op.Body.Media, OpenAPIMedia{Type: "multipart/form-data", Lines: multipartLines(wire, op.BodyFields)})
	}
	return op
}

// multipartLines is the schema of a multipart form: the file parts (binary,
// required) and the text fields the handler reads that the request has.
func multipartLines(wire handlerWire, bodyFields []normalizer.Field) []string {
	lines := []string{"schema:", "  type: object", "  properties:"}
	for _, part := range wire.FormFiles {
		lines = append(lines, "    "+yamlName(part)+":", "      type: string", "      format: binary")
	}
	for _, f := range bodyFields {
		name := JSONName(f.Name)
		for _, key := range wire.FormFields {
			if strings.EqualFold(key, name) {
				lines = append(lines, "    "+yamlName(name)+":", "      type: string")
				break
			}
		}
	}
	lines = append(lines, "  required:")
	for _, part := range wire.FormFiles {
		lines = append(lines, "    - "+yamlName(part))
	}
	return lines
}

// pathParamNamed: the path has a {name} parameter (case aside).
func pathParamNamed(path, name string) bool {
	for _, param := range pathParams(path) {
		if strings.EqualFold(param, name) {
			return true
		}
	}
	return false
}

// pathParamMatches is the handler's rule (ParamForField): a path parameter
// fills the input field of the same name, case and underscores aside.
func pathParamMatches(param, field string) bool {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "_", "")) }
	return norm(param) == norm(field)
}

func injectedField(ep normalizer.Endpoint, field string) bool {
	for _, injected := range ep.AuthInject {
		if strings.EqualFold(injected, field) {
			return true
		}
	}
	return false
}

// paramSchema is the schema of a scalar parameter: type, format, bounds.
func (d *openAPIDoc) paramSchema(f normalizer.Field) []string {
	lines := d.typeLines(f.Type, "")
	if format := openAPIFieldFormat(f); format != "" {
		lines = []string{"type: string", "format: " + format}
	}
	if normalizer.IsNullable(f) {
		lines = nullableLines(lines)
	}
	if !isAnySchema(lines) {
		lines = append(lines, openAPIRuleLines(f)...)
	}
	return lines
}

// queryParam is a GET input the handler reads from the query by its JSON name.
func (d *openAPIDoc) queryParam(f normalizer.Field) []string {
	lines := []string{"- in: query", "  name: " + yamlName(JSONName(f.Name))}
	if openAPIRequired(f) {
		lines = append(lines, "  required: true")
	}
	return append(lines, indentLines(keyed("schema", d.paramSchema(f)), "  ")...)
}

func paginationParams(p *normalizer.PaginationDef) [][]string {
	limit := []string{"- in: query", "  name: limit", "  schema:", "    type: integer"}
	if p.MaxLimit > 0 {
		limit = append(limit, fmt.Sprintf("    maximum: %d", p.MaxLimit))
	}
	if p.DefaultLimit > 0 {
		limit = append(limit, fmt.Sprintf("    default: %d", p.DefaultLimit))
	}
	if p.Type == "cursor" {
		return [][]string{{"- in: query", "  name: cursor", "  schema:", "    type: string"}, limit}
	}
	return [][]string{limit, {"- in: query", "  name: offset", "  schema:", "    type: integer"}}
}

type openAPIValidation struct {
	Required, Email, URL    bool
	Min, Max, Len, Gte, Lte *float64
}

func parseOpenAPIValidateTag(tag string) openAPIValidation {
	var rules openAPIValidation
	for _, raw := range strings.Split(tag, ",") {
		part := strings.TrimSpace(raw)
		switch part {
		case "":
			continue
		case "required":
			rules.Required = true
			continue
		case "email":
			rules.Email = true
			continue
		case "url":
			rules.URL = true
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		num, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(key) {
		case "min":
			rules.Min = &num
		case "max":
			rules.Max = &num
		case "len":
			rules.Len = &num
		case "gte":
			rules.Gte = &num
		case "lte":
			rules.Lte = &num
		}
	}
	return rules
}

// openAPIRequired: a field a request must carry and a response always has.
func openAPIRequired(f normalizer.Field) bool {
	return !f.IsOptional || parseOpenAPIValidateTag(f.ValidateTag).Required
}

func openAPIFieldFormat(f normalizer.Field) string {
	rules := parseOpenAPIValidateTag(f.ValidateTag)
	if f.Type == "string" {
		if rules.Email {
			return "email"
		}
		if rules.URL {
			return "uri"
		}
	}
	return ""
}

// openAPIRuleLines are the bounds of a validate tag: lengths of a string,
// minimum and maximum of a number.
func openAPIRuleLines(f normalizer.Field) []string {
	rules := parseOpenAPIValidateTag(f.ValidateTag)
	minVal, maxVal := rules.Min, rules.Max
	if rules.Gte != nil && (minVal == nil || *rules.Gte > *minVal) {
		minVal = rules.Gte
	}
	if rules.Lte != nil && (maxVal == nil || *rules.Lte < *maxVal) {
		maxVal = rules.Lte
	}
	number := func(v float64) string {
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%f", v), "0"), ".")
	}
	var out []string
	switch f.Type {
	case "string":
		if rules.Len != nil {
			return []string{fmt.Sprintf("minLength: %d", int(*rules.Len)), fmt.Sprintf("maxLength: %d", int(*rules.Len))}
		}
		if minVal != nil {
			out = append(out, fmt.Sprintf("minLength: %d", int(*minVal)))
		}
		if maxVal != nil {
			out = append(out, fmt.Sprintf("maxLength: %d", int(*maxVal)))
		}
	case "int", "int64", "float64", "float32", "float":
		if minVal != nil {
			out = append(out, "minimum: "+number(*minVal))
		}
		if maxVal != nil {
			out = append(out, "maximum: "+number(*maxVal))
		}
	}
	return out
}
