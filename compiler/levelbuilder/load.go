package levelbuilder

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// LoadCUE is the ANG authoring entry point. The server and CLI receive the
// compiled catalog and never execute CUE or read model files at runtime.
func LoadCUE(book string) (BuilderCatalog, error) {
	var c BuilderCatalog
	read := func(dir, expr string, out any) error {
		cmd := exec.Command("cue", "export", ".", "-e", expr)
		cmd.Dir = dir
		b, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("builder CUE: %w: %s", err, b)
		}
		return json.Unmarshal(b, out)
	}
	if err := read(filepath.Join(book, "content/world/level_builder"), "catalog", &c); err != nil {
		return c, err
	}
	c.Pieces = &PieceCatalog{}
	if err := read(filepath.Join(book, "content/world/painted_pieces"), "catalog", c.Pieces); err != nil {
		return c, err
	}
	cmd := exec.Command("cue", "export", filepath.Join(book, "content/world/combat_grid_cover.cue"), "-e", "world.combat_runtime.rules.cover")
	b, err := cmd.CombinedOutput()
	if err != nil {
		return c, fmt.Errorf("builder cover CUE: %w: %s", err, b)
	}
	if err = json.Unmarshal(b, &c.Cover); err != nil {
		return c, err
	}
	// the cutaway's numbers are the game's own (CUE world.camera_cutaway), never a copy typed here
	cmd = exec.Command("cue", "export", ".", "-e", "world.camera_cutaway")
	cmd.Dir = filepath.Join(book, "content/world")
	if b, err = cmd.CombinedOutput(); err != nil {
		return c, fmt.Errorf("builder cutaway CUE: %w: %s", err, b)
	}
	var cut struct {
		Stub  float64 `json:"stub_m"`
		Reach float64 `json:"reach_m"`
	}
	if err = json.Unmarshal(b, &cut); err != nil {
		return c, err
	}
	c.CutawayStub, c.CutawayReach = int(math.Round(cut.Stub*1000)), int(math.Round(cut.Reach*1000))
	return c, c.CompileAssets(filepath.Join(book, "client-godot"), c.Pieces)
}

// CompileAssets evaluates current authoring models and preserves an immutable
// resource name for every save. Updating a prototype cannot replace that file.
func (c *BuilderCatalog) CompileAssets(root string, pieces *PieceCatalog) error {
	c.Pieces = pieces
	c.Assets = nil
	resources := append([]BuilderResource{}, c.Resources...)
	if pieces != nil {
		for _, p := range pieces.Kinds {
			resources = append(resources, BuilderResource{ID: p.ID, Resource: p.Model, PlanZSign: 1})
		}
	}
	for i, r := range resources {
		a, err := ReadAssetBasis(root, r.ID, r.Resource, r.PlanZSign)
		if err != nil {
			return err
		}
		if i >= len(c.Resources) {
			// the pilot's pieces are used where they are (res://pieces/*.glb, the same files the pilot's scene draws): no second copy
			c.Assets = append(c.Assets, a)
			continue
		}
		path := filepath.Join(root, strings.TrimPrefix(r.Resource, "res://"))
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hash := sha256.Sum256(raw)
		name := "v-" + hex.EncodeToString(hash[:]) + ".glb"
		target := filepath.Join(filepath.Dir(path), name)
		if old, err := os.ReadFile(target); err == nil {
			if sha256.Sum256(old) != hash {
				return fmt.Errorf("builder immutable resource changed: %s", target)
			}
		} else if !os.IsNotExist(err) {
			return err
		} else if err = os.WriteFile(target, raw, 0644); err != nil {
			return err
		}
		a.Resource = "res://" + filepath.ToSlash(filepath.Join(filepath.Dir(strings.TrimPrefix(r.Resource, "res://")), name))
		c.Assets = append(c.Assets, a)
	}
	if err := c.resolveStairs(); err != nil {
		return err
	}
	if err := c.ValidateCatalog(); err != nil {
		return err
	}
	base := strings.Split(c.Version, "@")[0]
	c.Version = base
	// the version names what the layouts are checked against: the frozen layouts are checked against it, and the guards' posts and the level's name do not change a layout, so none of them is part of it
	plain := *c
	plain.Levels = append([]BuilderLevel(nil), c.Levels...)
	for i := range plain.Levels {
		plain.Levels[i].Frozen = nil
		plain.Levels[i].Guards = nil
		plain.Levels[i].NameKey = ""
	}
	raw, err := json.Marshal(plain)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	c.Version = base + "@" + hex.EncodeToString(sum[:8])
	return nil
}

func (c *BuilderCatalog) resolveStairs() error {
	for ki := range c.Kinds {
		for vi := range c.Kinds[ki].Variants {
			v := &c.Kinds[ki].Variants[vi]
			for li := range v.Vertical {
				link := &v.Vertical[li]
				if link.Kind != "stair" {
					continue
				}
				var model BuilderModel
				found := false
				for _, m := range v.Models {
					if m.ID == link.Model {
						model = m
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("builder stair %s: missing model", link.ID)
				}
				local := BuilderLayout{Models: []BuilderModel{model}}
				g, err := c.geometry(local)
				if err != nil {
					return err
				}
				for i := 1; i < len(link.Nodes)-1; i++ {
					p := link.Nodes[i]
					// Treads are steel grating: a foot rests on load bars, so the probe
					// looks for the nearest bar within half the engineering aperture.
					// The authored node height is only a coarse guess (a real flight has
					// a middle landing); the evaluated tread replaces it.
					top := link.Nodes[0].Z + 50
					best := -1 << 30
					for d := 0; d <= builderStairAperture/2 && best == -1<<30; d++ {
						for _, delta := range []BuilderPoint{{X: d}, {X: -d}, {Y: d}, {Y: -d}} {
							q := builderAdd(p, delta)
							for _, n := range g.Cells[[2]int{builderFloorDiv(q.X, 500), builderFloorDiv(q.Y, 500)}] {
								h, ok := builderTriangleHeight(g.Tri[n].P, q.X, q.Y)
								if ok && h <= top && h > best {
									best = h
								}
							}
						}
					}
					if best == -1<<30 {
						return fmt.Errorf("builder stair %s node %d has no actual tread", link.ID, i)
					}
					link.Nodes[i].Z = best
				}
				for i := 1; i < len(link.Nodes); i++ {
					if step := builderAbs(link.Nodes[i].Z - link.Nodes[i-1].Z); step > builderStairStep {
						return fmt.Errorf("builder stair %s: %d mm step between nodes %d and %d", link.ID, step, i-1, i)
					}
				}
			}
		}
	}
	return nil
}
