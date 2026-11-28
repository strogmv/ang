package gamepoc

import (
	"encoding/binary"
	"encoding/json"
	"github.com/strogmv/ang/compiler/pieces"
	"os"
	"path/filepath"
	"testing"
)

func TestPieceModelBudgetCountsEveryInstance(t *testing.T) {
	document := map[string]any{"accessors": []any{map[string]any{"count": 9}}, "meshes": []any{map[string]any{"primitives": []any{map[string]any{"indices": 0}}}}, "nodes": []any{map[string]any{"mesh": 0}, map[string]any{"mesh": 0}}}
	j, _ := json.Marshal(document)
	for len(j)%4 != 0 {
		j = append(j, ' ')
	}
	raw := make([]byte, 20+len(j))
	copy(raw, "glTF")
	binary.LittleEndian.PutUint32(raw[4:], 2)
	binary.LittleEndian.PutUint32(raw[8:], uint32(len(raw)))
	binary.LittleEndian.PutUint32(raw[12:], uint32(len(j)))
	copy(raw[16:], "JSON")
	copy(raw[20:], j)
	if got, err := pieceGLBTriangles(raw); err != nil || got != 6 {
		t.Fatal(got, err)
	}
	if _, err := pieceGLBTriangles(raw[:15]); err == nil {
		t.Fatal("invalid model accepted")
	}
	root := t.TempDir()
	client := filepath.Join(root, "client-godot")
	if err := os.Mkdir(client, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(client, "piece.glb"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	c := &pieces.PieceCatalog{Kinds: []pieces.PieceKind{{ID: "fixture", Model: "res://piece.glb", Budget: pieces.PieceBudget{Triangles: 5, Disk: 10000}}}}
	if err := validatePieceModels(filepath.Join(root, "server"), c); err == nil {
		t.Fatal("over-budget instances accepted")
	}
	c.Kinds[0].Budget.Triangles = 6
	if err := validatePieceModels(filepath.Join(root, "server"), c); err != nil {
		t.Fatal(err)
	}
}
