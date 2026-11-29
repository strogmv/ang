package levelbuilder

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func builderFixture() BuilderCatalog {
	w := func(id string, x0, y0, x1, y1 int) BuilderBody {
		return BuilderBody{ID: id, Kind: "wall", Box: BuilderBox{Min: BuilderPoint{x0, y0, 0}, Max: BuilderPoint{x1, y1, 3000}}, Solid: true, Material: "concrete"}
	}
	v := BuilderVariant{ID: "square", Size: BuilderPoint{4000, 4000, 3000}, Surfaces: []BuilderSurface{{ID: "floor", Rect: PieceRect{W: 8, H: 8}, Floor: "none", Walkable: true, Boundary: "wall"}}, Bodies: []BuilderBody{{ID: "slab", Kind: "floor", Box: BuilderBox{Min: BuilderPoint{Z: -250}, Max: BuilderPoint{4000, 4000, 0}}, Material: "concrete"}}}
	v.Bodies = append(v.Bodies, w("n0", 0, 0, 1000, 100), w("n1", 3000, 0, 4000, 100), w("s0", 0, 3900, 1000, 4000), w("s1", 3000, 3900, 4000, 4000), w("w0", 0, 100, 100, 1000), w("w1", 0, 3000, 100, 3900), w("e0", 3900, 100, 4000, 1000), w("e1", 3900, 3000, 4000, 3900))
	for _, p := range []struct {
		id, side string
		at       BuilderPoint
	}{{"n", "north", BuilderPoint{2000, 0, 0}}, {"e", "east", BuilderPoint{4000, 2000, 0}}, {"s", "south", BuilderPoint{2000, 4000, 0}}, {"w", "west", BuilderPoint{0, 2000, 0}}} {
		v.Ports = append(v.Ports, BuilderPort{ID: p.id, Kind: "open", Side: p.side, At: p.at, Width: 2000, Height: 2400, Direction: "both"})
	}
	c := BuilderCatalog{CutawayStub: 1200, CutawayReach: 10000, Cover: PieceCoverRule{Probe: 1, Rays: []int{450, 1100, 1650}, Half: 1, Full: 3}, Version: "test.v1", Grid: 500, BodyRadius: 220, BodyHeight: 1850, CartWidth: 1000, WallHeight: 3000, Kinds: []BuilderKind{{ID: "room", Roles: []string{"entry", "link", "exit"}, Purpose: "Test circulation", Owner: "test maintenance", State: "working", Frequency: 1, Min: 4, Max: 4, Rotations: []int{0}, PaintVariants: []string{"a", "b"}, Closure: "copper_concrete", Variants: []BuilderVariant{v}}}}
	d := BuilderLevel{ID: "test.loop", Width: 24, Depth: 24, Fog: 2, Attempts: 100, Anchor: BuilderPoint{2000, 2000, 0}, Nodes: []BuilderNode{{ID: "a", Kind: "room", Role: "entry"}, {ID: "b", Kind: "room", Role: "link"}, {ID: "c", Kind: "room", Role: "link"}, {ID: "d", Kind: "room", Role: "exit"}}, Links: []BuilderLink{{A: "a", PortA: "e", B: "b", PortB: "w", Route: "loud"}, {A: "a", PortA: "s", B: "c", PortB: "n", Route: "quiet"}, {A: "b", PortA: "s", B: "d", PortB: "n", Route: "loud"}, {A: "c", PortA: "e", B: "d", PortB: "w", Route: "quiet"}}, Limits: BuilderLimits{MaxRoute: 50000, MinLoops: 1, MaxDeadEnds: 4, MaxOpenRun: 20000, MaxCoverPermille: 1000, MaxSightline: 20000, MaxChokes: 1000, Triangles: 100000, Disk: 50000000, VRAM: 128000000, KitDisk: 128000000, KitVRAM: 128000000}}
	// Uses are authored in the variants; make entry/exit kinds to keep the graph
	// independent of the geometric expansion and test actual port constraints.
	a := c.Kinds[0]
	a.ID = "entry"
	a.Min = 1
	a.Max = 1
	a.Variants = append([]BuilderVariant{}, a.Variants...)
	a.Variants[0].Uses = []BuilderUse{{ID: "entry", Role: "entry", At: BuilderPoint{1250, 1250, 0}, Approach: BuilderPoint{1250, 1250, 0}}}
	z := c.Kinds[0]
	z.ID = "exit"
	z.Min = 1
	z.Max = 1
	z.Variants = append([]BuilderVariant{}, z.Variants...)
	z.Variants[0].Uses = []BuilderUse{{ID: "exit", Role: "exit", At: BuilderPoint{2750, 2750, 1400}, Approach: BuilderPoint{2750, 2750, 0}}}
	c.Kinds[0].Min = 2
	c.Kinds[0].Max = 2
	c.Kinds = append(c.Kinds, a, z)
	d.Nodes[0].Kind = "entry"
	d.Nodes[3].Kind = "exit"
	c.Levels = []BuilderLevel{d}
	return c
}
func TestBuilderCycleSearchDeterminismAndPins(t *testing.T) {
	c := builderFixture()
	var first BuilderLayout
	for seed := uint64(0); seed < 16; seed++ {
		a, err := c.Assemble("test.loop", seed, nil)
		if err != nil {
			t.Fatal(seed, err)
		}
		b, err := c.Assemble("test.loop", seed, nil)
		if err != nil {
			t.Fatal(err)
		}
		aa, _ := BuilderBytes(a)
		bb, _ := BuilderBytes(b)
		if !bytes.Equal(aa, bb) {
			t.Fatal("not byte identical", seed)
		}
		if a.Metrics.Loops != 1 {
			t.Fatal(a.Metrics)
		}
		if seed == 0 {
			first = a
		}
	}
	pin := first.Blocks[1]
	a, err := c.Assemble("test.loop", 91, []BuilderPlacement{pin})
	if err != nil {
		t.Fatal(err)
	}
	if a.Blocks[1].At != pin.At || a.Blocks[1].Variant != pin.Variant || !a.Blocks[1].Pinned {
		t.Fatal("pin moved")
	}
}
func TestBuilderRejectsRealFloorAndWallDefects(t *testing.T) {
	c := builderFixture()
	base, err := c.Assemble("test.loop", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*BuilderLayout)
	}{
		{"floor-hole", func(l *BuilderLayout) {
			for i, b := range l.Bodies {
				if b.ID == "a.slab" {
					l.Bodies = append(l.Bodies[:i], l.Bodies[i+1:]...)
					break
				}
			}
		}},
		{"wall-gap", func(l *BuilderLayout) {
			for i := range l.Bodies {
				if l.Bodies[i].ID == "a.n0" {
					l.Bodies[i].Box.Max.X -= 3
				}
			}
		}},
		{"sealed-seam", func(l *BuilderLayout) {
			l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.panel", Kind: "wall", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{5900, 3500, 0}, Max: BuilderPoint{6100, 4500, 3000}}})
		}},
		{"floor-overlap", func(l *BuilderLayout) { l.Surfaces = append(l.Surfaces, l.Surfaces[0]) }},
		{"reserve", func(l *BuilderLayout) {
			l.Reserves = append(l.Reserves, BuilderBody{ID: "story", Box: l.Bodies[1].Box})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, _ := json.Marshal(base)
			var l BuilderLayout
			_ = json.Unmarshal(raw, &l)
			test.mutate(&l)
			err := c.Check(l)
			if err == nil || !strings.Contains(err.Error(), test.name) {
				t.Fatalf("expected %s, got %v", test.name, err)
			}
		})
	}
}
func TestBuilderBoundedFailure(t *testing.T) {
	c := builderFixture()
	c.Levels[0].Links[3].PortB = "n"
	if _, err := c.Assemble("test.loop", 0, nil); err == nil {
		t.Fatal("impossible graph returned a layout")
	}
}
func TestBuilderTriangleRasterSeesAPanelHole(t *testing.T) {
	l := BuilderLayout{Bodies: []BuilderBody{{ID: "wall", Kind: "wall", Box: BuilderBox{Min: BuilderPoint{0, 0, 0}, Max: BuilderPoint{4000, 200, 3000}}, Solid: true}}}
	c := BuilderCatalog{}
	f, err := c.Render(l, BuilderPoint{2000, 1000, 100}, 9000, 320, 200)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, id := range f.IDs {
		if id != 0 {
			n++
		}
	}
	if n < 100 {
		t.Fatal("actual triangles were not rasterized", n)
	}
	l.Bodies = nil
	empty, err := c.Render(l, BuilderPoint{2000, 1000, 100}, 9000, 320, 200)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range empty.IDs {
		if id != 0 {
			t.Fatal("removed panel still rendered")
		}
	}
}

// A frozen level is exactly the chosen layout, checked as any other; a damaged frozen layout is refused.
func TestBuilderFrozenLayoutIsKeptAndChecked(t *testing.T) {
	c := builderFixture()
	chosen, err := c.Assemble("test.loop", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(chosen)
	var frozen BuilderLayout
	_ = json.Unmarshal(raw, &frozen)
	c.Levels[0].Frozen = &frozen
	got, err := c.Assemble("test.loop", 99, nil) // the seed no longer matters
	if err != nil {
		t.Fatal(err)
	}
	if BuilderHash(got) != BuilderHash(chosen) {
		t.Fatal("frozen layout changed")
	}
	var damaged BuilderLayout
	_ = json.Unmarshal(raw, &damaged)
	for i, b := range damaged.Bodies {
		if b.ID == "a.slab" {
			damaged.Bodies = append(damaged.Bodies[:i], damaged.Bodies[i+1:]...)
			break
		}
	}
	c.Levels[0].Frozen = &damaged
	if _, err = c.Assemble("test.loop", 99, nil); err == nil {
		t.Fatal("a damaged frozen layout was accepted")
	}
}

// A frozen level saves only its own reference (level, seed, catalog version, layout hash): the save keeps no copy, it opens again from
// the running catalog, and a changed layout, a changed catalog version, a copy inside the save or another level's layout are refused.
func TestBuilderFrozenSaveIsAReferenceAndRefusesAChangedWorld(t *testing.T) {
	c := builderFixture()
	chosen, err := c.Assemble("test.loop", 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(chosen)
	var frozen BuilderLayout
	_ = json.Unmarshal(raw, &frozen)
	c.Levels[0].Frozen = &frozen
	if _, err = c.FrozenSave(chosen); err != nil {
		t.Fatal(err)
	}
	save, _ := c.FrozenSave(frozen)
	if len(save.LayoutGzip) != 0 || len(save.CatalogGzip) != 0 || save.Schema != "builder.save.v3" {
		t.Fatalf("a frozen save keeps no copy: %+v", save)
	}
	got, err := save.RestoreFrozen(c)
	if err != nil || BuilderHash(got) != BuilderHash(frozen) {
		t.Fatalf("the frozen save does not open again: %v", err)
	}
	other := c
	other.Version = c.Version + "x"
	if _, err = save.RestoreFrozen(other); err == nil {
		t.Fatal("a save made in another catalog version was accepted")
	}
	copied := save
	copied.LayoutGzip = []byte{1}
	if _, err = copied.RestoreFrozen(c); err == nil {
		t.Fatal("a frozen save with a copy inside was accepted")
	}
	wrong := save
	wrong.LayoutSHA = "00"
	if _, err = wrong.RestoreFrozen(c); err == nil {
		t.Fatal("a save of another layout hash was accepted")
	}
	// the catalog moved on: the layout is stale until it is frozen again, for a new game as well as for a save
	stale := c
	stale.Version = c.Version + "y"
	if _, _, err = stale.FrozenLayout("test.loop"); err == nil {
		t.Fatal("a stale frozen layout was accepted")
	}
	if _, err = stale.Assemble("test.loop", 5, nil); err == nil {
		t.Fatal("a stale frozen layout was assembled")
	}
	// a level that is not frozen has no frozen save
	c.Levels[0].Frozen = nil
	if _, err = c.FrozenSave(chosen); err == nil {
		t.Fatal("a level that is not frozen got a frozen save")
	}
}

// A gate whose only control stands behind the gate itself is refused (control-before-gate); the same control on the
// near side is accepted.
func TestBuilderRefusesControlBehindItsOwnGate(t *testing.T) {
	build := func(approach BuilderPoint) BuilderCatalog {
		c := builderFixture()
		// a - b - d in a line: the east door of the entry is the only way on
		c.Kinds[0].Min, c.Kinds[0].Max = 1, 1 // one plain room (b); no c
		d := &c.Levels[0]
		d.Nodes = []BuilderNode{d.Nodes[0], d.Nodes[1], d.Nodes[3]}
		d.Links = []BuilderLink{d.Links[0], d.Links[2]}
		d.Limits.MinLoops = 0 // a line: the gate is the point of this test, not the loop
		entry := &c.Kinds[1]
		v := entry.Variants[0]
		v.Bodies = append(append([]BuilderBody{}, v.Bodies...), BuilderBody{ID: "door.panel", Kind: "door", State: "door", Solid: true, Material: "steel",
			Box: BuilderBox{Min: BuilderPoint{3900, 1000, 0}, Max: BuilderPoint{4000, 3000, 2400}}})
		v.Uses = append(append([]BuilderUse{}, v.Uses...), BuilderUse{ID: "ctl", Role: "door", At: approach, Approach: approach, Target: "door", NameKey: "ui.builder.door"})
		entry.Variants = []BuilderVariant{v}
		return c
	}
	if _, err := build(BuilderPoint{2250, 2250, 0}).Assemble("test.loop", 0, nil); err != nil {
		t.Fatal("control on the near side must pass:", err)
	}
	_, err := build(BuilderPoint{5500, 2000, 0}).Assemble("test.loop", 0, nil)
	var f *BuilderFailure
	if !errors.As(err, &f) || f.Check != "control-before-gate" {
		t.Fatalf("expected control-before-gate, got %v", err)
	}
}
