package levelbuilder

import (
	"errors"
	"slices"
	"testing"
)

// accessFixture is a hand-made layout: an upper floor 3 m high (cells 0..9) with a retaining wall under its east edge and a
// lower floor (cells 10..15) at 0, one 3 m ladder of rotation 270 hanging on that wall, its foot on the lower floor.
func accessFixture() (BuilderCatalog, BuilderLayout) {
	ladder := PieceKind{ID: "ladder.t", Layer: "structure", Footprint: PieceRect{W: 2, H: 1},
		Access: &PieceAccess{Kind: "ladder", Height: 3000, Rungs: 10, Clear: 600, Guard: 1100, Gate: 700, ClimbLine: 400, RungAxis: 200, Outward: "south",
			Foot: [2][2]int{{120, 880}, {700, 1460}}, Top: [2]int{500, 250}, Joints: [][2]int{{140, 250}, {860, 250}},
			Climb: []PieceBox{{Min: [3]int{120, 500, 0}, Max: [3]int{880, 1460, 5000}}}}}
	c := BuilderCatalog{WallHeight: 6000, BodyRadius: 220, BodyHeight: 1850, CartWidth: 1000, Pieces: &PieceCatalog{Grid: 500, Kinds: []PieceKind{ladder}}}
	c.Pieces.AccessRules.PitchMin, c.Pieces.AccessRules.PitchMax, c.Pieces.AccessRules.ClearMin = 254, 356, 406
	c.Pieces.AccessRules.SpiralClearMin, c.Pieces.AccessRules.SpiralRiserMax, c.Pieces.AccessRules.CageFrom = 600, 220, 5000
	c.Pieces.AccessRules.RestEvery, c.Pieces.AccessRules.GuardMin, c.Pieces.AccessRules.RailGap = 8000, 1100, 50
	c.Pieces.AccessRules.ClimbLineMin, c.Pieces.AccessRules.ClimbLineMax, c.Pieces.AccessRules.ToeMin = 250, 480, 178
	c.Pieces.AccessRules.LadderAPPerMetre, c.Pieces.AccessRules.SpiralAPPerMetre, c.Pieces.AccessRules.ClimbEntryAP, c.Pieces.AccessRules.ClimbGateAP = 2, 1, 1, 1
	l := BuilderLayout{
		Surfaces: []BuilderSurface{
			{ID: "upper", Rect: PieceRect{X: 0, Y: 0, W: 10, H: 10}, Height: 3000, Walkable: true, Boundary: "rail", BoundaryHeight: 1100},
			{ID: "lower", Rect: PieceRect{X: 10, Y: 0, W: 6, H: 10}, Height: 0, Walkable: true, Boundary: "wall"},
		},
		Bodies: []BuilderBody{{ID: "wall", Kind: "wall", Solid: true, Material: "concrete", Box: BuilderBox{Min: BuilderPoint{4000, 0, 0}, Max: BuilderPoint{5000, 5000, 3000}}}},
		Models: []BuilderModel{{ID: "ladder.1", Asset: "ladder.t", At: BuilderPoint{4500, 2000, 3000}, Rotation: 270}},
		Vertical: []BuilderVertical{{ID: "service", Kind: "ladder", Model: "ladder.1", Width: 600, Headroom: 2200,
			Nodes: []BuilderPoint{{5750, 2250, 0}, {4250, 2250, 3000}}}},
	}
	return c, l
}

func TestLadderInItsPlacePasses(t *testing.T) {
	c, l := accessFixture()
	if err := c.checkAccess(l); err != nil {
		t.Fatal(err)
	}
	// a ladder is a quiet link of the graph: it joins its two ends in the navigation and is denied to a cart
	if !builderIsAccess("ladder") || !builderIsAccess("spiral") || builderIsAccess("stair") || builderIsAccess("platform") {
		t.Fatal("which kinds are vertical access")
	}
}

// One deliberate defect per check, each asserting that exact check name.
func TestEachLadderCheckRefusesItsOwnDefect(t *testing.T) {
	for _, test := range []struct {
		name, check string
		mutate      func(*BuilderCatalog, *BuilderLayout)
	}{
		{"the passport's pitch is out of range", "ladder-pitch", func(c *BuilderCatalog, l *BuilderLayout) { c.Pieces.Kinds[0].Access.Rungs = 5 }},
		{"the ladder is narrower than the rule", "ladder-width", func(c *BuilderCatalog, l *BuilderLayout) { c.Pieces.Kinds[0].Access.Clear = 300 }},
		{"6 m with no cage", "ladder-cage", func(c *BuilderCatalog, l *BuilderLayout) {
			a := c.Pieces.Kinds[0].Access
			a.Height, a.Rungs = 6000, 20
			l.Vertical[0].Nodes[1].Z = 6000
		}},
		{"9 m with a cage and no rest platform", "ladder-rest", func(c *BuilderCatalog, l *BuilderLayout) {
			a := c.Pieces.Kinds[0].Access
			a.Height, a.Rungs, a.Caged = 9000, 30, true
			l.Vertical[0].Nodes[1].Z = 9000
		}},
		{"the passport's guard is lower than the rule", "access-guard", func(c *BuilderCatalog, l *BuilderLayout) { c.Pieces.Kinds[0].Access.Guard = 900 }},
		{"no gate at the top", "access-gate", func(c *BuilderCatalog, l *BuilderLayout) { c.Pieces.Kinds[0].Access.Gate = 0 }},
		{"a spiral link on a ladder model", "access-kind", func(c *BuilderCatalog, l *BuilderLayout) { l.Vertical[0].Kind = "spiral" }},
		{"the model has no passport", "access-passport", func(c *BuilderCatalog, l *BuilderLayout) { c.Pieces.Kinds[0].Access = nil }},
		{"the nodes are not a rise apart", "access-height", func(c *BuilderCatalog, l *BuilderLayout) { l.Vertical[0].Nodes[1].Z = 2500 }},
		{"the link is narrower than the passport", "access-width", func(c *BuilderCatalog, l *BuilderLayout) { l.Vertical[0].Width = 500 }},
		{"a third node", "access-landing", func(c *BuilderCatalog, l *BuilderLayout) {
			l.Vertical[0].Nodes = append(l.Vertical[0].Nodes, BuilderPoint{4250, 2250, 3000})
		}},
		{"the foot floor is missing", "access-landing", func(c *BuilderCatalog, l *BuilderLayout) { l.Surfaces = l.Surfaces[:1] }},
		{"the upper floor's edge has a 900 mm rail", "access-guard", func(c *BuilderCatalog, l *BuilderLayout) { l.Surfaces[0].BoundaryHeight = 900 }},
		{"a body-high solid stands on the foot approach", "access-foot", func(c *BuilderCatalog, l *BuilderLayout) {
			l.Bodies = append(l.Bodies, BuilderBody{ID: "crate", Kind: "cargo", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{5600, 2000, 0}, Max: BuilderPoint{6200, 2600, 1200}}})
		}},
		{"the foot approach reaches past the lower floor", "access-foot", func(c *BuilderCatalog, l *BuilderLayout) { l.Surfaces[1].Rect.X, l.Surfaces[1].Rect.W = 11, 5 }},
		{"a girder crosses the climbing space", "access-climb", func(c *BuilderCatalog, l *BuilderLayout) {
			l.Bodies = append(l.Bodies, BuilderBody{ID: "girder", Kind: "girder", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{5000, 2200, 3000}, Max: BuilderPoint{7000, 2400, 3100}}})
		}},
		{"nothing solid behind the ladder", "access-wall", func(c *BuilderCatalog, l *BuilderLayout) {
			l.Bodies = slices.DeleteFunc(l.Bodies, func(b BuilderBody) bool { return b.ID == "wall" })
		}},
	} {
		c, l := accessFixture()
		test.mutate(&c, &l)
		err := c.checkAccess(l)
		if err == nil {
			t.Fatalf("%s: accepted", test.name)
		}
		wantCheck(t, err, test.check)
	}
}

// The same norms hold where a ladder is written, in a block variant of the catalog, before any seed is drawn.
func TestCatalogRefusesABadLadderLink(t *testing.T) {
	for _, test := range []struct {
		check  string
		mutate func(*BuilderCatalog)
	}{
		{"", func(c *BuilderCatalog) {}},
		{"ladder-pitch", func(c *BuilderCatalog) { c.Pieces.Kinds[0].Access.Rungs = 5 }},
		{"ladder-cage", func(c *BuilderCatalog) {
			a := c.Pieces.Kinds[0].Access
			a.Height, a.Rungs = 6000, 20
			c.Kinds[0].Variants[0].Vertical[0].Nodes[1].Z = 6000
		}},
		{"access-height", func(c *BuilderCatalog) { c.Kinds[0].Variants[0].Vertical[0].Nodes[1].Z = 2000 }},
		{"access-passport", func(c *BuilderCatalog) { c.Kinds[0].Variants[0].Models[0].Asset = "nothing" }},
	} {
		c := builderFixture()
		ac, _ := accessFixture()
		c.Pieces = ac.Pieces
		v := &c.Kinds[0].Variants[0]
		v.Models = []BuilderModel{{ID: "ladder.1", Asset: "ladder.t"}}
		v.Vertical = []BuilderVertical{{ID: "service", Kind: "ladder", Model: "ladder.1", Width: 600, Headroom: 2200, Nodes: []BuilderPoint{{1000, 1000, 0}, {1000, 500, 3000}}}}
		test.mutate(&c)
		err := c.ValidateCatalog()
		if test.check == "" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		var rule *PieceRuleError
		if !errors.As(err, &rule) || rule.Code != test.check {
			t.Fatalf("expected %q, got %v", test.check, err)
		}
	}
}
