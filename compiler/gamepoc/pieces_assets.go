package gamepoc

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"github.com/strogmv/ang/compiler/pieces"
	"os"
	"path/filepath"
	"strings"
)

// validatePieceModels measures the shipped 3D input. Empty paint slots consume no runtime texture memory in phase 1.
// Planned colour/depth/normal/mask allocations are independently bounded by PieceCatalog.Validate.
func validatePieceModels(project string, c *pieces.PieceCatalog) error {
	if c == nil {
		return nil
	}
	root := filepath.Clean(filepath.Join(project, "../client-godot"))
	for _, k := range c.Kinds {
		if !strings.HasPrefix(k.Model, "res://") || !strings.HasSuffix(k.Model, ".glb") {
			return fmt.Errorf("piece %s: expected a local GLB model", k.ID)
		}
		rel := strings.TrimPrefix(k.Model, "res://")
		clean := filepath.Clean(rel)
		if clean == ".." || strings.HasPrefix(clean, "../") || filepath.IsAbs(clean) {
			return fmt.Errorf("piece %s: model escapes client", k.ID)
		}
		raw, err := os.ReadFile(filepath.Join(root, clean))
		if err != nil {
			return err
		}
		triangles, err := pieceGLBTriangles(raw)
		if err != nil {
			return fmt.Errorf("piece %s: %w", k.ID, err)
		}
		if triangles > k.Budget.Triangles || len(raw) > k.Budget.Disk {
			return fmt.Errorf("piece %s: measured model triangles=%d bytes=%d exceed declared budgets %d/%d", k.ID, triangles, len(raw), k.Budget.Triangles, k.Budget.Disk)
		}
	}
	return nil
}
func pieceGLBTriangles(raw []byte) (int, error) {
	if len(raw) < 20 || string(raw[:4]) != "glTF" || binary.LittleEndian.Uint32(raw[4:8]) != 2 || int(binary.LittleEndian.Uint32(raw[8:12])) != len(raw) || string(raw[16:20]) != "JSON" {
		return 0, fmt.Errorf("invalid GLB header")
	}
	size := int(binary.LittleEndian.Uint32(raw[12:16]))
	if size < 2 || size > len(raw)-20 {
		return 0, fmt.Errorf("invalid GLB JSON size")
	}
	var d struct {
		Accessors []struct {
			Count int `json:"count"`
		} `json:"accessors"`
		Meshes []struct {
			Primitives []struct {
				Indices    *int           `json:"indices"`
				Attributes map[string]int `json:"attributes"`
				Mode       *int           `json:"mode"`
			} `json:"primitives"`
		} `json:"meshes"`
		Nodes []struct {
			Mesh *int `json:"mesh"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw[20:20+size], &d); err != nil {
		return 0, err
	}
	total := 0
	for _, n := range d.Nodes {
		if n.Mesh == nil {
			continue
		}
		if *n.Mesh < 0 || *n.Mesh >= len(d.Meshes) {
			return 0, fmt.Errorf("invalid mesh reference")
		}
		for _, p := range d.Meshes[*n.Mesh].Primitives {
			if p.Mode != nil && *p.Mode != 4 {
				return 0, fmt.Errorf("non-triangle primitive")
			}
			index, ok := p.Attributes["POSITION"]
			if p.Indices != nil {
				index, ok = *p.Indices, true
			}
			if !ok || index < 0 || index >= len(d.Accessors) || d.Accessors[index].Count%3 != 0 {
				return 0, fmt.Errorf("invalid triangle accessor")
			}
			total += d.Accessors[index].Count / 3
		}
	}
	if total < 1 {
		return 0, fmt.Errorf("empty piece model")
	}
	return total, nil
}
