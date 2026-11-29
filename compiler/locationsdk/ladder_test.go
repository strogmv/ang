package locationsdk

import (
	"errors"
	"testing"
)

// testLadder: a hall floor (cells 0..11) with a channel beside it: a service landing 3 m under its edge (cells 12..15 x 8..11) on
// two wall consoles anchored to the bank wall under the hall slab, and a ladder from the hall edge down to the landing.
func testLadder() Layout {
	return Layout{
		ID: "test.ladder", UnitMM: UnitMM, Seed: 1, Width: 20, Depth: 22, Grounded: true, BaseSurfaceID: "floor",
		Floor:         []FloorArea{{ID: "slab", Rect: Rect{0, 0, 12, 22}, Reason: "hall"}},
		Entries:       []Cell{{4, 4}},
		CutawayGroups: []CutawayGroup{{ID: "service", Policy: "occluding", Reason: "fade when it hides the hero"}},
		Decks: []Deck{{ID: "landing", Kind: "deck", ElevationMM: -3000, SlabMM: 250, Walkable: true, CutawayGroup: "service",
			Floor: []FloorArea{{ID: "l", Rect: Rect{12, 8, 4, 4}, Reason: "service landing"}}, Reason: "service landing under the hall edge"}},
		Obstacles: []Obstacle{{ID: "gate", Surface: "floor", Rect: Rect{11, 9, 1, 1}, TopMM: 1200, BlocksMovement: true, Style: "panel", Reason: "the gate and the stringer returns of the ladder"},
			{ID: "guard.n", Surface: "landing", Rect: Rect{12, 8, 4, 1}, TopMM: 1100, BlocksMovement: true, Style: "panel", Reason: "guard"},
			{ID: "guard.s", Surface: "landing", Rect: Rect{12, 11, 4, 1}, TopMM: 1100, BlocksMovement: true, Style: "panel", Reason: "guard"},
			{ID: "guard.e", Surface: "landing", Rect: Rect{15, 9, 1, 2}, TopMM: 1100, BlocksMovement: true, Style: "panel", Reason: "guard"}},
		Connectors: []Connector{{ID: "ladder", Kind: "ladder", From: SurfaceRef{Surface: "landing", Cell: Cell{13, 9}}, To: SurfaceRef{Surface: "floor", Cell: Cell{10, 9}},
			Direction: West, Width: 1, RungOffsetMM: 400, RungAxisMM: 200, Flights: []StairFlight{{Risers: 10, Length: 1}}, Reason: "service ladder"}},
		Supports: []Support{
			{ID: "bank", Kind: "retaining_wall", Surface: "landing", From: cellp(11, 8), To: cellp(11, 11), DepthMM: 1050, Reason: "bank wall"},
			{ID: "console", Kind: "wall_console", Surface: "landing", From: cellp(12, 8), To: cellp(12, 11), Reason: "consoles in the bank wall"},
		},
	}
}

func TestLadderConnectorAndRetainingWallCompile(t *testing.T) {
	out := requireBuilt(t, multideckCatalog(), testLadder())
	n := out.Navigation
	var c NavConnector
	for _, x := range n.Connectors {
		if x.ID == "ladder" {
			c = x
		}
	}
	if c.RungOffsetMM != 400 {
		t.Fatalf("the connector keeps the climber's line: %+v", c)
	}
	if c.Kind != "ladder" || len(c.Nodes) != 2 || c.Length != 2 || c.TopMM != 0 || c.BottomMM != -3000 {
		t.Fatalf("ladder connector: %+v", c)
	}
	// the body is on the rungs (a step across under the head) in the first ladder cell and steps onto the floor in the gate
	if c.Nodes[0].Plan != (Cell{12, 9}) || c.Nodes[0].HeightMM != -StepAcrossMM || c.Nodes[1].Plan != (Cell{11, 9}) || c.Nodes[1].HeightMM != 0 {
		t.Fatalf("nodes: %+v", c.Nodes)
	}
	// the foot links to the first ladder cell, the gate cell to the head: both ways walkable from the entry
	if len(n.Links) != 2 {
		t.Fatalf("links: %d", len(n.Links))
	}
	var wall NavSupport
	for _, s := range n.Supports {
		if s.ID == "bank" {
			wall = s
		}
	}
	if wall.Kind != "retaining_wall" || len(wall.Cells) != 4 {
		t.Fatalf("retaining wall: %+v", wall)
	}
}

func TestLadderAndRetainingWallDefectsFailWithTheirOwnCode(t *testing.T) {
	tests := []struct {
		name, code string
		edit       func(*Layout)
	}{
		{"rung pitch too small", "ladder_rung_pitch", func(l *Layout) { l.Connectors[0].Flights[0].Risers = 14 }},
		{"rung pitch too big", "ladder_rung_pitch", func(l *Layout) { l.Connectors[0].Flights[0].Risers = 5 }},
		{"landings too far apart", "connector_geometry", func(l *Layout) { l.Connectors[0].From.Cell = Cell{15, 9}; l.Connectors[0].To.Cell = Cell{9, 9} }},
		{"landings not on one line", "connector_geometry", func(l *Layout) { l.Connectors[0].To.Cell = Cell{10, 10} }},
		{"gate not blocked", "unsupported_stair", func(l *Layout) { l.Obstacles = l.Obstacles[1:] }},
		{"two flights", "stair_flights", func(l *Layout) {
			l.Connectors[0].Flights = append(l.Connectors[0].Flights, StairFlight{Risers: 3, Length: 1})
		}},
		{"flight longer than a cell", "stair_flights", func(l *Layout) { l.Connectors[0].Flights[0].Length = 2 }},
		{"no climber line", "ladder_rung_offset", func(l *Layout) { l.Connectors[0].RungOffsetMM = 0 }},
		{"climber too close to the wall", "ladder_rung_offset", func(l *Layout) { l.Connectors[0].RungOffsetMM = 200 }},
		{"climber outside the first cell", "ladder_rung_offset", func(l *Layout) { l.Connectors[0].RungOffsetMM = 520 }},
		{"axis in the wall", "ladder_rung_axis", func(l *Layout) { l.Connectors[0].RungAxisMM = 100 }},
		{"axis behind the climber", "ladder_rung_axis", func(l *Layout) { l.Connectors[0].RungAxisMM = 450 }},
		{"too wide", "stair_width", func(l *Layout) { l.Connectors[0].Width = 2 }},
		{"ladder cell without slab", "unsupported_stair", func(l *Layout) {
			l.Decks[0].Floor[0].Rect = Rect{13, 8, 3, 4}
			l.Obstacles[1].Rect = Rect{13, 8, 3, 1}
			l.Obstacles[2].Rect = Rect{13, 11, 3, 1}
			l.Obstacles[3].Rect = Rect{15, 9, 1, 2}
		}},
		{"descending ladder", "stair_direction", func(l *Layout) {
			c := &l.Connectors[0]
			c.From, c.To, c.Direction = c.To, c.From, East
		}},
		{"wall under no slab", "unsupported_wall_support", func(l *Layout) { l.Supports[0].From, l.Supports[0].To = cellp(16, 8), cellp(16, 11) }},
		{"wall on the deck itself", "unsupported_wall_support", func(l *Layout) { l.Supports[0].From, l.Supports[0].To = cellp(12, 8), cellp(12, 11) }},
		{"wall too shallow", "support_definition", func(l *Layout) { l.Supports[0].DepthMM = 200 }},
		{"no bank wall for the consoles", "unsupported_wall_support", func(l *Layout) { l.Supports = l.Supports[1:] }},
		{"landing edge unguarded", "unprotected_deck_edge", func(l *Layout) { l.Obstacles = append(l.Obstacles[:2], l.Obstacles[3:]...) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := testLadder()
			tt.edit(&l)
			_, err := Build(multideckCatalog(), l)
			var invalid *ValidationError
			if !errors.As(err, &invalid) || invalid.Diagnostics[0].Code != tt.code {
				t.Fatalf("expected %s, got %v", tt.code, err)
			}
		})
	}
}
