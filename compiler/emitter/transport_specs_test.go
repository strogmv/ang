package emitter

import (
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/ir"
	"gopkg.in/yaml.v3"
)

func TestEmitOpenAPICombinesMethodsForSamePath(t *testing.T) {
	root := t.TempDir()
	emitter := New(root, root, "templates")
	data, err := emitter.RenderOpenAPI(&ir.Schema{Endpoints: []ir.Endpoint{
		{Method: "GET", Path: "/api/items/{id}", RPC: "GetItem"},
		{Method: "DELETE", Path: "/api/items/{id}", RPC: "DeleteItem"},
	}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatalf("generated OpenAPI is invalid YAML: %v", err)
	}
	if count := strings.Count(string(data), "  /api/items/{id}:\n"); count != 1 {
		t.Fatalf("path emitted %d times, want 1:\n%s", count, data)
	}
	for _, method := range []string{"    get:", "    delete:"} {
		if !strings.Contains(string(data), method) {
			t.Fatalf("generated OpenAPI missing %q:\n%s", method, data)
		}
	}
}
