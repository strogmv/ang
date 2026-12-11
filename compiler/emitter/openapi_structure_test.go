package emitter

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// openAPIStructureProblems lists what OpenAPI 3.0 forbids in data and a YAML
// parser lets through: no OpenAPI validator is available offline, so this is
// the structural part of one. Operations under valid methods with unique
// operationIds and described responses; parameters with a location, a name
// and a schema, unique per operation, path ones required and matching the
// path template exactly; no body on GET or HEAD; every schema a mapping
// with a known type, arrays with items, properties a mapping, required
// naming properties, enum values of the schema's type, $ref alone and
// resolving to a component; security naming a declared scheme. And names
// and values a YAML 1.1 parser (PyYAML, SnakeYAML 1) reads as booleans (on,
// yes, n, …) are quoted.
func openAPIStructureProblems(data []byte) []string {
	var problems []string
	bad := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }
	for i, line := range strings.Split(string(data), "\n") {
		if word := yaml11Boolean(line); word != "" {
			bad("line %d: %s is a boolean to a YAML 1.1 parser, quote it: %s", i+1, word, strings.TrimSpace(line))
		}
	}
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return []string{"YAML: " + err.Error()}
	}
	if v, _ := doc["openapi"].(string); !strings.HasPrefix(v, "3.0.") {
		bad("openapi is %v, want 3.0.x", doc["openapi"])
	}
	info, _ := doc["info"].(map[string]any)
	if _, ok := info["title"].(string); !ok {
		bad("info.title is not a string")
	}
	if _, ok := info["version"].(string); !ok {
		bad("info.version is not a string")
	}
	components, _ := doc["components"].(map[string]any)
	schemas, _ := components["schemas"].(map[string]any)
	schemes, _ := components["securitySchemes"].(map[string]any)

	var checkSchema func(where string, node any)
	checkSchema = func(where string, node any) {
		schema, ok := node.(map[string]any)
		if !ok {
			bad("%s: schema is %T, not a mapping", where, node)
			return
		}
		if ref, ok := schema["$ref"].(string); ok {
			if len(schema) != 1 {
				bad("%s: $ref has siblings (OpenAPI 3.0 ignores them)", where)
			}
			name, found := strings.CutPrefix(ref, "#/components/schemas/")
			if _, exists := schemas[name]; !found || !exists {
				bad("%s: $ref %s does not resolve", where, ref)
			}
			return
		}
		typeName, hasType := schema["type"].(string)
		if _, present := schema["type"]; present && !hasType {
			bad("%s: type is not a string", where)
		}
		switch typeName {
		case "", "string", "number", "integer", "boolean", "object":
		case "array":
			if _, ok := schema["items"]; !ok {
				bad("%s: array without items", where)
			} else {
				checkSchema(where+".items", schema["items"])
			}
		default:
			bad("%s: unknown type %q", where, typeName)
		}
		if raw, present := schema["properties"]; present {
			properties, ok := raw.(map[string]any)
			if !ok {
				bad("%s: properties is %T, not a mapping", where, raw)
			}
			names := make([]string, 0, len(properties))
			for name := range properties {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				checkSchema(where+"."+name, properties[name])
			}
			if raw, present := schema["required"]; present {
				list, ok := raw.([]any)
				if !ok || len(list) == 0 {
					bad("%s: required is not a non-empty list", where)
				}
				for _, item := range list {
					name, ok := item.(string)
					if _, exists := properties[name]; !ok || !exists {
						bad("%s: required %v is not a property", where, item)
					}
				}
			}
		} else if _, present := schema["required"]; present {
			bad("%s: required without properties", where)
		}
		if raw, present := schema["additionalProperties"]; present {
			if _, isBool := raw.(bool); !isBool {
				checkSchema(where+".additionalProperties", raw)
			}
		}
		if raw, present := schema["allOf"]; present {
			list, ok := raw.([]any)
			if !ok || len(list) == 0 {
				bad("%s: allOf is not a non-empty list", where)
			}
			for i, item := range list {
				checkSchema(fmt.Sprintf("%s.allOf[%d]", where, i), item)
			}
		}
		if raw, present := schema["nullable"]; present {
			if _, ok := raw.(bool); !ok {
				bad("%s: nullable is not a boolean", where)
			}
		}
		if raw, present := schema["enum"]; present {
			list, ok := raw.([]any)
			if !ok || len(list) == 0 {
				bad("%s: enum is not a non-empty list", where)
			}
			for _, value := range list {
				if _, isString := value.(string); typeName == "string" && !isString {
					bad("%s: enum value %v (%T) is not a string", where, value, value)
				}
			}
		}
	}

	names := make([]string, 0, len(schemas))
	for name := range schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		checkSchema("components.schemas."+name, schemas[name])
	}

	pathParam := regexp.MustCompile(`\{([^}]+)\}`)
	operationIDs := map[string]string{}
	paths, ok := doc["paths"].(map[string]any)
	if !ok {
		bad("paths is not a mapping")
	}
	pathNames := make([]string, 0, len(paths))
	for path := range paths {
		pathNames = append(pathNames, path)
	}
	sort.Strings(pathNames)
	for _, path := range pathNames {
		item, ok := paths[path].(map[string]any)
		if !ok {
			bad("%s: path item is not a mapping", path)
			continue
		}
		var templated []string
		for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
			templated = append(templated, m[1])
		}
		for key, rawOp := range item {
			if strings.HasPrefix(key, "x-") || key == "summary" || key == "description" || key == "parameters" {
				continue
			}
			where := path + " " + key
			if !map[string]bool{"get": true, "put": true, "post": true, "delete": true, "options": true, "head": true, "patch": true, "trace": true}[key] {
				bad("%s: %q is not an HTTP method", path, key)
				continue
			}
			op, ok := rawOp.(map[string]any)
			if !ok {
				bad("%s: operation is not a mapping", where)
				continue
			}
			if id, ok := op["operationId"].(string); ok {
				if other, dup := operationIDs[id]; dup {
					bad("%s: operationId %s also on %s", where, id, other)
				}
				operationIDs[id] = where
			}
			seen := map[string]bool{}
			pathDeclared := map[string]bool{}
			params, _ := op["parameters"].([]any)
			if shared, ok := item["parameters"].([]any); ok {
				params = append(shared, params...)
			}
			for _, raw := range params {
				param, _ := raw.(map[string]any)
				in, _ := param["in"].(string)
				name, _ := param["name"].(string)
				if name == "" || !map[string]bool{"path": true, "query": true, "header": true, "cookie": true}[in] {
					bad("%s: parameter %v has no valid in/name", where, raw)
					continue
				}
				key := in + " " + name
				if in == "header" {
					key = in + " " + strings.ToLower(name)
				}
				if seen[key] {
					bad("%s: parameter %s listed twice", where, key)
				}
				seen[key] = true
				if _, ok := param["schema"]; !ok {
					bad("%s: parameter %s has no schema", where, key)
				} else {
					checkSchema(where+" parameter "+name, param["schema"])
				}
				if in == "path" {
					pathDeclared[name] = true
					if param["required"] != true {
						bad("%s: path parameter %s is not required", where, name)
					}
				}
			}
			for _, name := range templated {
				if !pathDeclared[name] {
					bad("%s: path parameter {%s} is not declared", where, name)
				}
				delete(pathDeclared, name)
			}
			for name := range pathDeclared {
				bad("%s: path parameter %s is not in the path", where, name)
			}
			if body, present := op["requestBody"]; present {
				if key == "get" || key == "head" {
					bad("%s: a %s has no request body", where, key)
				}
				content, _ := body.(map[string]any)["content"].(map[string]any)
				if len(content) == 0 {
					bad("%s: requestBody without content", where)
				}
				for media, raw := range content {
					checkSchema(where+" requestBody "+media, raw.(map[string]any)["schema"])
				}
			}
			responses, _ := op["responses"].(map[string]any)
			if len(responses) == 0 {
				bad("%s: no responses", where)
			}
			for code, raw := range responses {
				if !regexp.MustCompile(`^([1-5][0-9][0-9]|[1-5]XX|default)$`).MatchString(code) {
					bad("%s: response code %q", where, code)
				}
				response, _ := raw.(map[string]any)
				if _, ok := response["description"].(string); !ok {
					bad("%s: response %s has no description", where, code)
				}
				if content, ok := response["content"].(map[string]any); ok {
					for media, rawMedia := range content {
						checkSchema(where+" response "+code+" "+media, rawMedia.(map[string]any)["schema"])
					}
				}
			}
			if security, ok := op["security"].([]any); ok {
				for _, raw := range security {
					for scheme := range raw.(map[string]any) {
						if _, declared := schemes[scheme]; !declared {
							bad("%s: security scheme %s is not declared", where, scheme)
						}
					}
				}
			}
		}
	}
	return problems
}

var (
	yamlKey      = regexp.MustCompile(`^\s*(?:-\s+)?([^\s:'"{}\[\]]+):(?:\s|$)`)
	yamlValue    = regexp.MustCompile(`^\s*(?:-\s+)?[^\s:'"]+:\s+([^\s'"{}\[\]]+)\s*$`)
	yamlListItem = regexp.MustCompile(`^\s*-\s+([^\s:'"{}\[\]]+)\s*$`)
)

// yaml11Boolean is the plain word of a line that YAML 1.1 reads as a
// boolean where a string is meant: a key, or a value or list item spelled
// y/n/yes/no/on/off (the document writes its booleans as true and false).
func yaml11Boolean(line string) string {
	isWord := func(w string, keys bool) bool {
		switch strings.ToLower(w) {
		case "y", "n", "yes", "no", "on", "off":
			return true
		case "true", "false", "null":
			return keys
		}
		return false
	}
	if m := yamlKey.FindStringSubmatch(line); m != nil && isWord(m[1], true) {
		return m[1]
	}
	if m := yamlValue.FindStringSubmatch(line); m != nil && isWord(m[1], false) {
		return m[1]
	}
	if m := yamlListItem.FindStringSubmatch(line); m != nil && isWord(m[1], false) {
		return m[1]
	}
	return ""
}

func requireValidOpenAPI(t *testing.T, data []byte) {
	t.Helper()
	if problems := openAPIStructureProblems(data); len(problems) > 0 {
		t.Fatalf("invalid OpenAPI document (%d problems):\n  %s\n---\n%s", len(problems), strings.Join(problems, "\n  "), data)
	}
}

// The validator itself refuses what format 1 of the document had: a "ws"
// method, an undeclared path parameter, properties: null, a property "on"
// and enum values yes/no a YAML 1.1 parser reads as booleans.
func TestOpenAPIStructureCheckRefusesWhatFormat1Wrote(t *testing.T) {
	problems := openAPIStructureProblems([]byte(`openapi: 3.0.3
info: {title: "x", version: "1"}
paths:
  /ws/rooms/{roomId}:
    ws:
      responses: {'200': {description: OK}}
  /items/{id}:
    get:
      parameters:
        - in: query
          name: id
          required: true
          schema: {type: string}
      responses: {'200': {description: OK}}
components:
  schemas:
    StreamResponse:
      type: object
      properties:
    Clause:
      type: object
      properties:
        on:
          type: boolean
        answer:
          type: string
          enum:
            - yes
            - "no"
`))
	for _, want := range []string{
		`/ws/rooms/{roomId}: "ws" is not an HTTP method`,
		"/items/{id} get: path parameter {id} is not declared",
		"components.schemas.StreamResponse: properties is <nil>, not a mapping",
		"line 23: on is a boolean to a YAML 1.1 parser, quote it: on:",
		"line 28: yes is a boolean to a YAML 1.1 parser, quote it: - yes",
	} {
		found := false
		for _, p := range problems {
			found = found || p == want
		}
		if !found {
			t.Errorf("missing problem %q in:\n%s", want, strings.Join(problems, "\n"))
		}
	}
}

// The sample project's document is valid (regenerate it with
// `go run ./cmd/ang build --project examples/blog` after a change here).
func TestExampleBlogOpenAPIIsStructurallyValid(t *testing.T) {
	data, err := os.ReadFile("../../examples/blog/api/openapi.yaml")
	if err != nil {
		t.Skip("examples/blog not present:", err)
	}
	requireValidOpenAPI(t, data)
}
