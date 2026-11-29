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
}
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
	for _, v := range l.Vertical {
		if v.Kind == "platform" || builderIsAccess(v.Kind) { // no connector of the server navigation yet: a ladder or a spiral is a quiet link of the builder graph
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
			if !builderBodyFree(l, BuilderPoint{p.Plan.X*500 + 250, p.Plan.Y*500 + 250, p.Height}, c.BodyRadius, c.BodyHeight, closed) {
				glyph = '#'
			}
			rows[p.Nav.Y][p.Nav.X] = glyph
		}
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
