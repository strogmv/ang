package pieces

import (
	"errors"
	"strings"
	"testing"
)

var accessRules = PieceAccessRules{PitchMin: 254, PitchMax: 356, ClearMin: 406, SpiralClearMin: 600, SpiralRiserMax: 220, CageFrom: 5000, RestEvery: 8000, GuardMin: 1100, RailGap: 50, ToeMin: 178, ClimbLineMin: 250, ClimbLineMax: 480, ClimbEntryAP: 1, ClimbGateAP: 1, LadderAPPerMetre: 2, SpiralAPPerMetre: 1}

func accessKind(k PieceKind) PieceKind {
	k.Cover = PieceDerivedCover(k, fixtureRule)
	k.Rotations = []int{0, 90, 180, 270}
	for _, r := range k.Rotations {
		k.Paint = append(k.Paint, PiecePaint{Rotation: r})
	}
	k.Model = "res://pieces/" + k.ID + ".glb"
	k.Reason = "test fixture"
	k.Budget = PieceBudget{Class: "small", Triangles: 1000, Texture: 1024, Disk: 1000, VRAM: 1000}
	return k
}

// accessCatalog is one hall floor (cells 5..14), a 1 m wide ladder 3 m down its east edge (rotation 270), two guard rails that
// end on the stringer returns and a service landing under the foot.
func accessCatalog() PieceCatalog {
	ladder := accessKind(PieceKind{ID: "ladder.t", Layer: "structure", Footprint: PieceRect{W: 2, H: 1}, Height: 1200, Passable: false,
		Volumes: []PieceVolume{{Rect: PieceRect{W: 2, H: 1}, Top: 1200, Blocks: true}},
		Access: &PieceAccess{Kind: "ladder", Height: 3000, Rungs: 10, Clear: 600, Guard: 1100, Gate: 700, ClimbLine: 400, RungAxis: 200, Outward: "south",
			Foot: [2][2]int{{120, 880}, {700, 1460}}, Top: [2]int{500, 250}, Joints: [][2]int{{140, 250}, {860, 250}},
			Climb: []PieceBox{{Min: [3]int{120, 500, 0}, Max: [3]int{880, 1460, 5000}}}}})
	rail := func(id string, start, end int) PieceKind {
		return accessKind(PieceKind{ID: id, Layer: "structure", Footprint: PieceRect{W: 1, H: 1}, Height: 1100, Passable: false,
			Volumes: []PieceVolume{{Rect: PieceRect{W: 1, H: 1}, Top: 1100, Blocks: true}},
			Guard:   &PieceGuard{Height: 1100, Outward: "south", Start: start, End: end}})
	}
	floor := accessKind(PieceKind{ID: "floor.t", Layer: "floor", Footprint: PieceRect{W: 1, H: 1}, Height: 100, Passable: true})
	floor.Budget.Triangles = 10
	bed := accessKind(PieceKind{ID: "bed.t", Layer: "lower", Footprint: PieceRect{W: 8, H: 8}, Height: 100, Passable: true, LevelMM: -4300})
	landing := accessKind(PieceKind{ID: "landing.t", Layer: "lower", Footprint: PieceRect{W: 3, H: 2}, Height: 1100, Passable: true, LevelMM: -3000, Rail: 1100})
	fixed := []PiecePlaced{{ID: "ladder.1", Kind: "ladder.t", At: PieceCell{X: 14, Y: 9}, Rotation: 270, Reason: "r"},
		{ID: "rail.n", Kind: "rail.north", At: PieceCell{X: 14, Y: 8}, Rotation: 270, Reason: "r"},
		{ID: "rail.s", Kind: "rail.south", At: PieceCell{X: 14, Y: 11}, Rotation: 270, Reason: "r"},
		{ID: "landing.1", Kind: "landing.t", At: PieceCell{X: 15, Y: 9}, Reason: "r"},
		{ID: "bed.1", Kind: "bed.t", At: PieceCell{X: 15, Y: 6}, Reason: "r"}}
	return PieceCatalog{Grid: 500, AccessRules: accessRules, Kinds: []PieceKind{floor, ladder, rail("rail.north", 130, 0), rail("rail.south", 0, 130), landing, bed},
		Levels: []PieceLevel{{ID: "level.t", Seed: 1, Width: 40, Depth: 30, Fog: 3, Floors: []PieceFloorRule{{Rect: PieceRect{X: 5, Y: 5, W: 10, H: 10}, Kinds: []string{"floor.t"}}},
			Fixed: fixed, Route: PieceRect{X: 6, Y: 6, W: 2, H: 2}, Spawn: PieceCell{X: 6, Y: 6}, Goal: PieceCell{X: 8, Y: 8},
			Budget: PieceBudget{Class: "large", Triangles: 100000, Texture: 2048, Disk: 1 << 26, VRAM: 1 << 27}}}}
}

func TestLadderOnItsLevelPasses(t *testing.T) {
	c := accessCatalog()
	if err := c.Validate(fixtureRule); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Place("level.t", 1); err != nil {
		t.Fatal(err)
	}
}

// Every rule of vertical access has one deliberate defect that must fail with its own code.
func TestLadderDefectsFailWithTheirOwnCode(t *testing.T) {
	kind := func(c *PieceCatalog, id string) *PieceKind {
		for i := range c.Kinds {
			if c.Kinds[i].ID == id {
				return &c.Kinds[i]
			}
		}
		t.Fatal("no kind", id)
		return nil
	}
	cases := []struct {
		code   string
		mutate func(*PieceCatalog)
	}{
		{"ladder-pitch", func(c *PieceCatalog) { kind(c, "ladder.t").Access.Rungs = 5 }},
		{"ladder-width", func(c *PieceCatalog) { kind(c, "ladder.t").Access.Clear = 300 }},
		{"ladder-cage", func(c *PieceCatalog) { a := kind(c, "ladder.t").Access; a.Height, a.Rungs = 6000, 20 }},
		{"ladder-rest", func(c *PieceCatalog) { a := kind(c, "ladder.t").Access; a.Height, a.Rungs, a.Caged = 9000, 30, true }},
		{"access-guard", func(c *PieceCatalog) { kind(c, "ladder.t").Access.Guard = 900 }},
		{"access-gate", func(c *PieceCatalog) { kind(c, "ladder.t").Access.Gate = 0 }},
		{"access-toe", func(c *PieceCatalog) { kind(c, "ladder.t").Access.RungAxis = 120 }},
		{"access-climb-line", func(c *PieceCatalog) { kind(c, "ladder.t").Access.ClimbLine = 0 }},
		{"access-climb-line", func(c *PieceCatalog) { kind(c, "ladder.t").Access.ClimbLine = 600 }},
		{"access-kind", func(c *PieceCatalog) { kind(c, "ladder.t").Access.Kind = "rope" }},
		{"guard rail", func(c *PieceCatalog) { kind(c, "rail.north").Guard.Height = 900 }},
		{"lower piece", func(c *PieceCatalog) { kind(c, "landing.t").LevelMM = 0 }},
		{"access-foot", func(c *PieceCatalog) { kind(c, "landing.t").Rail = 0 }},
		{"access-edge", func(c *PieceCatalog) {
			c.Levels[0].Floors = append(c.Levels[0].Floors, PieceFloorRule{Rect: PieceRect{X: 15, Y: 9, W: 1, H: 2}, Kinds: []string{"floor.t"}})
			c.Levels[0].Fixed = c.Levels[0].Fixed[:3]
		}},
		{"access-guard", func(c *PieceCatalog) { c.Levels[0].Fixed = []PiecePlaced{c.Levels[0].Fixed[0], c.Levels[0].Fixed[3]} }},
		{"access-guard", func(c *PieceCatalog) { c.Levels[0].Fixed[1].Rotation = 90 }},
		{"access-rail-gap", func(c *PieceCatalog) { kind(c, "rail.north").Guard.Start = 0 }},
		{"access-rail-gap", func(c *PieceCatalog) { kind(c, "rail.south").Guard.End = 300 }},
		{"access-foot", func(c *PieceCatalog) { c.Levels[0].Fixed = c.Levels[0].Fixed[:3] }},
		{"access-foot", func(c *PieceCatalog) { kind(c, "landing.t").LevelMM = -2500 }},
		{"access-foot", func(c *PieceCatalog) { c.Levels[0].Fixed[3].At.Y = 12 }},
	}
	for _, tc := range cases {
		c := accessCatalog()
		tc.mutate(&c)
		for i := range c.Kinds {
			if c.Kinds[i].Layer != "floor" {
				c.Kinds[i].Cover = PieceDerivedCover(c.Kinds[i], fixtureRule)
			}
		}
		err := c.Validate(fixtureRule)
		if err == nil || !strings.Contains(err.Error(), tc.code) {
			t.Fatalf("defect %q: got %v", tc.code, err)
		}
	}
}

// The climbing space check cannot be reached through Place (the space is over the drop), so it is tested directly.
func TestLadderClimbingSpaceMustBeFree(t *testing.T) {
	c := accessCatalog()
	k, _ := c.Kind("ladder.t")
	p := c.Levels[0].Fixed[0]
	floor := map[PieceCell]bool{}
	guard := map[PieceCell]PieceGuardCell{}
	lowers := []PieceLower{{ID: "landing.1", Rect: PieceRect{X: 15, Y: 9, W: 3, H: 2}, Level: -3000, Rail: 1100}}
	for y := 5; y < 15; y++ {
		for x := 5; x < 15; x++ {
			floor[PieceCell{X: x, Y: y}] = true
		}
	}
	rk, _ := c.Kind("rail.north")
	sk, _ := c.Kind("rail.south")
	guard[PieceCell{X: 14, Y: 8}] = PieceGuardCell{Top: 1100, Kind: rk, P: c.Levels[0].Fixed[1]}
	guard[PieceCell{X: 14, Y: 11}] = PieceGuardCell{Top: 1100, Kind: sk, P: c.Levels[0].Fixed[2]}
	if err := c.CheckPlaced(k, p, floor, guard, map[PieceCell]bool{}, lowers); err != nil {
		t.Fatal(err)
	}
	err := c.CheckPlaced(k, p, floor, guard, map[PieceCell]bool{{X: 15, Y: 9}: true}, lowers)
	if err == nil || !strings.Contains(err.Error(), "access-climb") {
		t.Fatal(err)
	}
}

func TestSpiralNormsAndSides(t *testing.T) {
	a := PieceAccess{Kind: "spiral", Height: 2795, Risers: 13, Riser: 215, Clear: 675, Guard: 1100, Gate: 783, Outward: "south"}
	if err := a.Check("spiral.t", accessRules); err != nil {
		t.Fatal(err)
	}
	for code, mutate := range map[string]func(*PieceAccess){"spiral-riser": func(a *PieceAccess) { a.Risers, a.Riser = 11, 254 }, "spiral-clear": func(a *PieceAccess) { a.Clear = 500 }, "spiral-rise": func(a *PieceAccess) { a.Riser = 150 }} {
		b := a
		mutate(&b)
		if err := b.Check("spiral.t", accessRules); err == nil || !strings.Contains(err.Error(), code) {
			t.Fatal(code, err)
		}
	}
	for side, want := range map[string]string{"north": "east", "east": "south", "south": "west", "west": "north"} {
		if got := PieceTurnSide(side, 90); got != want {
			t.Fatal(side, got)
		}
	}
	k := PieceKind{Footprint: PieceRect{W: 2, H: 1}}
	for rot, want := range map[int][2]int{0: {140, 250}, 90: {250, 140}, 180: {860, 250}, 270: {250, 860}} {
		if got := PieceLocalPoint(k, rot, [2]int{140, 250}, 500); got != want {
			t.Fatal(rot, got, want)
		}
	}
}

func TestClimbCostAndWhoMayClimb(t *testing.T) {
	ladder := PieceAccess{Kind: "ladder", Height: 3000}
	if got := ladder.ClimbCost(accessRules); got != 8 {
		t.Fatal("a 3 m ladder costs 8 AP (1 + 3*2 + 1), got", got)
	}
	if got := (PieceAccess{Kind: "ladder", Height: 2500}).ClimbCost(accessRules); got != 8 {
		t.Fatal("2.5 m rounds up to 3 metres, got", got)
	}
	if got := (PieceAccess{Kind: "spiral", Height: 2795}).ClimbCost(accessRules); got != 5 {
		t.Fatal("a spiral rises at 1 AP per metre, got", got)
	}
	if err := ladder.CheckClimb(PieceClimber{APLeft: 8}, accessRules); err != nil {
		t.Fatal(err)
	}
	for code, who := range map[string]PieceClimber{
		"climb-combat": {InCombat: true, APLeft: 99}, "climb-cart": {PushesCart: true, APLeft: 99},
		"climb-hands": {LoadInHands: true, APLeft: 99}, "climb-ap": {APLeft: 7},
	} {
		err := ladder.CheckClimb(who, accessRules)
		var rule *PieceRuleError
		if !errors.As(err, &rule) || rule.Code != code {
			t.Fatal(code, err)
		}
	}
}

// The SDK of a level with a landing and a ladder over it: a deck, consoles on the wall, the wall, the guard as obstacles of the deck, the
// ladder connector (its gate is one cell: the foot two cells out, the head one cell in front).
func TestServiceDecksForLandingAndLadder(t *testing.T) {
	c := accessCatalog()
	ladder1 := accessKind(PieceKind{ID: "ladder1.t", Layer: "structure", Footprint: PieceRect{W: 1, H: 1}, Height: 1200, Passable: false,
		Volumes: []PieceVolume{{Rect: PieceRect{W: 1, H: 1}, Top: 1200, Blocks: true}},
		Access: &PieceAccess{Kind: "ladder", Height: 3000, Rungs: 10, Clear: 600, Guard: 1100, Gate: 700, ClimbLine: 400, RungAxis: 200, Outward: "south",
			Foot: [2][2]int{{-130, 630}, {700, 1460}}, Top: [2]int{250, 250}, Joints: [][2]int{{-110, 250}, {610, 250}},
			Climb: []PieceBox{{Min: [3]int{-130, 500, 0}, Max: [3]int{630, 1460, 5000}}}}})
	wall := accessKind(PieceKind{ID: "wall.t", Layer: "structure", Footprint: PieceRect{W: 1, H: 10}, Height: 100, Passable: true, WallBottom: -4300})
	short := func(id string, start, end int) PieceKind {
		return accessKind(PieceKind{ID: id, Layer: "structure", Footprint: PieceRect{W: 1, H: 1}, Height: 1100, Passable: false,
			Volumes: []PieceVolume{{Rect: PieceRect{W: 1, H: 1}, Top: 1100, Blocks: true}}, Guard: &PieceGuard{Height: 1100, Outward: "south", Start: start, End: end}})
	}
	guard := accessKind(PieceKind{ID: "guard.t", Layer: "lower", Footprint: PieceRect{W: 3, H: 3}, Height: 1100, Passable: false, LevelMM: -3000, Rail: 1100, WallSide: "west",
		Volumes: []PieceVolume{{Rect: PieceRect{X: 0, Y: 0, W: 3, H: 1}, Top: 1100, Blocks: true}}})
	c.Kinds = []PieceKind{c.Kinds[0], ladder1, short("rail.a", 0, -110), short("rail.b", -110, 0), guard, wall}
	l := &c.Levels[0]
	l.Fixed = []PiecePlaced{{ID: "ladder.1", Kind: "ladder1.t", At: PieceCell{X: 14, Y: 9}, Rotation: 270, Reason: "r"},
		{ID: "rail.n", Kind: "rail.b", At: PieceCell{X: 14, Y: 8}, Rotation: 270, Reason: "r"}, {ID: "rail.s", Kind: "rail.a", At: PieceCell{X: 14, Y: 10}, Rotation: 270, Reason: "r"},
		{ID: "landing.1", Kind: "guard.t", At: PieceCell{X: 15, Y: 8}, Reason: "r"}, {ID: "wall.1", Kind: "wall.t", At: PieceCell{X: 14, Y: 5}, Reason: "bank wall"}}
	layout, err := c.Place("level.t", 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.serviceDecks(layout)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int{"decks": 1, "supports": 2, "railings": 0, "connectors": 1, "obstacles_extra": 1} {
		if got := len(out[key].([]any)); got != want {
			t.Fatalf("%s: %d, want %d: %v", key, got, want, out[key])
		}
	}
	conn := out["connectors"].([]any)[0].(map[string]any)
	if conn["direction"] != "west" || conn["width"] != 1 || conn["from"].(map[string]any)["cell"] != (PieceCell{X: 16, Y: 9}) || conn["to"].(map[string]any)["cell"] != (PieceCell{X: 13, Y: 9}) {
		t.Fatal(conn)
	}
	wallSupport := out["supports"].([]any)[1].(map[string]any)
	if wallSupport["kind"] != "retaining_wall" || wallSupport["depth_mm"] != 1050 {
		t.Fatal(wallSupport)
	}
}
