package levelbuilder

import "strings"

// builderCore is the half-size of the middle of a navigation cell that must be
// empty in the picture when the server lets a body stand there, and the band
// of a standing body over the floor that is tested (above the toe plates and
// kerbs a foot steps over, below the head).
const (
	builderCore       = 125
	builderCoreBottom = 300
	builderCoreTop    = 1700
)

// checkPicture compares what the client draws with what the server blocks, in
// both directions and on the expanded data: a body the server blocks that has
// no drawn triangle is an invisible wall; a drawn solid standing in the middle
// of a cell the server lets a body stand in is a walk-through wall.
func (c BuilderCatalog) checkPicture(l BuilderLayout, g builderGeometry, n builderNav) error {
	stateful := []BuilderBox{}
	for _, b := range l.Bodies {
		if b.State != "" {
			stateful = append(stateful, b.Box)
		}
	}
	for _, b := range l.Bodies {
		if !b.Solid || b.State != "" {
			continue
		}
		drawn := false
		for y := builderFloorDiv(b.Box.Min.Y, 500); y <= builderFloorDiv(b.Box.Max.Y, 500) && !drawn; y++ {
			for x := builderFloorDiv(b.Box.Min.X, 500); x <= builderFloorDiv(b.Box.Max.X, 500) && !drawn; x++ {
				for _, i := range g.Cells[[2]int{x, y}] {
					t := g.Tri[i]
					if !t.Opaque {
						continue
					}
					lo, hi := builderTriBounds(t.P)
					if builderOverlap3(BuilderBox{lo, hi}, BuilderBox{builderAdd(b.Box.Min, BuilderPoint{-250, -250, -250}), builderAdd(b.Box.Max, BuilderPoint{250, 250, 250})}) {
						drawn = true
						break
					}
				}
			}
		}
		if !drawn {
			return builderFail(l, "invisible-wall", b.ID, b.Block, b.Box.Min, "the server blocks this volume but nothing is drawn within a grid cell of it")
		}
		// a volume the picture draws with a model (not a wall, which the client draws from this very box) must be drawn over
		// most of its footprint, not touched by one small mesh in a corner
		if b.Kind == "wall" || b.Kind == "ready_volume" || b.Kind == "foundation" || b.Kind == "floor" {
			continue
		}
		total, covered := 0, 0
		for sy := builderFloorDiv(b.Box.Min.Y, 250); sy*250 < b.Box.Max.Y; sy++ {
			for sx := builderFloorDiv(b.Box.Min.X, 250); sx*250 < b.Box.Max.X; sx++ {
				total++
				hit := false
				for _, i := range g.Cells[[2]int{builderFloorDiv(sx*250, 500), builderFloorDiv(sy*250, 500)}] {
					t := g.Tri[i]
					if !t.Opaque {
						continue
					}
					cx, cy, cz := (t.P[0].X+t.P[1].X+t.P[2].X)/3, (t.P[0].Y+t.P[1].Y+t.P[2].Y)/3, (t.P[0].Z+t.P[1].Z+t.P[2].Z)/3
					if cx >= sx*250 && cx < sx*250+250 && cy >= sy*250 && cy < sy*250+250 && cz >= b.Box.Min.Z-250 && cz <= b.Box.Max.Z+250 {
						hit = true
						break
					}
				}
				if hit {
					covered++
				}
			}
		}
		if total > 0 && covered*100 < total*40 {
			return builderFail(l, "invisible-wall", b.ID, b.Block, b.Box.Min, "the server blocks this volume but less than 40% of its footprint is drawn")
		}
	}
	for _, p := range n.Points {
		core := BuilderBox{Min: BuilderPoint{p.X - builderCore, p.Y - builderCore, p.Z + builderCoreBottom}, Max: BuilderPoint{p.X + builderCore, p.Y + builderCore, p.Z + builderCoreTop}}
		moving := false
		for _, s := range stateful {
			moving = moving || builderOverlap3(core, s)
		}
		if moving {
			continue // a door or gate leaf: its closed state is checked by the lock rules
		}
		for _, i := range g.Cells[[2]int{builderFloorDiv(p.X, 500), builderFloorDiv(p.Y, 500)}] {
			t := g.Tri[i]
			if !t.Opaque || !builderTriangleBox(t.P, core) {
				continue
			}
			return builderFail(l, "walk-through", strings.SplitN(t.ID, "/", 2)[0], "server navigation", p, "a drawn solid stands in the middle of a cell the server lets a body stand in")
		}
	}
	return nil
}

// builderTriangleBox is the exact separating-axis test of a triangle against
// an axis-aligned box, in integers (coordinates are doubled around the centre).
func builderTriangleBox(t [3]BuilderPoint, b BuilderBox) bool {
	cx, cy, cz := int64(b.Min.X+b.Max.X), int64(b.Min.Y+b.Max.Y), int64(b.Min.Z+b.Max.Z)
	h := [3]int64{int64(b.Max.X - b.Min.X), int64(b.Max.Y - b.Min.Y), int64(b.Max.Z - b.Min.Z)}
	var v [3][3]int64
	for i, p := range t {
		v[i] = [3]int64{2*int64(p.X) - cx, 2*int64(p.Y) - cy, 2*int64(p.Z) - cz}
	}
	for a := range 3 {
		lo, hi := min(v[0][a], v[1][a], v[2][a]), max(v[0][a], v[1][a], v[2][a])
		if lo > h[a] || hi < -h[a] {
			return false
		}
	}
	e := [3][3]int64{}
	for i := range 3 {
		for a := range 3 {
			e[i][a] = v[(i+1)%3][a] - v[i][a]
		}
	}
	abs := func(x int64) int64 {
		if x < 0 {
			return -x
		}
		return x
	}
	// the nine edge cross axes
	for i := range 3 {
		for a := range 3 {
			b1, b2 := (a+1)%3, (a+2)%3
			// axis = unit(a) x e[i] = (0, -e[b2], e[b1]) in (a, b1, b2)
			p0 := -e[i][b2]*v[0][b1] + e[i][b1]*v[0][b2]
			p1 := -e[i][b2]*v[1][b1] + e[i][b1]*v[1][b2]
			p2 := -e[i][b2]*v[2][b1] + e[i][b1]*v[2][b2]
			r := h[b1]*abs(e[i][b2]) + h[b2]*abs(e[i][b1])
			if min(p0, p1, p2) > r || max(p0, p1, p2) < -r {
				return false
			}
		}
	}
	// the triangle's plane
	nx := e[0][1]*e[1][2] - e[0][2]*e[1][1]
	ny := e[0][2]*e[1][0] - e[0][0]*e[1][2]
	nz := e[0][0]*e[1][1] - e[0][1]*e[1][0]
	d := nx*v[0][0] + ny*v[0][1] + nz*v[0][2]
	r := h[0]*abs(nx) + h[1]*abs(ny) + h[2]*abs(nz)
	return abs(d) <= r
}
