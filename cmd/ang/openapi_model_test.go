package main

import (
	"testing"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/emitter"
)

// shopAPIModel is a small API with every input source and every field shape
// the OpenAPI document describes: path, query (plain, typed @query,
// pagination), header, auth-injected, raw-body and multipart inputs; entity, list of entities,
// any, map, inline object and list of inline objects outputs; snake_case
// and ...ID field names; a secret and a DTO-only entity field; a WebSocket
// room and a DELETE whose only input is its path.
//
// testdata/openapi_format1.yaml is what the generator wrote for it before
// item 54 (format 1: lower-cased names, entities as strings, no path
// parameters); the transition tests compare it with what it writes now.
func shopAPIModel() ([]normalizer.Endpoint, []normalizer.Service, []normalizer.Entity) {
	str := func(name string) normalizer.Field { return normalizer.Field{Name: name, Type: "string"} }
	optional := func(f normalizer.Field) normalizer.Field { f.IsOptional = true; return f }
	query := func(f normalizer.Field, typ string, required bool) normalizer.Field {
		f.Metadata = map[string]any{normalizer.FieldMetaQuery: map[string]any{"type": typ, "format": "", "required": required}}
		return f
	}
	header := func(f normalizer.Field, name string) normalizer.Field {
		f.Metadata = map[string]any{normalizer.FieldMetaHeader: name}
		return f
	}
	entities := []normalizer.Entity{
		{Name: "Company", Fields: []normalizer.Field{
			str("id"),
			str("name"),
			optional(str("legal_name")),
			{Name: "apiSecret", Type: "string", IsSecret: true},
			{Name: "formHint", Type: "string", SkipDomain: true},
			{Name: "owner", Type: "domain.User"},
			{Name: "tags", Type: "[]string", IsList: true},
			{Name: "createdAt", Type: "time.Time"},
		}},
		{Name: "User", Fields: []normalizer.Field{str("id"), str("email"), optional(str("displayName"))}},
		{Name: "Unused", Fields: []normalizer.Field{str("id")}},
	}
	settings := normalizer.Field{Name: "settings", Type: "map[string]any", Metadata: map[string]any{"shape": "GetCompanyResponseSettings"},
		ItemTypeName: "GetCompanyResponseSettings", ItemFields: []normalizer.Field{{Name: "remind", Type: "bool"}}}
	lines := normalizer.Field{Name: "lines", Type: "[]GetCompanyResponseLinesItem", IsList: true,
		ItemTypeName: "GetCompanyResponseLinesItem", ItemFields: []normalizer.Field{str("sku"), {Name: "qty", Type: "int"}}}
	status := optional(str("statusCode"))
	status.Constraints = &normalizer.Constraints{Enum: []string{"active", "yes", "no"}}
	services := []normalizer.Service{{
		Name: "Shop",
		Methods: []normalizer.Method{
			{
				Name: "GetCompany",
				Input: normalizer.Entity{Name: "GetCompanyRequest", Fields: []normalizer.Field{
					str("companyID"),
					optional(normalizer.Field{Name: "includeUsers", Type: "bool"}),
					str("userID"),
				}},
				Output: normalizer.Entity{Name: "GetCompanyResponse", Fields: []normalizer.Field{
					{Name: "company", Type: "domain.Company"},
					{Name: "users", Type: "[]domain.User", IsList: true, ItemTypeName: "User"},
					optional(normalizer.Field{Name: "meta", Type: "any"}),
					optional(normalizer.Field{Name: "extra", Type: "map[string]any"}),
					settings,
					lines,
					status,
				}},
			},
			{
				Name: "ListCompanies",
				Input: normalizer.Entity{Name: "ListCompaniesRequest", Fields: []normalizer.Field{
					optional(str("status")),
					query(str("since"), "string", false),
					{Name: "limit", Type: "int"},
					{Name: "offset", Type: "int"},
					str("companyID"),
					optional(header(str("tenant"), "X-Tenant")),
				}},
				Output: normalizer.Entity{Name: "ListCompaniesResponse", Fields: []normalizer.Field{
					{Name: "data", Type: "[]domain.Company", IsList: true, ItemTypeName: "Company"},
					{Name: "total", Type: "int"},
				}},
				Pagination: &normalizer.PaginationDef{Type: "offset", DefaultLimit: 20, MaxLimit: 100},
			},
			{
				Name: "UpdateCompany",
				Input: normalizer.Entity{Name: "UpdateCompanyRequest", Fields: []normalizer.Field{
					str("companyID"),
					str("name"),
					optional(str("legal_name")),
					optional(normalizer.Field{Name: "owner", Type: "domain.User"}),
					str("userID"),
					query(normalizer.Field{Name: "dryRun", Type: "bool"}, "bool", false),
					header(str("idempotencyKey"), "Idempotency-Key"),
				}},
				Output: normalizer.Entity{Name: "UpdateCompanyResponse", Fields: []normalizer.Field{
					{Name: "ok", Type: "bool"},
					{Name: "company", Type: "domain.Company"},
				}},
			},
			{
				Name:   "DeleteCompany",
				Input:  normalizer.Entity{Name: "DeleteCompanyRequest", Fields: []normalizer.Field{str("companyID")}},
				Output: normalizer.Entity{Name: "DeleteCompanyResponse", Fields: []normalizer.Field{{Name: "ok", Type: "bool"}}},
			},
			{
				Name:   "ReceiveWebhook",
				Input:  normalizer.Entity{Name: "ReceiveWebhookRequest", Fields: []normalizer.Field{str("provider"), {Name: "body", Type: "any"}}},
				Output: normalizer.Entity{Name: "ReceiveWebhookResponse", Fields: []normalizer.Field{{Name: "ok", Type: "bool"}}},
			},
			{
				Name:   "UploadDocument",
				Input:  normalizer.Entity{Name: "UploadDocumentRequest", Fields: []normalizer.Field{str("companyID"), optional(str("name")), optional(str("fileBase64")), str("ownerId")}},
				Output: normalizer.Entity{Name: "UploadDocumentResponse", Fields: []normalizer.Field{{Name: "ok", Type: "bool"}}},
			},
			{
				Name:   "StreamCompany",
				Input:  normalizer.Entity{Name: "StreamCompanyRequest", Fields: []normalizer.Field{str("companyID"), str("userID")}},
				Output: normalizer.Entity{Name: "StreamCompanyResponse"},
			},
		},
	}}
	jwt := func(ep normalizer.Endpoint, inject ...string) normalizer.Endpoint {
		ep.AuthType = "jwt"
		ep.AuthInject = inject
		return ep
	}
	endpoints := []normalizer.Endpoint{
		jwt(normalizer.Endpoint{Method: "GET", Path: "/companies/{companyId}", ServiceName: "Shop", RPC: "GetCompany"}, "userId"),
		jwt(normalizer.Endpoint{Method: "GET", Path: "/companies", ServiceName: "Shop", RPC: "ListCompanies"}, "companyId"),
		jwt(normalizer.Endpoint{Method: "PUT", Path: "/companies/{companyId}", ServiceName: "Shop", RPC: "UpdateCompany"}, "userId"),
		jwt(normalizer.Endpoint{Method: "DELETE", Path: "/companies/{companyId}", ServiceName: "Shop", RPC: "DeleteCompany"}),
		jwt(normalizer.Endpoint{Method: "WS", Path: "/ws/companies/{companyId}", ServiceName: "Shop", RPC: "StreamCompany"}),
		{Method: "POST", Path: "/webhooks/{provider}", ServiceName: "Shop", RPC: "ReceiveWebhook"},
		jwt(normalizer.Endpoint{Method: "POST", Path: "/companies/{companyId}/documents", ServiceName: "Shop", RPC: "UploadDocument",
			Metadata: map[string]any{"request_body": "multipart_form"}}),
	}
	return endpoints, services, entities
}

// emitShopOpenAPI writes the current generator's document for shopAPIModel.
func emitShopOpenAPI(t *testing.T) []byte {
	t.Helper()
	endpoints, services, entities := shopAPIModel()
	return emitOpenAPIFor(t, endpoints, services, entities)
}

func emitOpenAPIFor(t *testing.T, endpoints []normalizer.Endpoint, services []normalizer.Service, entities []normalizer.Entity) []byte {
	t.Helper()
	// The build's path: the model as IR, the IR rendered.
	schema := &ir.Schema{}
	for _, ep := range endpoints {
		schema.Endpoints = append(schema.Endpoints, ir.ConvertEndpoint(ep))
	}
	for _, svc := range services {
		schema.Services = append(schema.Services, ir.ConvertService(svc))
	}
	for _, ent := range entities {
		schema.Entities = append(schema.Entities, ir.ConvertEntity(ent))
	}
	data, err := emitter.New(t.TempDir(), "", "templates").RenderOpenAPI(schema, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
