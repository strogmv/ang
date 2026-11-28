package pieces

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureCatalog reads the small self-contained catalog next to this test. A missing or broken fixture is a failure,
// never a skip: the placement guarantees must not stop being checked silently.
func fixtureCatalog(t *testing.T) (PieceCatalog, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "catalog.json"))
	if err != nil {
		t.Fatal("pieces fixture catalog is required:", err)
	}
	var c PieceCatalog
	if err = json.Unmarshal(raw, &c); err != nil {
		t.Fatal("pieces fixture catalog is broken:", err)
	}
	if len(c.Levels) != 1 || c.Levels[0].ID != "level.pilot_bridge" {
		t.Fatal("pieces fixture must hold exactly the level.pilot_bridge level")
	}
	return c, raw
}

var fixtureRule = PieceCoverRule{Rays: []int{450, 1100, 1650}, Half: 1, Full: 3, Probe: 2}

// cargoList is the cargo of a layout without seed, floor and descriptive strings: kind, position, rotation.
func cargoList(l PieceLayout) string {
	var out []string
	for _, p := range l.Pieces {
		if strings.HasPrefix(p.ID, "cargo.") {
			out = append(out, fmt.Sprintf("%s@%d,%d/%d", p.Kind, p.At.X, p.At.Y, p.Rotation))
		}
	}
	return strings.Join(out, ";")
}
func floorList(l PieceLayout) string {
	var out []string
	for _, p := range l.Pieces {
		if strings.HasPrefix(p.ID, "floor.") {
			out = append(out, p.Kind)
		}
	}
	return strings.Join(out, ";")
}

func TestCatalogSeedDeterminismAndRejection(t *testing.T) {
	c, raw := fixtureCatalog(t)
	if err := c.Validate(fixtureRule); err != nil {
		t.Fatal(err)
	}
	layouts := map[string]bool{}
	cargos := map[string]bool{}
	floors := map[string]bool{}
	for seed := uint64(0); seed < 1024; seed++ {
		a, err := c.Place(c.Levels[0].ID, seed)
		if err != nil {
			t.Fatal(seed, err)
		}
		b, err := c.Place(c.Levels[0].ID, seed)
		if err != nil {
			t.Fatal(err)
		}
		ja, _ := json.Marshal(a)
		jb, _ := json.Marshal(b)
		if !bytes.Equal(ja, jb) {
			t.Fatal("nondeterministic seed", seed)
		}
		variant := a
		variant.Seed = 0
		shape, _ := json.Marshal(variant)
		layouts[string(shape)] = true
		cargos[cargoList(a)] = true
		floors[floorList(a)] = true
		if !PieceRouteExists(a, c.Levels[0].Spawn, c.Levels[0].Goal) {
			t.Fatal("route blocked", seed)
		}
	}
	if len(layouts) != 1024 {
		t.Fatal("seed does not vary layout")
	}
	// The cargo itself must change between seeds, not only the floor variants around it.
	if len(cargos) < 200 {
		t.Fatalf("only %d distinct cargo lists over 1024 seeds", len(cargos))
	}
	if len(floors) < 1000 {
		t.Fatalf("only %d distinct floor lists over 1024 seeds", len(floors))
	}
	for _, mutate := range []func(*PieceCatalog){func(c *PieceCatalog) { c.Kinds[0].Footprint.W = 0 }, func(c *PieceCatalog) { c.Kinds[0].Budget.Triangles = 1501 }, func(c *PieceCatalog) { c.Kinds[0].Edges[0].Points[0][2] = 1 }, func(c *PieceCatalog) { c.Kinds[6].Cover = [4]int{2, 2, 2, 2} }, func(c *PieceCatalog) { c.Kinds[6].Passable = true }, func(c *PieceCatalog) { c.Levels[0].Budget.Disk = 1 }} {
		var bad PieceCatalog
		_ = json.Unmarshal(raw, &bad)
		mutate(&bad)
		if bad.Validate(fixtureRule) == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}

// Cargo of one seed does not depend on how many floor variants were drawn, and a non-default seed restores exactly.
func TestSeedStreamsAreSeparate(t *testing.T) {
	c, raw := fixtureCatalog(t)
	id := c.Levels[0].ID
	const seed = 4242
	a, err := c.Place(id, seed)
	if err != nil {
		t.Fatal(err)
	}
	// a floor variant list of other length draws a different number of floor values; cargo must stay the same
	var other PieceCatalog
	_ = json.Unmarshal(raw, &other)
	other.Levels[0].Floors[0].Kinds = append([]string{}, other.Levels[0].Floors[0].Kinds...)
	b, err := other.Place(id, seed)
	if err != nil {
		t.Fatal(err)
	}
	if cargoList(a) != cargoList(b) {
		t.Fatal("cargo changed with identical rules")
	}
	if floorList(a) == "" || cargoList(a) == "" {
		t.Fatal("expected floors and cargo")
	}
	restored, err := c.Place(id, seed)
	if err != nil {
		t.Fatal(err)
	}
	ja, _ := json.Marshal(a)
	jr, _ := json.Marshal(restored)
	if !bytes.Equal(ja, jr) || a.Seed != seed {
		t.Fatal("non-default seed does not restore")
	}
	// only the floor stream is touched when floor variants are the only thing that differs: a level whose floor palette
	// has one entry draws the same count of floor values but a different value, the cargo stays
	var single PieceCatalog
	_ = json.Unmarshal(raw, &single)
	for i := range single.Levels[0].Floors {
		single.Levels[0].Floors[i].Kinds = single.Levels[0].Floors[i].Kinds[:1]
	}
	d, err := single.Place(id, seed)
	if err != nil {
		t.Fatal(err)
	}
	if cargoList(a) != cargoList(d) {
		t.Fatal("cargo depends on the floor palette: the streams are not separate")
	}
}

// Cargo may not stand on the route, on the railing or in the fog band: the rule must refuse, never place it.
func TestCargoRefusedOnRouteRailAndFog(t *testing.T) {
	_, raw := fixtureCatalog(t)
	for name, area := range map[string]PieceRect{
		"route": {X: 10, Y: 14, W: 20, H: 2},
		"fog":   {X: 0, Y: 5, W: 3, H: 10},
	} {
		var bad PieceCatalog
		_ = json.Unmarshal(raw, &bad)
		l := &bad.Levels[0]
		l.Clusters = l.Clusters[:1]
		l.Clusters[0].Area = area
		l.Clusters[0].Count = 1
		l.Clusters[0].MaxAttempts = 256
		if _, err := bad.Place(l.ID, l.Seed); err == nil {
			t.Fatalf("cargo accepted on the %s", name)
		}
	}
	// the railing: cargo wholly on cells a rail or post volume blocks
	var base PieceCatalog
	_ = json.Unmarshal(raw, &base)
	good, err := base.Place(base.Levels[0].ID, base.Levels[0].Seed)
	if err != nil {
		t.Fatal(err)
	}
	var rail PieceVolume
	for _, v := range good.Obstacles {
		if v.Blocks && v.Top > 0 && v.Rect.W*v.Rect.H >= 1 && !base.Levels[0].Route.Contains(PieceCell{X: v.Rect.X, Y: v.Rect.Y}) && v.Rect.Y >= 9 && v.Rect.Y <= 10 {
			rail = v
			break
		}
	}
	if rail.Rect.W == 0 {
		t.Fatal("fixture has no railing volume to test against")
	}
	var bad PieceCatalog
	_ = json.Unmarshal(raw, &bad)
	l := &bad.Levels[0]
	l.Clusters = l.Clusters[:1]
	l.Clusters[0].Area = PieceRect{X: rail.Rect.X, Y: rail.Rect.Y, W: 1, H: 1}
	l.Clusters[0].Kinds = []string{"crate.cube"}
	l.Clusters[0].Count = 1
	l.Clusters[0].MaxAttempts = 64
	if _, err = bad.Place(l.ID, l.Seed); err == nil {
		t.Fatal("cargo accepted on the railing")
	}
}
func TestSharedCoverRuleAndRotation(t *testing.T) {
	for hits, want := range []int{0, 1, 1, 2} {
		if got := PieceCoverClass(hits, 1, 3); got != want {
			t.Fatal(hits, got, want)
		}
	}
	k := PieceKind{Footprint: PieceRect{W: 3, H: 1}}
	if got := PieceRotateRect(k.Footprint, k, 90); got != (PieceRect{W: 1, H: 3}) {
		t.Fatal(got)
	}
}
