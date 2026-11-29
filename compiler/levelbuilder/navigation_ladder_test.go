package levelbuilder

import (
	"testing"

	"github.com/strogmv/ang/compiler/locationsdk"
)

// ladderNavFixture is a layout with one 3 m ladder in a passport of the real shape (the footprint cell is the gate cell on the upper
// floor, the wall plane its far side): the upper floor (3 m) is cells 0..9, the lower floor cells 10..15, the gate cell (9,4).
func ladderNavFixture(t *testing.T) (BuilderCatalog, BuilderLayout) {
	t.Helper()
	c, l := accessFixture()
	c.Pieces.Kinds[0] = PieceKind{ID: "ladder.t", Layer: "structure", Footprint: PieceRect{W: 1, H: 1},
		Access: &PieceAccess{Kind: "ladder", Height: 3000, Rungs: 10, Clear: 600, Guard: 1100, Gate: 700, ClimbLine: 400, RungAxis: 200, Outward: "south",
			Foot: [2][2]int{{-130, 630}, {700, 1460}}, Top: [2]int{250, 500}, Joints: [][2]int{{-110, 250}, {610, 250}},
			Climb: []PieceBox{{Min: [3]int{-130, 500, 0}, Max: [3]int{630, 1460, 5000}}}}}
	k := c.Pieces.Kinds[0]
	// the model's origin is chosen so that its gate cell is (9,4) and the climber stands east of the wall plane (x = 5000)
	for _, rotation := range []int{0, 90, 180, 270} {
		local := builderLocalPoint(k, rotation, [2]int{250, 250}, 500)
		m := BuilderModel{ID: "ladder.1", Asset: "ladder.t", At: BuilderPoint{4750 - local[0], 2250 - local[1], 3000}, Rotation: rotation}
		out := accessPoint(k, m, [2]int{250, 750}, 0)
		if out.X == 5250 && out.Y == 2250 {
			l.Models = []BuilderModel{m}
			l.Width, l.Depth = 16, 10
			l.Vertical = []BuilderVertical{{ID: "service", Kind: "ladder", Model: "ladder.1", Width: 600, Headroom: 2200,
				Nodes: []BuilderPoint{{5750, 2250, 0}, {4250, 2250, 3000}}}}
			return c, l
		}
	}
	t.Fatal("no rotation puts the climber east of the wall plane")
	return c, l
}

func TestLadderLinkIsAConnectorOfTheSdkShape(t *testing.T) {
	c, l := ladderNavFixture(t)
	if BuilderLadderEntryRunMM != locationsdk.LadderEntryRunMM || BuilderLadderStepAcrossMM != locationsdk.StepAcrossMM {
		t.Fatal("the builder's ladder numbers are the SDK's")
	}
	// the cells a ladder stands in carry walkable glyphs of the surfaces (so that they can be shut)
	l.Walk = []BuilderWalkCell{{At: BuilderPoint{5250, 2250, 0}}, {At: BuilderPoint{4750, 2250, 3000}}, {At: BuilderPoint{5750, 2250, 0}}, {At: BuilderPoint{4250, 2250, 3000}}}
	n, err := c.Navigation(l)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Connectors) != 1 {
		t.Fatalf("one ladder, one connector: %+v", n.Connectors)
	}
	conn := n.Connectors[0]
	if conn.Kind != "ladder" || conn.BottomMM != 0 || conn.TopMM != 3000 || conn.Direction != "west" || conn.RungOffsetMM != 400 || conn.RungAxisMM != 200 || conn.EntryRunMM != 60 {
		t.Fatalf("the connector's ladder fields: %+v", conn)
	}
	if len(conn.Nodes) != 2 || conn.Nodes[0].Plan != (PieceCell{X: 10, Y: 4}) || conn.Nodes[0].Height != 2800 || conn.Nodes[1].Plan != (PieceCell{X: 9, Y: 4}) || conn.Nodes[1].Height != 3000 {
		t.Fatalf("the connector's nodes: %+v", conn.Nodes)
	}
	// the landing joins the first node, the gate node joins the head cell
	landing, _ := n.NavAt(BuilderPoint{5750, 2250, 0})
	head, _ := n.NavAt(BuilderPoint{4250, 2250, 3000})
	if len(n.Links) != 2 || n.Links[0] != (BuilderNavLink{A: landing, B: conn.Nodes[0].Nav}) || n.Links[1] != (BuilderNavLink{A: conn.Nodes[1].Nav, B: head}) {
		t.Fatalf("the links: %+v", n.Links)
	}
	// the two cells it stands in are shut, the landing and the head are open
	shut1, _ := n.NavAt(BuilderPoint{5250, 2250, 0})
	shut2, _ := n.NavAt(BuilderPoint{4750, 2250, 3000})
	glyph := func(p PieceCell) byte { return n.Terrain[p.Y][p.X] }
	if glyph(shut1) != '#' || glyph(shut2) != '#' || glyph(landing) != '.' || glyph(head) != '.' {
		t.Fatalf("terrain glyphs: climbing cell %c, gate cell %c, landing %c, head %c", glyph(shut1), glyph(shut2), glyph(landing), glyph(head))
	}
	for _, node := range conn.Nodes {
		if glyph(node.Nav) != '.' {
			t.Fatalf("a ladder node is walkable: %c", glyph(node.Nav))
		}
	}
	// a ladder whose cells are not on the floors of its two heights is refused with its own check
	for _, mutate := range []func(*BuilderLayout){
		func(l *BuilderLayout) { l.Surfaces[1].Rect.X, l.Surfaces[1].Rect.W = 12, 4 },
		func(l *BuilderLayout) { l.Surfaces[0].Rect.W = 8 },
	} {
		bad := l
		bad.Surfaces = append([]BuilderSurface(nil), l.Surfaces...)
		mutate(&bad)
		if _, err = c.Navigation(bad); err == nil {
			t.Fatal("a ladder off its floors was given a connector")
		}
	}
}

// A ladder opens exactly one face of the upper floor: the gate cell's, toward the climber. Without the ladder that face is an unguarded
// edge like its neighbours; the neighbours stay unguarded edges with it (deliberate defects: a second gate nobody climbs through, a
// ladder whose gate stands on another cell).
func TestLadderOpensOneFaceOfTheUpperFloorEdge(t *testing.T) {
	c, l := ladderNavFixture(t)
	east := func(l BuilderLayout) map[int]bool { // the faces of the upper floor's east edge (x = 5000), by the cell's y centre
		edges, err := c.boundaryEdges(l)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int]bool{}
		for _, e := range edges {
			if e.Surface == "upper" && e.Normal.X == 500 && e.At.X == 5000 {
				out[e.At.Y] = true
			}
		}
		return out
	}
	with := east(l)
	bare := l
	bare.Vertical = nil
	without := east(bare)
	if len(without) != 10 || with[2250] || len(with) != 9 {
		t.Fatalf("the ladder's gate cell is the only open face: with %v, without %v", with, without)
	}
	// the gate stands on another cell: the face it opened is guarded by nothing, the new one is open
	moved := l
	moved.Models = append([]BuilderModel(nil), l.Models...)
	moved.Models[0].At.Y += 500
	moved.Vertical = []BuilderVertical{l.Vertical[0]}
	moved.Vertical[0].Nodes = []BuilderPoint{{5750, 2750, 0}, {4250, 2750, 3000}}
	if got := east(moved); got[2750] || !got[2250] || len(got) != 9 {
		t.Fatalf("a ladder opens its own gate cell only: %v", got)
	}
}

// A cage is wider than a cell: with one, the cells beside the climbing cell are shut as well; a plain ladder leaves them open.
func TestCagedLadderShutsTheCellsBesideTheClimbingCell(t *testing.T) {
	c, l := ladderNavFixture(t)
	l.Walk = []BuilderWalkCell{{At: BuilderPoint{5250, 1750, 0}}, {At: BuilderPoint{5250, 2250, 0}}, {At: BuilderPoint{5250, 2750, 0}}, {At: BuilderPoint{5750, 1750, 0}}, {At: BuilderPoint{5750, 2250, 0}}, {At: BuilderPoint{5750, 2750, 0}}}
	glyphs := func(c BuilderCatalog) [6]byte {
		n, err := c.Navigation(l)
		if err != nil {
			t.Fatal(err)
		}
		var out [6]byte // the climbing column (x 5250) and the landing column (x 5750), each beside / on / beside the line
		for i, x := range []int{5250, 5750} {
			for j, y := range []int{1750, 2250, 2750} {
				at, _ := n.NavAt(BuilderPoint{x, y, 0})
				out[i*3+j] = n.Terrain[at.Y][at.X]
			}
		}
		return out
	}
	if got := glyphs(c); got != [6]byte{'.', '#', '.', '.', '.', '.'} {
		t.Fatalf("a plain ladder shuts its climbing cell only: %q", got)
	}
	caged := c
	caged.Pieces = &PieceCatalog{Grid: c.Pieces.Grid, Kinds: append([]PieceKind(nil), c.Pieces.Kinds...), AccessRules: c.Pieces.AccessRules}
	access := *caged.Pieces.Kinds[0].Access
	access.Caged = true
	caged.Pieces.Kinds[0].Access = &access
	if got := glyphs(caged); got != [6]byte{'#', '#', '#', '#', '.', '#'} {
		t.Fatalf("a caged ladder shuts the cells beside it too: %q", got)
	}
}
