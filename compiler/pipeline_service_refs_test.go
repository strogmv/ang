package compiler_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler"
)

// serviceRefsAPI has a stock service and a tender service whose Go reaches
// s.StockService: the logic.Call lambda of ReserveLot, the impl code of
// ReleaseLot and a mapping.Assign value nested in a flow.If of PeekLot.
const serviceRefsAPI = `package api

CountStock: {
	service: "stock"
	input: {sku: string}
	output: {count: int}
	impls: go: {
		code: """
			resp.Count = 1
			return resp, nil
			"""
	}
}

ReserveLot: {
	service: "tender"
	input: {sku: string}
	output: {count: int}
	flow: [
		{
			action: "logic.Call"
			func: """
				(func(ctx context.Context, sku string) (int, error) {
					out, err := s.StockService.CountStock(ctx, port.CountStockRequest{Sku: sku})
					if err != nil {
						return 0, err
					}
					return out.Count, nil
				})
				"""
			args: ["ctx", "req.Sku"]
			output: "count"
		},
		{action: "mapping.Assign", to: "resp.Count", value: "count"},
	]
}

ReleaseLot: {
	service: "tender"
	input: {sku: string}
	output: {count: int}
	impls: go: {
		code: """
			out, err := s.StockService.CountStock(ctx, port.CountStockRequest{Sku: req.Sku})
			if err != nil {
				return resp, err
			}
			resp.Count = out.Count
			return resp, nil
			"""
	}
}

PeekLot: {
	service: "tender"
	input: {sku: string}
	output: {ok: bool}
	flow: [
		{action: "flow.If", condition: "req.Sku != \"\"", then: [
			{action: "mapping.Assign", to: "resp.Ok", value: "s.StockService != nil"},
		]},
	]
}
`

func runServiceRefsPipeline(t *testing.T, api string) []normalizer.Warning {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, "cue", "api", "lots.cue")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(api), 0o644); err != nil {
		t.Fatal(err)
	}
	var diags []normalizer.Warning
	if _, err := compiler.RunSemanticPhasesWithOptions(root, compiler.PipelineOptions{
		WarningSink: func(w normalizer.Warning) { diags = append(diags, w) },
	}); err != nil {
		t.Fatalf("RunSemanticPhases: %v", err)
	}
	var out []normalizer.Warning
	for _, d := range diags {
		if d.Code == "MISSING_SERVICE_DEP" {
			out = append(out, d)
		}
	}
	return out
}

// Go of an operation that reaches s.<Other>Service compiles only when the
// operation's service declares uses: [<Other>] — the field exists only then.
// service.Call and flow.Call were checked (MISSING_SERVICE_DEP), a logic.Call
// lambda or the impl code failed only in go build (backlog 62).
func TestPipelineReportsServiceFieldsGoReachesWithoutUses(t *testing.T) {
	got := runServiceRefsPipeline(t, serviceRefsAPI)
	byOp := map[string]normalizer.Warning{}
	for _, d := range got {
		byOp[d.Op] = d
	}
	for _, op := range []string{"ReserveLot", "ReleaseLot", "PeekLot"} {
		d, ok := byOp[op]
		if !ok {
			t.Errorf("no MISSING_SERVICE_DEP for %s; got %+v", op, got)
			continue
		}
		if d.Severity != "error" || !strings.Contains(d.Message, "s.StockService") || !strings.Contains(d.Message, `"tender"`) || !strings.Contains(d.Hint, `uses: ["stock"]`) {
			t.Errorf("%s: %+v", op, d)
		}
		if !strings.HasSuffix(d.File, "lots.cue") || d.Line == 0 {
			t.Errorf("%s: no CUE position: %+v", op, d)
		}
	}
	if len(got) != 3 {
		t.Errorf("want one diagnostic per operation, got %d: %+v", len(got), got)
	}

	// With uses: on any operation of the service the field exists for all.
	declared := strings.Replace(serviceRefsAPI, "PeekLot: {\n\tservice: \"tender\"\n", "PeekLot: {\n\tservice: \"tender\"\n\tuses: [\"stock\"]\n", 1)
	if got := runServiceRefsPipeline(t, declared); len(got) != 0 {
		t.Fatalf("uses: [\"stock\"] declared, still reported: %+v", got)
	}
}

// s.<X>Service where X is no service, or the operation's own service, names a
// field that never exists.
func TestPipelineReportsServiceFieldsOfNoService(t *testing.T) {
	api := strings.Replace(serviceRefsAPI, "s.StockService.CountStock(ctx, port.CountStockRequest{Sku: sku})", "s.StokService.CountStock(ctx, port.CountStockRequest{Sku: sku})", 1)
	api = strings.Replace(api, "s.StockService != nil", "s.TenderService != nil", 1)
	got := runServiceRefsPipeline(t, api)
	messages := map[string]string{}
	for _, d := range got {
		messages[d.Op] = d.Message + " | " + d.Hint
	}
	if m := messages["ReserveLot"]; !strings.Contains(m, "s.StokService") || !strings.Contains(m, "no service Stok") || !strings.Contains(m, "s.StockService") {
		t.Errorf("ReserveLot: %q", m)
	}
	if m := messages["PeekLot"]; !strings.Contains(m, "s.TenderService") || !strings.Contains(m, "own service") {
		t.Errorf("PeekLot: %q", m)
	}
}
