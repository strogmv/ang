package levelbuilder

import (
	"fmt"
	"slices"
)

// BuilderNavigation is a wire-compatible construction of the existing
// DeckVolume/locationsdk.Navigation format. It introduces no movement rules.
type BuilderNavigation struct {
	Schema     string                `json:"schema"`
	PlanWidth  int                   `json:"plan_width"`
	PlanDepth  int                   `json:"plan_depth"`
	NavWidth   int                   `json:"nav_width"`
	NavDepth   int                   `json:"nav_depth"`
	Eye        int                   `json:"eye_mm"`
	Targets    []int                 `json:"target_mm"`
	SightRange int                   `json:"sight_range_cells"`
	Surfaces   []BuilderNavSurface   `json:"surfaces"`
	Connectors []BuilderNavConnector `json:"connectors"`
	Links      []BuilderNavLink      `json:"links"`
	Obstacles  []BuilderNavObstacle  `json:"obstacles"`
	Solids     []BuilderNavSpan      `json:"solids"`
	Terrain    []string              `json:"-"`
}
type BuilderNavSurface struct {
	ID        string      `json:"id"`
	Index     int         `json:"index"`
	Elevation int         `json:"elevation_mm"`
	SlabMM    int         `json:"slab_mm"`
	Walkable  bool        `json:"walkable"`
	Grounded  bool        `json:"grounded"`
	NavRow    int         `json:"nav_row"`
	Slab      []PieceRect `json:"slab"`
}
type BuilderNavNode struct {
	Nav    PieceCell `json:"nav"`
	Plan   PieceCell `json:"plan"`
	Height int       `json:"height_mm"`
}
type BuilderNavConnector struct {
	ID    string           `json:"id"`
	Nodes []BuilderNavNode `json:"nodes"`
	// A ladder (Kind "ladder") is a one-lane way for one body with its hands on the rungs: the same fields as the SDK's ladder
	// connector (locationsdk.NavConnector), so the server body and the client read it as they read the SDK's.
	Kind         string `json:"kind,omitempty"`
	BottomMM     int    `json:"bottom_mm,omitempty"`
	TopMM        int    `json:"top_mm,omitempty"`
	Direction    string `json:"direction,omitempty"`
	RungOffsetMM int    `json:"rung_offset_mm,omitempty"`
	RungAxisMM   int    `json:"rung_axis_mm,omitempty"`
	EntryRunMM   int    `json:"entry_run_mm,omitempty"`
}

// BuilderLadderEntryRunMM is the plan distance over which the climber takes hold of the rungs (a hand's breadth); the same number as
// locationsdk.LadderEntryRunMM (a test of ANG holds the two equal: this file is shipped into the server's own package).
const BuilderLadderEntryRunMM = 60

// BuilderLadderStepAcrossMM is the last rise the climber steps across the edge: the first node stands this far under the top (the SDK's StepAcrossMM).
const BuilderLadderStepAcrossMM = 200

type BuilderNavLink struct {
	A PieceCell `json:"a"`
	B PieceCell `json:"b"`
}
type BuilderNavSpan struct {
	Rect   PieceRect `json:"rect"`
	Bottom int       `json:"bottom_mm"`
	Top    int       `json:"top_mm"`
}
type BuilderNavObstacle struct {
	ID     string    `json:"id"`
	Rect   PieceRect `json:"rect"`
	Bottom int       `json:"bottom_mm"`
	Top    int       `json:"top_mm"`
	Blocks bool      `json:"blocks_movement"`
}

func (n BuilderNavigation) NavAt(p BuilderPoint) (PieceCell, bool) {
	for _, s := range n.Surfaces {
		if s.Elevation != p.Z {
			continue
		}
		for _, r := range s.Slab {
			q := PieceCell{X: p.X / 500, Y: p.Y / 500}
			if r.Contains(q) {
				q.Y += s.NavRow
				return q, true
			}
		}
	}
	return PieceCell{}, false
}
func (c BuilderCatalog) Navigation(l BuilderLayout) (BuilderNavigation, error) {
	return c.NavigationState(l, nil)
}

// BuilderStates lists the layout's doors and gates: every state a body names.
func BuilderStates(l BuilderLayout) []string {
	var out []string
	for _, b := range l.Bodies {
		if b.State != "" && !slices.Contains(out, b.State) {
			out = append(out, b.State)
		}
	}
	slices.Sort(out)
	return out
}

// NavigationState is the same navigation with the named doors and gates shut:
// their leaves block movement and sight like any other solid body.
func (c BuilderCatalog) NavigationState(l BuilderLayout, closed map[string]bool) (BuilderNavigation, error) {
	n := BuilderNavigation{Schema: "ang.multideck.v1", PlanWidth: l.Width, PlanDepth: l.Depth, NavWidth: l.Width, Eye: 1600, Targets: append([]int{}, c.Cover.Rays...), SightRange: 32}
	heights := []int{}
	for _, s := range l.Surfaces {
		if s.Walkable && !slices.Contains(heights, s.Height) {
			heights = append(heights, s.Height)
		}
	}
	slices.Sort(heights)
	slices.Reverse(heights)
	if len(heights) > 32 {
		return n, fmt.Errorf("builder: too many floor bands")
	}
	for i, h := range heights {
		s := BuilderNavSurface{ID: fmt.Sprintf("builder.deck.%d", h), Index: i, Elevation: h, SlabMM: 180, Walkable: true, Grounded: i == len(heights)-1, NavRow: i * l.Depth}
		for _, f := range l.Surfaces {
			if f.Walkable && f.Height == h {
				s.Slab = append(s.Slab, f.Rect)
			}
		}
		n.Surfaces = append(n.Surfaces, s)
	}
	n.NavDepth = len(heights) * l.Depth
	var blockedNav []PieceCell // surface cells a ladder stands in: the body does not walk into them
	for _, v := range l.Vertical {
		if v.Kind == "ladder" {
			conn, links, blocked, err := c.ladderNavigation(l, v, &n)
			if err != nil {
				return n, err
			}
			n.Connectors = append(n.Connectors, conn)
			n.Links = append(n.Links, links...)
			blockedNav = append(blockedNav, blocked...)
			continue
		}
		if v.Kind == "platform" || builderIsAccess(v.Kind) { // a spiral is still a quiet link of the builder graph
			continue
		}
		if len(v.Nodes) < 3 {
			return n, fmt.Errorf("builder stair %s: no internal nodes", v.ID)
		}
		conn := BuilderNavConnector{ID: v.ID}
		base := n.NavDepth
		n.NavDepth += len(v.Nodes) + 1
		// The ready two-metre stair retains its side stringers. Its clear central
		// metre is two ordinary 500 mm lanes, checked against the actual treads.
		// the lanes lie across the direction of travel, whichever way the flight is turned
		across := func(lane int) (int, int) {
			if builderAbs(v.Nodes[1].X-v.Nodes[0].X) >= builderAbs(v.Nodes[1].Y-v.Nodes[0].Y) {
				return 0, lane * 500
			}
			return lane * 500, 0
		}
		for lane := -1; lane <= 0; lane++ {
			lx, ly := across(lane)
			var first, last PieceCell
			for i := 1; i < len(v.Nodes)-1; i++ {
				p := v.Nodes[i]
				p.X += lx
				p.Y += ly
				node := BuilderNavNode{Nav: PieceCell{X: p.X / 500, Y: base + i}, Plan: PieceCell{X: p.X / 500, Y: p.Y / 500}, Height: p.Z}
				conn.Nodes = append(conn.Nodes, node)
				if i == 1 {
					first = node.Nav
				}
				if i == len(v.Nodes)-2 {
					last = node.Nav
				}
			}
			a := v.Nodes[0]
			a.X += lx
			a.Y += ly
			b := v.Nodes[len(v.Nodes)-1]
			b.X += lx
			b.Y += ly
			na, ok := n.NavAt(a)
			nb, ok2 := n.NavAt(b)
			if !ok || !ok2 {
				return n, fmt.Errorf("builder stair %s: landing outside floor", v.ID)
			}
			n.Links = append(n.Links, BuilderNavLink{na, first}, BuilderNavLink{last, nb})
		}
		n.Connectors = append(n.Connectors, conn)
	}
	if n.NavWidth*n.NavDepth > 1<<20 {
		return n, fmt.Errorf("builder: navigation budget")
	}
	rows := make([][]byte, n.NavDepth)
	for i := range rows {
		rows[i] = make([]byte, n.NavWidth)
		for j := range rows[i] {
			rows[i][j] = ' '
		}
	}
	for _, w := range l.Walk {
		at, ok := n.NavAt(w.At)
		if !ok {
			return n, fmt.Errorf("builder walk cell outside floor")
		}
		glyph := byte('.')
		if !builderBodyFree(l, w.At, c.BodyRadius, c.BodyHeight, closed) {
			glyph = '#'
		}
		rows[at.Y][at.X] = glyph
	}
	for _, v := range n.Connectors {
		for _, p := range v.Nodes {
			glyph := byte('.')
			if v.Kind != "ladder" && !builderBodyFree(l, BuilderPoint{p.Plan.X*500 + 250, p.Plan.Y*500 + 250, p.Height}, c.BodyRadius, c.BodyHeight, closed) {
				glyph = '#'
			}
			rows[p.Nav.Y][p.Nav.X] = glyph
		}
	}
	for _, at := range blockedNav {
		rows[at.Y][at.X] = '#'
	}
	for _, b := range l.Bodies {
		if !b.Solid || b.State != "" && !closed[b.State] {
			continue
		}
		x, y := builderFloorDiv(b.Box.Min.X, 500), builderFloorDiv(b.Box.Min.Y, 500)
		xx, yy := -builderFloorDiv(-b.Box.Max.X, 500), -builderFloorDiv(-b.Box.Max.Y, 500)
		r := PieceRect{X: x, Y: y, W: xx - x, H: yy - y}
		if r.X < 0 || r.Y < 0 || xx > l.Width || yy > l.Depth || r.W < 1 || r.H < 1 {
			return n, fmt.Errorf("builder volume %s outside plan", b.ID)
		}
		n.Obstacles = append(n.Obstacles, BuilderNavObstacle{b.ID, r, b.Box.Min.Z, b.Box.Max.Z, true})
		n.Solids = append(n.Solids, BuilderNavSpan{r, b.Box.Min.Z, b.Box.Max.Z})
	}
	for _, r := range rows {
		n.Terrain = append(n.Terrain, string(r))
	}
	return n, nil
}

// ladderGeometry is where a ladder link stands in the layout: its gate cell (centre, at the height of the upper floor), the cell
// step one cell outward of the wall plane (dx, dy; the climber's side) and its passport. In the model's frame the footprint cell is the
// gate cell on the upper floor and the wall plane is its far side.
func (c BuilderCatalog) ladderGeometry(l BuilderLayout, v BuilderVertical) (gate BuilderPoint, dx, dy int, k PieceKind, err error) {
	k, m, err := c.accessLinkNorms(l.Models, v)
	if err != nil {
		return gate, 0, 0, k, accessFail(l, v, err, BuilderPoint{})
	}
	a := k.Access
	lateral := a.Top[0]
	plane := accessPoint(k, m, [2]int{lateral, 500}, 0)
	gate = accessPoint(k, m, [2]int{lateral, 250}, 0)
	outer := accessPoint(k, m, [2]int{lateral, 750}, 0)
	dx, dy = (outer.X-gate.X)/500, (outer.Y-gate.Y)/500
	if gate.X%500 != 250 || gate.Y%500 != 250 || builderAbs(dx)+builderAbs(dy) != 1 || plane.X != gate.X+250*dx || plane.Y != gate.Y+250*dy {
		return gate, 0, 0, k, builderFail(l, "access-cell", v.ID, "", gate, "the ladder's gate cell must be a whole cell of the grid with its wall plane on the cell's far side")
	}
	gate.Z = v.Nodes[1].Z
	return gate, dx, dy, k, nil
}

// ladderOpensEdge says whether a ladder link opens the edge of an upper floor's cell: the face of its gate cell toward the climber.
// Nothing else near it is excused; the gate is the one gap in the guard of the upper floor's edge.
func (c BuilderCatalog) ladderOpensEdge(l BuilderLayout, centre, d BuilderPoint) bool {
	for _, v := range l.Vertical {
		if v.Kind != "ladder" || len(v.Nodes) != 2 {
			continue
		}
		gate, dx, dy, _, err := c.ladderGeometry(l, v)
		if err != nil {
			continue
		}
		if centre.X == gate.X && centre.Y == gate.Y && centre.Z == gate.Z && d.X == 500*dx && d.Y == 500*dy {
			return true
		}
	}
	return false
}

// ladderNavigation is the connector of a ladder link: the SDK's one-cell ladder in the builder's own rows. In the model's frame the
// footprint cell is the gate cell on the upper floor (the wall plane is its far side); outward of the plane lie the cell of the
// climbing line (the first node, its height a step under the top) and the landing cell on the foot floor; beyond the gate lies the
// head cell. The body walks landing -> first node, rises on the line, steps across the gate node onto the head cell. The two cells a ladder
// stands in are shut to walking (the gate cell on the upper floor, the climbing cell on the foot floor).
func (c BuilderCatalog) ladderNavigation(l BuilderLayout, v BuilderVertical, n *BuilderNavigation) (BuilderNavConnector, []BuilderNavLink, []PieceCell, error) {
	var conn BuilderNavConnector
	gate, dx, dy, k, err := c.ladderGeometry(l, v)
	if err != nil {
		return conn, nil, nil, err
	}
	a := k.Access
	foot, top := v.Nodes[0], v.Nodes[1]
	cellAt := func(steps int, z int) BuilderPoint { // the centre of the cell `steps` outward of the gate cell
		return BuilderPoint{X: gate.X + steps*dx*500, Y: gate.Y + steps*dy*500, Z: z}
	}
	direction := map[[2]int]string{{-1, 0}: "east", {1, 0}: "west", {0, -1}: "south", {0, 1}: "north"}[[2]int{dx, dy}] // the way from the foot to the head is against the outward one
	height := top.Z - foot.Z
	base := n.NavDepth
	n.NavDepth += 3 // the two nodes and a spare row, as a stair's
	conn = BuilderNavConnector{ID: v.ID, Kind: "ladder", BottomMM: foot.Z, TopMM: top.Z, Direction: direction, RungOffsetMM: a.ClimbLine, RungAxisMM: a.RungAxis, EntryRunMM: BuilderLadderEntryRunMM}
	climb := cellAt(1, top.Z-BuilderLadderStepAcrossMM)
	gateNode := cellAt(0, top.Z)
	conn.Nodes = []BuilderNavNode{
		{Nav: PieceCell{X: climb.X / 500, Y: base}, Plan: PieceCell{X: climb.X / 500, Y: climb.Y / 500}, Height: climb.Z},
		{Nav: PieceCell{X: gateNode.X / 500, Y: base + 1}, Plan: PieceCell{X: gateNode.X / 500, Y: gateNode.Y / 500}, Height: gateNode.Z},
	}
	if height <= 0 {
		return conn, nil, nil, builderFail(l, "access-height", v.ID, "", foot, "a ladder climbs up from its foot")
	}
	landing := cellAt(2, foot.Z)
	head := cellAt(-1, top.Z)
	atLanding, ok1 := n.NavAt(landing)
	atHead, ok2 := n.NavAt(head)
	atClimbCell, ok3 := n.NavAt(cellAt(1, foot.Z))
	atGateCell, ok4 := n.NavAt(cellAt(0, top.Z))
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return conn, nil, nil, builderFail(l, "access-landing", v.ID, "", foot, "the ladder's landing, climbing cell, gate cell and head cell must lie on floors of its two heights")
	}
	links := []BuilderNavLink{{A: atLanding, B: conn.Nodes[0].Nav}, {A: conn.Nodes[1].Nav, B: atHead}}
	shut := []PieceCell{atClimbCell, atGateCell}
	if a.Caged {
		// a cage is wider than the cell: its hoops and bars stand over the cells on both sides of the climbing cell and of the landing cell (the picture
		// check finds them in the middle of those cells), so a body does not walk there either
		for _, row := range []int{1, 2} { // the climbing row and the landing row: the cage reaches 950 mm out from the wall plane
			for _, side := range []int{-1, 1} {
				at := cellAt(row, foot.Z)
				at.X += side * builderAbs(dy) * 500
				at.Y += side * builderAbs(dx) * 500
				if beside, ok := n.NavAt(at); ok {
					shut = append(shut, beside)
				}
			}
		}
	}
	return conn, links, shut, nil
}
