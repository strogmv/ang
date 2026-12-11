package emitter

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/rawbody"
)

// OpenAPIEndpoint is one operation of the document.
type OpenAPIEndpoint struct {
	Endpoint normalizer.Endpoint
	// Method is the OpenAPI operation key; a WebSocket is the GET that
	// upgrades (WebSocket true).
	Method    string
	WebSocket bool
	ErrorDefs []normalizer.ErrorDef
	Output    normalizer.Entity
	// File is a file output: the 200 answer is the bytes, not a schema.
	File *normalizer.FileOutputSpec
	// Parameters are YAML list items (path, query, header), one per entry.
	Parameters [][]string
	// Body is the request body; nil when the handler reads none.
	Body *OpenAPIBody
	// Inject are the JSON names of inputs the server sets from the session.
	Inject []string
}

type OpenAPIContext struct {
	Paths        []OpenAPIPath
	Schemas      []OpenAPISchema
	Title        string
	Version      string
	Format       int
	ANGVersion   string
	InputHash    string
	CompilerHash string
}

type OpenAPIPath struct {
	Path      string
	Endpoints []OpenAPIEndpoint
}

// EmitOpenAPI generates api/openapi.yaml with the default auth definition.
func (e *Emitter) EmitOpenAPI(irEndpoints []ir.Endpoint, irServices []ir.Service, irErrors []ir.Error, irEntities []ir.Entity, project *normalizer.ProjectDef) error {
	return e.EmitOpenAPIFromIR(&ir.Schema{Endpoints: irEndpoints, Services: irServices, Errors: irErrors, Entities: irEntities}, project, nil)
}

// RenderOpenAPI is api/openapi.yaml (format OpenAPIFormat) for schema, the
// one document `ang build`, `ang build --openapi` and `ang openapi` write.
// auth is the project's auth definition: the handlers whose generated code
// the document reads (WebSocket handshakes, uploads, raw bodies) are
// rendered with it.
func (e *Emitter) RenderOpenAPI(schema *ir.Schema, project *normalizer.ProjectDef, auth *normalizer.AuthDef) ([]byte, error) {
	if schema == nil {
		schema = &ir.Schema{}
	}
	endpoints := IREndpointsToNormalizer(schema.Endpoints)
	services := IRServicesToNormalizer(schema.Services)
	methods := methodsByService(services)
	wanted := map[string]bool{}
	for _, ep := range endpoints {
		method := methods[ep.ServiceName][ep.RPC]
		if strings.EqualFold(ep.Method, "WS") || requestBodyEncoding(ep) == "multipart_form" || rawbody.Passthrough(method, ep.Path) {
			wanted[ep.RPC] = true
		}
	}
	wires, err := e.handlerWires(schema, auth, wanted)
	if err != nil {
		return nil, err
	}
	return e.renderOpenAPI(endpoints, methods, IRErrorsToNormalizer(schema.Errors), IREntitiesToNormalizer(schema.Entities), project, wires)
}

func methodsByService(services []normalizer.Service) map[string]map[string]normalizer.Method {
	out := make(map[string]map[string]normalizer.Method)
	for _, svc := range services {
		methods := make(map[string]normalizer.Method)
		for _, m := range svc.Methods {
			methods[m.Name] = m
		}
		out[svc.Name] = methods
	}
	return out
}

// requestBodyEncoding is the endpoint's request_body ("multipart_form", or ""
// for JSON).
func requestBodyEncoding(ep normalizer.Endpoint) string {
	v, _ := ep.Metadata["request_body"].(string)
	return strings.TrimSpace(v)
}

// renderOpenAPI renders the document; entities are the domain entities
// fields may reference, wires what the handlers read (handlerWires).
func (e *Emitter) renderOpenAPI(endpoints []normalizer.Endpoint, methodsByService map[string]map[string]normalizer.Method, errors []normalizer.ErrorDef, entities []normalizer.Entity, project *normalizer.ProjectDef, wires map[string]handlerWire) ([]byte, error) {
	tmplContent, err := ReadTemplateByPath("templates/openapi.tmpl")
	if err != nil {
		return nil, fmt.Errorf("read template: %w", err)
	}
	funcMap := e.getSharedFuncMap()
	funcMap["YAMLQuote"] = strconv.Quote
	t, err := template.New("openapi").Funcs(funcMap).Parse(string(tmplContent))
	if err != nil {
		return nil, fmt.Errorf("parse template: %w", err)
	}

	errMap := make(map[string]normalizer.ErrorDef)
	for _, e := range errors {
		errMap[e.Name] = e
	}

	doc := newOpenAPIDoc(entities)
	var apiEndpoints []OpenAPIEndpoint
	var operationTypes, nestedTypes []string
	// bodies are the request body fields per input schema: two endpoints of
	// one operation (an old path kept for a release) may bind different
	// fields from their paths, so the schema holds the union.
	bodies := map[string][]normalizer.Field{}
	var bodyOrder []string
	for _, ep := range endpoints {
		method, ok := methodsByService[ep.ServiceName][ep.RPC]
		if ok {
			ep.Errors = method.Throws
			ep.Pagination = method.Pagination
		}
		websocket := strings.EqualFold(ep.Method, "WS")
		oe := OpenAPIEndpoint{Endpoint: ep, Method: strings.ToLower(ep.Method), WebSocket: websocket}
		if websocket {
			oe.Method = "get"
		}
		for _, name := range ep.Errors {
			status := errMap[name].HTTPStatus
			if def, found := errMap[name]; found && status != 0 && status != 400 && status != 401 && !hasErrorStatus(oe.ErrorDefs, status) {
				oe.ErrorDefs = append(oe.ErrorDefs, def)
			}
		}
		wire := doc.operation(ep, method, websocket, wires[ep.RPC])
		oe.Parameters, oe.Inject, oe.Body = wire.Parameters, wire.Inject, wire.Body
		if wire.BodySchema != "" {
			if _, seen := bodies[wire.BodySchema]; !seen {
				bodyOrder = append(bodyOrder, wire.BodySchema)
			}
			bodies[wire.BodySchema] = unionFields(bodies[wire.BodySchema], wire.BodyFields)
		}
		if ok {
			oe.Output = method.Output
			oe.File = normalizer.MethodFileOutput(method.Metadata)
			if method.Output.Name != "" && oe.File == nil && !websocket {
				doc.addObject(method.Output)
				operationTypes = append(operationTypes, method.Output.Name)
				for _, nested := range normalizer.CollectNestedTypes(method.Output.Fields) {
					nestedTypes = append(nestedTypes, nested.Name)
				}
			}
		}
		apiEndpoints = append(apiEndpoints, oe)
	}
	for _, name := range bodyOrder {
		body := normalizer.Entity{Name: name, Fields: bodies[name]}
		doc.addObject(body)
		operationTypes = append(operationTypes, name)
		for _, nested := range normalizer.CollectNestedTypes(body.Fields) {
			nestedTypes = append(nestedTypes, nested.Name)
		}
	}
	doc.flushEntities()
	if doc.err != nil {
		return nil, doc.err
	}
	var entityTypes []string
	for name := range doc.schemas {
		if _, isEntity := doc.entities[name]; isEntity {
			entityTypes = append(entityTypes, name)
		}
	}
	// Operation types, their nested types, entities, then the nested types
	// of entities (whatever is left), each group sorted.
	schemas := doc.sorted(operationTypes, nestedTypes, entityTypes, doc.order)

	pathIndex := make(map[string]int)
	apiPaths := make([]OpenAPIPath, 0, len(apiEndpoints))
	for _, endpoint := range apiEndpoints {
		path := endpoint.Endpoint.Path
		index, ok := pathIndex[path]
		if !ok {
			index = len(apiPaths)
			pathIndex[path] = index
			apiPaths = append(apiPaths, OpenAPIPath{Path: path})
		}
		apiPaths[index].Endpoints = append(apiPaths[index].Endpoints, endpoint)
	}

	var buf bytes.Buffer
	title := "ANG API"
	version := "0.1.0"
	if project != nil {
		if strings.TrimSpace(project.Name) != "" {
			title = project.Name + " API"
		}
		if strings.TrimSpace(project.Version) != "" {
			version = project.Version
		}
	}
	ctx := OpenAPIContext{
		Paths:        apiPaths,
		Schemas:      schemas,
		Title:        title,
		Version:      version,
		Format:       OpenAPIFormat,
		ANGVersion:   e.Version,
		InputHash:    e.InputHash,
		CompilerHash: e.CompilerHash,
	}
	if err := t.Execute(&buf, ctx); err != nil {
		return nil, fmt.Errorf("execute template: %w", err)
	}
	return buf.Bytes(), nil
}

func hasErrorStatus(defs []normalizer.ErrorDef, status int) bool {
	for _, def := range defs {
		if def.HTTPStatus == status {
			return true
		}
	}
	return false
}

// unionFields adds the fields of more that fields lacks; a field is required
// only where every endpoint requires it.
func unionFields(fields, more []normalizer.Field) []normalizer.Field {
	if fields == nil {
		return append([]normalizer.Field(nil), more...)
	}
	present := map[string]bool{}
	for _, f := range more {
		present[f.Name] = true
	}
	for i := range fields {
		if !present[fields[i].Name] {
			fields[i].IsOptional = true
		}
	}
	for _, f := range more {
		found := false
		for _, existing := range fields {
			if existing.Name == f.Name {
				found = true
				break
			}
		}
		if !found {
			f.IsOptional = true
			fields = append(fields, f)
		}
	}
	return fields
}

// EmitAsyncAPI generates the AsyncAPI specification for events.
func (e *Emitter) EmitAsyncAPI(irEvents []ir.Event, project *normalizer.ProjectDef) error {
	events := IREventsToNormalizer(irEvents)

	tmplPath := "templates/asyncapi.tmpl"
	tmplContent, err := ReadTemplateByPath(tmplPath)
	if err != nil {
		return fmt.Errorf("read template: %w", err)
	}

	funcMap := e.getSharedFuncMap()
	funcMap["AsyncApiType"] = func(goType string) string {
		switch goType {
		case "int", "int64":
			return "integer"
		case "float64", "float":
			return "number"
		case "bool":
			return "boolean"
		default:
			return "string"
		}
	}

	t, err := template.New("asyncapi").Funcs(funcMap).Parse(string(tmplContent))
	if err != nil {
		return fmt.Errorf("parse template: %w", err)
	}

	targetDir := e.outDir("api")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}

	var buf bytes.Buffer
	title := "ANG Events"
	version := "0.1.0"
	if project != nil {
		if strings.TrimSpace(project.Name) != "" {
			title = project.Name + " Events"
		}
		if strings.TrimSpace(project.Version) != "" {
			version = project.Version
		}
	}
	data := struct {
		Events       []normalizer.EventDef
		Title        string
		Version      string
		ANGVersion   string
		InputHash    string
		CompilerHash string
	}{
		Events:       events,
		Title:        title,
		Version:      version,
		ANGVersion:   e.Version,
		InputHash:    e.InputHash,
		CompilerHash: e.CompilerHash,
	}
	if err := t.Execute(&buf, data); err != nil {
		return fmt.Errorf("execute template: %w", err)
	}

	path := filepath.Join(targetDir, "asyncapi.yaml")
	if err := WriteFileIfChanged(path, buf.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write file: %w", err)
	}
	logGenerated("Generated AsyncAPI Spec: %s\n", path)
	return nil
}

// rateLimitWindowSeconds converts a duration string (e.g. "1h", "30m") to seconds.
// Returns 0 if the string is empty or invalid.
func rateLimitWindowSeconds(window string) int {
	if window == "" {
		return 0
	}
	d, err := time.ParseDuration(window)
	if err != nil || d <= 0 {
		return 0
	}
	return int(d.Seconds())
}

// rateLimitsFromIR turns an IR endpoint's limits back into the normalizer
// shape: the primary limit plus the full stack (primary first). Window, quota
// and key are carried; losing them here once dropped every declared hourly
// quota from the generated routes.
func rateLimitsFromIR(primary *ir.RateLimit, stack []ir.RateLimit) (*normalizer.RateLimitDef, []normalizer.RateLimitDef) {
	if primary == nil && len(stack) == 0 {
		return nil, nil
	}
	if len(stack) == 0 {
		stack = []ir.RateLimit{*primary}
	}
	out := make([]normalizer.RateLimitDef, 0, len(stack))
	for _, rl := range stack {
		out = append(out, normalizer.RateLimitDef{
			RPS:         rl.RPS,
			Burst:       rl.Burst,
			Window:      rl.Window,
			WindowLimit: rl.WindowLimit,
			Key:         rl.Key,
		})
	}
	return &out[0], out
}

// openAPIQueryParamLines describes a typed query parameter (@query) as an
// OpenAPI parameter, one YAML line each, relative to the list item.
func openAPIQueryParamLines(f normalizer.Field) []string {
	if header := normalizer.FieldHeaderName(f.Metadata); header != "" {
		lines := []string{"- in: header", "  name: " + yamlName(header)}
		if !f.IsOptional {
			lines = append(lines, "  required: true")
		}
		// x-ang-field: the input field the header fills (the contract gate
		// matches it to the body field a format-1 document listed).
		return append(lines, "  schema:", "    type: string", "  x-ang-field: "+yamlName(JSONName(f.Name)))
	}
	spec := normalizer.FieldQueryParam(f.Metadata)
	if spec == nil {
		return nil
	}
	lines := []string{"- in: query", "  name: " + yamlName(queryParamName(f, spec))}
	if spec.Required {
		lines = append(lines, "  required: true")
	}
	switch spec.Type {
	case normalizer.QueryTypeStrings:
		lines = append(lines, "  style: form", fmt.Sprintf("  explode: %v", spec.Format != "csv"),
			"  schema:", "    type: array", "    items:", "      type: string")
		return lines
	case normalizer.QueryTypeInt:
		lines = append(lines, "  schema:", "    type: integer")
	case normalizer.QueryTypeInt64:
		lines = append(lines, "  schema:", "    type: integer", "    format: int64")
	case normalizer.QueryTypeFloat:
		lines = append(lines, "  schema:", "    type: number")
	case normalizer.QueryTypeBool:
		lines = append(lines, "  schema:", "    type: boolean")
	case normalizer.QueryTypeDate:
		lines = append(lines, "  schema:", "    type: string")
		if spec.Format == "2006-01-02" {
			lines = append(lines, "    format: date")
		} else {
			lines = append(lines, "    x-go-time-layout: "+strconv.Quote(spec.Format))
		}
	case normalizer.QueryTypeTime:
		lines = append(lines, "  schema:", "    type: string")
		if spec.Format == "2006-01-02T15:04:05Z07:00" {
			lines = append(lines, "    format: date-time")
		} else {
			lines = append(lines, "    x-go-time-layout: "+strconv.Quote(spec.Format))
		}
	default:
		lines = append(lines, "  schema:", "    type: string")
	}
	return lines
}
