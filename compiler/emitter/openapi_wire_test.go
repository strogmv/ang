package emitter

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
	"gopkg.in/yaml.v3"
)

// openAPIWireSchema has an input from every source (path, query, @query,
// @header, auth.inject, body, raw body, multipart form), entity and any
// fields, snake_case and …ID names, a DELETE whose only input is its path, an
// injected field that is also in the path, and WebSocket rooms (signed-in,
// live with an auth check, public).
func openAPIWireSchema() *ir.Schema {
	str := ir.TypeRef{Kind: ir.KindString}
	boolean := ir.TypeRef{Kind: ir.KindBool}
	user := ir.TypeRef{Kind: ir.KindEntity, Name: "User"}
	company := ir.TypeRef{Kind: ir.KindEntity, Name: "Company"}
	return &ir.Schema{
		Entities: []ir.Entity{
			{Name: "Company", Fields: []ir.Field{
				{Name: "id", Type: str},
				{Name: "legal_name", Type: str, Optional: true},
				{Name: "apiSecret", Type: str, IsSecret: true},
				{Name: "formHint", Type: str, SkipDomain: true},
				{Name: "owner", Type: user},
				{Name: "createdAt", Type: ir.TypeRef{Kind: ir.KindTime}},
			}},
			{Name: "User", Fields: []ir.Field{{Name: "id", Type: str}, {Name: "email", Type: str}}},
			{Name: "Unused", Fields: []ir.Field{{Name: "id", Type: str}}},
		},
		Services: []ir.Service{{
			Name: "Shop",
			Methods: []ir.Method{
				{
					Name: "GetCompany",
					Input: &ir.Entity{Name: "GetCompanyRequest", Fields: []ir.Field{
						{Name: "companyID", Type: str},
						{Name: "includeUsers", Type: boolean, Optional: true},
						{Name: "userID", Type: str},
					}},
					Output: &ir.Entity{Name: "GetCompanyResponse", Fields: []ir.Field{
						{Name: "company", Type: company},
						{Name: "members", Type: ir.TypeRef{Kind: ir.KindList, ItemType: &user}},
						{Name: "meta", Type: ir.TypeRef{Kind: ir.KindAny}, Optional: true},
						{Name: "extra", Type: ir.TypeRef{Kind: ir.KindMap}, Optional: true},
						{Name: "legal_name", Type: str},
						{Name: "on", Type: boolean},
					}},
				},
				{
					Name: "UpdateCompany",
					Input: &ir.Entity{Name: "UpdateCompanyRequest", Fields: []ir.Field{
						{Name: "companyID", Type: str},
						{Name: "legal_name", Type: str},
						{Name: "owner", Type: user, Optional: true},
						{Name: "userID", Type: str},
						{Name: "dryRun", Type: boolean, Optional: true, Metadata: queryMeta("bool", "", false)},
						{Name: "idempotencyKey", Type: str, Metadata: map[string]any{normalizer.FieldMetaHeader: "Idempotency-Key"}},
					}},
					Output: &ir.Entity{Name: "UpdateCompanyResponse", Fields: []ir.Field{{Name: "ok", Type: boolean}}},
				},
				{
					Name:   "DeleteCompany",
					Input:  &ir.Entity{Name: "DeleteCompanyRequest", Fields: []ir.Field{{Name: "companyID", Type: str}}},
					Output: &ir.Entity{Name: "DeleteCompanyResponse", Fields: []ir.Field{{Name: "ok", Type: boolean}}},
				},
				{
					Name:   "ReceiveWebhook",
					Input:  &ir.Entity{Name: "ReceiveWebhookRequest", Fields: []ir.Field{{Name: "provider", Type: str}, {Name: "body", Type: ir.TypeRef{Kind: ir.KindAny}}}},
					Output: &ir.Entity{Name: "ReceiveWebhookResponse", Fields: []ir.Field{{Name: "ok", Type: boolean}}},
				},
				{
					Name:   "GetMyStats",
					Input:  &ir.Entity{Name: "GetMyStatsRequest", Fields: []ir.Field{{Name: "companyID", Type: str}}},
					Output: &ir.Entity{Name: "GetMyStatsResponse", Fields: []ir.Field{{Name: "total", Type: ir.TypeRef{Kind: ir.KindInt}}}},
				},
				{
					Name: "UploadFile",
					Input: &ir.Entity{Name: "UploadFileRequest", Fields: []ir.Field{
						{Name: "name", Type: str, Optional: true},
						{Name: "ownerId", Type: str},
						{Name: "fileBase64", Type: str, Optional: true},
						{Name: "size", Type: ir.TypeRef{Kind: ir.KindInt}, Optional: true},
						{Name: "note", Type: str, Optional: true},
						{Name: "userID", Type: str},
					}},
					Output: &ir.Entity{Name: "UploadFileResponse", Fields: []ir.Field{{Name: "ok", Type: boolean}}},
				},
				{
					Name:   "CheckRoom",
					Input:  &ir.Entity{Name: "CheckRoomRequest", Fields: []ir.Field{{Name: "roomID", Type: str}, {Name: "companyID", Type: str}}},
					Output: &ir.Entity{Name: "CheckRoomResponse", Fields: []ir.Field{{Name: "allowed", Type: boolean}}},
				},
				{
					Name:   "BuildRoomState",
					Input:  &ir.Entity{Name: "BuildRoomStateRequest", Fields: []ir.Field{{Name: "roomID", Type: str}}},
					Output: &ir.Entity{Name: "BuildRoomStateResponse", Fields: []ir.Field{{Name: "state", Type: str}}},
				},
				{
					Name:   "ViewRoom",
					Input:  &ir.Entity{Name: "ViewRoomRequest", Fields: []ir.Field{{Name: "state", Type: str}, {Name: "companyIds", Type: str}, {Name: "now", Type: str}}},
					Output: &ir.Entity{Name: "ViewRoomResponse", Fields: []ir.Field{{Name: "snapshots", Type: str}, {Name: "denied", Type: str}, {Name: "refreshAt", Type: str}}},
				},
				{
					Name:   "StreamRoom",
					Input:  &ir.Entity{Name: "StreamRoomRequest", Fields: []ir.Field{{Name: "roomID", Type: str}}},
					Output: &ir.Entity{Name: "StreamRoomResponse"},
				},
				{
					Name:   "StreamNews",
					Input:  &ir.Entity{Name: "StreamNewsRequest"},
					Output: &ir.Entity{Name: "StreamNewsResponse"},
				},
				{
					Name:   "StreamCompany",
					Input:  &ir.Entity{Name: "StreamCompanyRequest", Fields: []ir.Field{{Name: "companyID", Type: str}, {Name: "userID", Type: str}}},
					Output: &ir.Entity{Name: "StreamCompanyResponse"},
				},
			},
		}},
		Endpoints: []ir.Endpoint{
			{Method: "GET", Path: "/companies/{companyId}", Service: "Shop", RPC: "GetCompany", Auth: &ir.EndpointAuth{Type: "jwt", Inject: []string{"userId"}}},
			{Method: "PUT", Path: "/companies/{companyId}", Service: "Shop", RPC: "UpdateCompany", Auth: &ir.EndpointAuth{Type: "jwt", Inject: []string{"userId"}}},
			{Method: "DELETE", Path: "/companies/{companyId}", Service: "Shop", RPC: "DeleteCompany", Auth: &ir.EndpointAuth{Type: "jwt"}},
			{Method: "WS", Path: "/ws/companies/{companyId}", Service: "Shop", RPC: "StreamCompany", Auth: &ir.EndpointAuth{Type: "jwt"}},
			{Method: "POST", Path: "/webhooks/{provider}", Service: "Shop", RPC: "ReceiveWebhook"},
			{Method: "GET", Path: "/companies/{companyId}/stats", Service: "Shop", RPC: "GetMyStats", Auth: &ir.EndpointAuth{Type: "jwt", Inject: []string{"companyId"}}},
			{Method: "POST", Path: "/files", Service: "Shop", RPC: "UploadFile", Auth: &ir.EndpointAuth{Type: "jwt", Inject: []string{"userId"}}, Metadata: map[string]any{"request_body": "multipart_form"}},
			{Method: "POST", Path: "/rooms/{roomId}/check", Service: "Shop", RPC: "CheckRoom", Auth: &ir.EndpointAuth{Type: "jwt"}},
			{Method: "POST", Path: "/rooms/{roomId}/state", Service: "Shop", RPC: "BuildRoomState", Auth: &ir.EndpointAuth{Type: "jwt"}},
			{Method: "POST", Path: "/rooms/view", Service: "Shop", RPC: "ViewRoom", Auth: &ir.EndpointAuth{Type: "jwt"}},
			{Method: "WS", Path: "/ws/rooms/{roomId}", Service: "Shop", RPC: "StreamRoom", RoomParam: "roomId", Auth: &ir.EndpointAuth{Type: "jwt", Check: "CheckRoom"},
				Live: &ir.LiveRoom{State: "BuildRoomState", View: "ViewRoom", Triggers: []string{"RoomChanged"}}},
			{Method: "WS", Path: "/ws/news", Service: "Shop", RPC: "StreamNews"},
		},
		Events: []ir.Event{{Name: "RoomChanged", Fields: []ir.Field{{Name: "roomId", Type: str}, {Name: "at", Type: str}}}},
	}
}

type wireDoc struct {
	Paths map[string]map[string]struct {
		Parameters []struct {
			In       string `yaml:"in"`
			Name     string `yaml:"name"`
			Required bool   `yaml:"required"`
			Field    string `yaml:"x-ang-field"`
		} `yaml:"parameters"`
		RequestBody struct {
			Required bool                      `yaml:"required"`
			Field    string                    `yaml:"x-ang-field"`
			Content  map[string]map[string]any `yaml:"content"`
		} `yaml:"requestBody"`
		Inject    []string       `yaml:"x-ang-inject"`
		WebSocket bool           `yaml:"x-ang-websocket"`
		Responses map[string]any `yaml:"responses"`
	} `yaml:"paths"`
	Components struct {
		Schemas map[string]struct {
			Entity     bool                      `yaml:"x-ang-entity"`
			Properties map[string]map[string]any `yaml:"properties"`
			Required   []string                  `yaml:"required"`
		} `yaml:"schemas"`
	} `yaml:"components"`
}

func emitWireOpenAPI(t *testing.T) (string, []byte, wireDoc) {
	t.Helper()
	root := t.TempDir()
	em := New(root, filepath.Join(root, "sdk"), "templates")
	em.GoModule = "example.com/shop"
	schema := openAPIWireSchema()
	if err := em.EmitServiceFromIR(schema); err != nil {
		t.Fatal(err)
	}
	if err := em.EmitOpenAPIFromIR(schema, nil, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc wireDoc
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	return root, data, doc
}

// jsonTags reads the JSON names of every struct of the generated port.
func jsonTags(t *testing.T, root string) map[string][]string {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(root, "internal", "port", "*.go"))
	out := map[string][]string{}
	for _, path := range files {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return true
			}
			names := []string{}
			for _, field := range st.Fields.List {
				if field.Tag == nil {
					continue
				}
				tag := reflect.StructTag(strings.Trim(field.Tag.Value, "`")).Get("json")
				if name := strings.Split(tag, ",")[0]; name != "" && name != "-" {
					names = append(names, name)
				}
			}
			sort.Strings(names)
			out[spec.Name.Name] = names
			return true
		})
	}
	return out
}

func keys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Item 54 of docs/tech-debt-backlog.md: schema properties and GET query
// parameters were lower-cased (companyid, legal_name) while the port struct
// and the handler use the JSON names (companyId, legalName).
func TestOpenAPIPropertiesAreTheJSONNames(t *testing.T) {
	t.Parallel()
	root, data, doc := emitWireOpenAPI(t)
	tags := jsonTags(t, root)
	for _, name := range []string{"GetCompanyResponse", "UpdateCompanyResponse"} {
		if got, want := keys(doc.Components.Schemas[name].Properties), tags[name]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s properties %v, the Go JSON is %v", name, got, want)
		}
	}
	if got := doc.Components.Schemas["GetCompanyResponse"].Required; !reflect.DeepEqual(got, []string{"company", "members", "legalName", "on"}) {
		t.Errorf("required by JSON name, got %v", got)
	}
	// The body holds the JSON fields the handler reads from the body.
	if got := keys(doc.Components.Schemas["UpdateCompanyRequest"].Properties); !reflect.DeepEqual(got, []string{"legalName", "owner"}) {
		t.Errorf("UpdateCompanyRequest body is %v", got)
	}
	get := doc.Paths["/companies/{companyId}"]["get"]
	var query []string
	for _, p := range get.Parameters {
		if p.In == "query" {
			query = append(query, p.Name)
		}
	}
	if !reflect.DeepEqual(query, []string{"includeUsers"}) {
		t.Errorf("GET query parameters %v, want [includeUsers]", query)
	}
	if strings.Contains(string(data), "companyid") || strings.Contains(string(data), "legal_name") {
		t.Errorf("a lower-cased name is left:\n%s", data)
	}
}

// Item 54: a field of entity type was `type: string`, a list of them an
// array of strings, an any field a string.
func TestOpenAPIRefersToEntities(t *testing.T) {
	t.Parallel()
	_, data, doc := emitWireOpenAPI(t)
	requireValidOpenAPI(t, data)
	props := doc.Components.Schemas["GetCompanyResponse"].Properties
	if ref := props["company"]["$ref"]; ref != "#/components/schemas/Company" {
		t.Errorf("company is %v", props["company"])
	}
	if items, _ := props["members"]["items"].(map[string]any); props["members"]["type"] != "array" || items["$ref"] != "#/components/schemas/User" {
		t.Errorf("members is %v", props["members"])
	}
	if len(props["meta"]) != 0 {
		t.Errorf("an any field is any value ({}), got %v", props["meta"])
	}
	if props["extra"]["type"] != "object" {
		t.Errorf("a map is an object, got %v", props["extra"])
	}
	company := doc.Components.Schemas["Company"]
	if !company.Entity || !reflect.DeepEqual(keys(company.Properties), []string{"createdAt", "id", "legalName", "owner"}) {
		t.Errorf("Company is the domain struct's JSON (no secret, no DTO-only field): %v entity=%v", keys(company.Properties), company.Entity)
	}
	if company.Properties["owner"]["$ref"] != "#/components/schemas/User" || !doc.Components.Schemas["User"].Entity {
		t.Errorf("an entity an entity refers to is written too: %v", company.Properties["owner"])
	}
	if _, written := doc.Components.Schemas["Unused"]; written {
		t.Error("an entity no operation reaches is not written")
	}
	if owner := doc.Components.Schemas["UpdateCompanyRequest"].Properties["owner"]; owner["$ref"] != "#/components/schemas/User" {
		t.Errorf("a request field of entity type is a $ref too: %v", owner)
	}
}

// Item 73: a path parameter was listed nowhere (a GET listed it as a query
// parameter, any other method in the body); header parameters were.
func TestOpenAPIListsPathParameters(t *testing.T) {
	t.Parallel()
	_, data, doc := emitWireOpenAPI(t)
	requireValidOpenAPI(t, data)
	item := doc.Paths["/companies/{companyId}"]
	for _, method := range []string{"get", "put", "delete"} {
		params := item[method].Parameters
		if len(params) == 0 || params[0].In != "path" || params[0].Name != "companyId" || !params[0].Required {
			t.Errorf("%s: the first parameter is the required path parameter companyId: %+v", method, params)
		}
		for _, p := range params[1:] {
			if strings.EqualFold(p.Name, "companyId") {
				t.Errorf("%s: companyId is listed again (%s)", method, p.In)
			}
		}
	}
	put := item["put"]
	var others []string
	for _, p := range put.Parameters[1:] {
		others = append(others, p.In+" "+p.Name+" "+p.Field)
	}
	if !reflect.DeepEqual(others, []string{"query dryRun ", "header Idempotency-Key idempotencyKey"}) {
		t.Errorf("PUT parameters %v", others)
	}
	if !reflect.DeepEqual(item["get"].Inject, []string{"userId"}) || !reflect.DeepEqual(put.Inject, []string{"userId"}) {
		t.Errorf("auth-injected inputs are x-ang-inject, not parameters: get %v put %v", item["get"].Inject, put.Inject)
	}
	if item["delete"].RequestBody.Content != nil {
		t.Errorf("a DELETE whose only input is its path has no body: %v", item["delete"].RequestBody)
	}
	if _, written := doc.Components.Schemas["DeleteCompanyRequest"]; written {
		t.Error("no body, no body schema")
	}
	if _, written := doc.Components.Schemas["GetCompanyRequest"]; written {
		t.Error("a GET has no body schema: its inputs are parameters")
	}
	ws := doc.Paths["/ws/companies/{companyId}"]["get"]
	if !ws.WebSocket || ws.Responses["101"] == nil || len(ws.Parameters) == 0 || ws.Parameters[0].In != "path" || ws.Parameters[0].Name != "companyId" {
		t.Errorf("a WebSocket is the GET that upgrades, with its path parameter: %+v", ws)
	}
	if strings.Contains(string(data), "\n    ws:\n") {
		t.Error(`"ws" is not an OpenAPI method`)
	}
	// A raw body is the body field itself, named by x-ang-field.
	webhook := doc.Paths["/webhooks/{provider}"]["post"]
	if schema, _ := webhook.RequestBody.Content["application/json"]["schema"].(map[string]any); webhook.RequestBody.Field != "body" || schema == nil || len(schema) != 0 {
		t.Errorf("raw body: %+v", webhook.RequestBody)
	}
	if _, written := doc.Components.Schemas["ReceiveWebhookRequest"]; written {
		t.Error("a raw body has no request schema")
	}
	// An injected field ignores its path segment (the handler sets it from
	// the session): the parameter is declared, the field is x-ang-inject.
	stats := doc.Paths["/companies/{companyId}/stats"]["get"]
	if len(stats.Parameters) != 1 || stats.Parameters[0].In != "path" || !reflect.DeepEqual(stats.Inject, []string{"companyId"}) {
		t.Errorf("stats: %+v", stats)
	}
}

func mediaTypes(content map[string]map[string]any) []string {
	out := make([]string, 0, len(content))
	for media := range content {
		out = append(out, media)
	}
	sort.Strings(out)
	return out
}

// Item 81 of docs/tech-debt-backlog.md: every body was application/json. An
// upload (request_body: multipart_form) also takes multipart/form-data with
// a "file" part and the form fields the handler reads; a raw body also takes
// application/x-www-form-urlencoded (payment webhooks).
func TestOpenAPIDescribesUploadAndRawBodyContentTypes(t *testing.T) {
	t.Parallel()
	_, data, doc := emitWireOpenAPI(t)
	requireValidOpenAPI(t, data)
	upload := doc.Paths["/files"]["post"].RequestBody
	if got := mediaTypes(upload.Content); !reflect.DeepEqual(got, []string{"application/json", "multipart/form-data"}) {
		t.Fatalf("upload content types %v", got)
	}
	if !upload.Required {
		t.Error("an upload needs its file part: the body is required")
	}
	form, _ := upload.Content["multipart/form-data"]["schema"].(map[string]any)
	props, _ := form["properties"].(map[string]any)
	var names []string
	for name := range props {
		names = append(names, name)
	}
	sort.Strings(names)
	// The handler reads the "file" part and the text fields url, name, mime,
	// ownerType, ownerId, folderId, companyId, userId; only those the
	// request has are kept, and userId is injected from the session.
	if !reflect.DeepEqual(names, []string{"file", "name", "ownerId"}) {
		t.Errorf("multipart fields %v", names)
	}
	if file, _ := props["file"].(map[string]any); file["type"] != "string" || file["format"] != "binary" {
		t.Errorf("the file part is binary: %v", props["file"])
	}
	if !reflect.DeepEqual(form["required"], []any{"file"}) {
		t.Errorf("the file part is required: %v", form["required"])
	}
	if ref, _ := upload.Content["application/json"]["schema"].(map[string]any); ref["$ref"] != "#/components/schemas/UploadFileRequest" {
		t.Errorf("the JSON upload is the request schema: %v", ref)
	}
	webhook := doc.Paths["/webhooks/{provider}"]["post"].RequestBody
	if got := mediaTypes(webhook.Content); !reflect.DeepEqual(got, []string{"application/json", "application/x-www-form-urlencoded"}) {
		t.Errorf("raw body content types %v", got)
	}
	if update := doc.Paths["/companies/{companyId}"]["put"].RequestBody; !reflect.DeepEqual(mediaTypes(update.Content), []string{"application/json"}) {
		t.Errorf("a JSON body stays JSON only: %v", mediaTypes(update.Content))
	}
}

// Item 84: a socket's handshake reads query parameters the document did not
// list: ?token= (a JWT), ?live=1&since=<seq> of a live room. They are read
// from the generated handshake code, so the list follows the templates.
func TestOpenAPIDescribesWebSocketHandshakeQuery(t *testing.T) {
	t.Parallel()
	_, data, doc := emitWireOpenAPI(t)
	requireValidOpenAPI(t, data)
	query := func(path string) []string {
		var names []string
		for _, p := range doc.Paths[path]["get"].Parameters {
			if p.In == "query" {
				if p.Required {
					t.Errorf("%s: handshake parameter %s is optional", path, p.Name)
				}
				names = append(names, p.Name)
			}
		}
		return names
	}
	has := func(names []string, name string) bool {
		for _, n := range names {
			if n == name {
				return true
			}
		}
		return false
	}
	company, room, news := query("/ws/companies/{companyId}"), query("/ws/rooms/{roomId}"), query("/ws/news")
	if !has(company, "token") || has(company, "live") {
		t.Errorf("a signed-in socket reads ?token=, not ?live=: %v", company)
	}
	if !has(room, "live") || !has(room, "since") || !has(room, "token") {
		t.Errorf("a live room reads ?live= and ?since= too: %v", room)
	}
	if has(news, "live") {
		t.Errorf("only a live room reads ?live=: %v", news)
	}
	if !sort.StringsAreSorted(room) {
		t.Errorf("handshake parameters in name order: %v", room)
	}
}
