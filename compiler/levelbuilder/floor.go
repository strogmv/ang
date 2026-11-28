package levelbuilder

import (
	"fmt"
	"slices"
)

// The floor is whole at its seams, on the actual triangles: every walkable cell (outside the solid bodies that stand on it)
// is the union of the upward opaque faces at its height, so any slit of 1 mm or more between two tiles, two models or a tile
// and a model is found exactly, wherever it lies (not only at sample points). The union is scanned line by line: between two
// neighbouring critical lines (a vertex, a crossing of two edges, a cell side or a solid's side) the order of the triangles'
// edges does not change, so three lines per band (both ends, just inside, and the middle) see every gap of that band.
//
// A steel grating is porous by design: there an opening is accepted while a load bar lies within half the surface's declared
// aperture, along x or along y (the same rule as builderGratingSupport), now for every point of every opening.

// builderFloorBevel is how far below the walking height an upward face still counts as floor: the 3 mm chamfer at a tile's
// edge (two chamfers meet in a shallow V at the seam), never a slit to what lies below.
const builderFloorBevel = 5

// builderFloorSlit is the narrowest opening counted as a gap.
const builderFloorSlit = 1.0 // mm

type builderSpan struct{ a, b float64 }

type builderFlatTri [3][2]float64

// FloorSeamGaps lists, for diagnostics, up to limit cells whose actual floor faces leave a gap (one place per cell).
func (c BuilderCatalog) FloorSeamGaps(l BuilderLayout, limit int) []string {
	g, err := c.geometry(l)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, s := range l.Surfaces {
		if !s.Walkable {
			continue
		}
		for cy := s.Rect.Y; cy < s.Rect.Y+s.Rect.H && len(out) < limit; cy++ {
			for cx := s.Rect.X; cx < s.Rect.X+s.Rect.W && len(out) < limit; cx++ {
				if at, ok := builderFloorCellGap(l, g, s, cx, cy); !ok {
					out = append(out, fmt.Sprintf("%s cell %d,%d: gap at %d,%d z %d", s.ID, cx, cy, at.X, at.Y, at.Z))
				}
			}
		}
	}
	return out
}

func builderCheckFloorSeams(l BuilderLayout, g builderGeometry) error {
	for _, s := range l.Surfaces {
		if !s.Walkable {
			continue
		}
		for cy := s.Rect.Y; cy < s.Rect.Y+s.Rect.H; cy++ {
			for cx := s.Rect.X; cx < s.Rect.X+s.Rect.W; cx++ {
				if at, ok := builderFloorCellGap(l, g, s, cx, cy); !ok {
					return builderFail(l, "floor-hole", s.ID, "floor seam", at, fmt.Sprintf("a slit of %g mm or more in the actual floor faces at the walking height", builderFloorSlit))
				}
			}
		}
	}
	return nil
}

// builderFloorTris: the upward opaque faces of the cell's triangles that lie within the walking band of height h.
func builderFloorTris(g builderGeometry, cx, cy, h int) []builderFlatTri {
	var out []builderFlatTri
	for _, n := range g.Cells[[2]int{cx, cy}] {
		t := g.Tri[n]
		if !t.Opaque || builderCross2(t.P[1].X-t.P[0].X, t.P[1].Y-t.P[0].Y, t.P[2].X-t.P[0].X, t.P[2].Y-t.P[0].Y) <= 0 {
			continue
		}
		in := true
		for _, p := range t.P {
			in = in && p.Z <= h+1 && p.Z >= h-builderFloorBevel
		}
		if in {
			out = append(out, builderFlatTri{{float64(t.P[0].X), float64(t.P[0].Y)}, {float64(t.P[1].X), float64(t.P[1].Y)}, {float64(t.P[2].X), float64(t.P[2].Y)}})
		}
	}
	return out
}

// builderFloorSolids: the footprints of the solid bodies that stand on the floor of height h (as builderUnderSolid).
func builderFloorSolids(l BuilderLayout, h int, x0, y0, x1, y1 float64) [][4]float64 {
	var out [][4]float64
	for _, b := range l.Bodies {
		if !b.Solid || b.Kind == "floor" || b.Kind == "foundation" || b.Box.Min.Z > h+300 || b.Box.Max.Z <= h+300 {
			continue
		}
		bx0, by0, bx1, by1 := float64(b.Box.Min.X), float64(b.Box.Min.Y), float64(b.Box.Max.X), float64(b.Box.Max.Y)
		if bx1 <= x0 || bx0 >= x1 || by1 <= y0 || by0 >= y1 {
			continue
		}
		out = append(out, [4]float64{max(bx0, x0), max(by0, y0), min(bx1, x1), min(by1, y1)})
	}
	return out
}

// builderFloorCellGap scans one 500 mm cell; on a gap it returns its place.
func builderFloorCellGap(l BuilderLayout, g builderGeometry, s BuilderSurface, cx, cy int) (BuilderPoint, bool) {
	x0, y0 := float64(cx*500), float64(cy*500)
	x1, y1 := x0+500, y0+500
	solids := builderFloorSolids(l, s.Height, x0, y0, x1, y1)
	for _, r := range solids {
		if r[0] <= x0 && r[1] <= y0 && r[2] >= x1 && r[3] >= y1 {
			return BuilderPoint{}, true // a wall foot, a mast: no one stands here
		}
	}
	tris := builderFloorTris(g, cx, cy, s.Height)
	// quick accept: one face covers the whole cell
	for _, t := range tris {
		if builderFlatInside(t, x0, y0) && builderFlatInside(t, x1, y0) && builderFlatInside(t, x0, y1) && builderFlatInside(t, x1, y1) {
			return BuilderPoint{}, true
		}
	}
	lines := []float64{y0, y1}
	for _, r := range solids {
		lines = append(lines, r[1], r[3])
	}
	var edges [][2][2]float64
	for _, t := range tris {
		for i := range 3 {
			p, q := t[i], t[(i+1)%3]
			edges = append(edges, [2][2]float64{p, q})
			lines = append(lines, p[1])
			for _, x := range []float64{x0, x1} {
				if (p[0]-x)*(q[0]-x) < 0 {
					lines = append(lines, p[1]+(q[1]-p[1])*float64(x-p[0])/float64(q[0]-p[0]))
				}
			}
		}
	}
	for i, e := range edges {
		for _, f := range edges[i+1:] {
			if y, ok := builderSegmentsCross(e, f); ok {
				lines = append(lines, y)
			}
		}
	}
	slices.Sort(lines)
	lines = slices.Compact(lines)
	// a point is a gap when the opening around it reaches `reach` on both sides along x and along y: half the slit on a
	// solid floor, half the declared aperture on a grating (a load bar within that distance carries the foot)
	reach := builderFloorSlit / 2
	if s.MaxAperture > 0 {
		reach = float64(s.MaxAperture) / 2
	}
	left, right := float64(s.Rect.X*500), float64((s.Rect.X+s.Rect.W)*500)
	for i := 1; i < len(lines); i++ {
		lo, hi := max(lines[i-1], y0), min(lines[i], y1)
		if hi-lo <= 1e-9 {
			continue
		}
		eps := min(0.01, (hi-lo)/4)
		for _, y := range []float64{lo + eps, (lo + hi) / 2, hi - eps} {
			for _, gap := range builderUncovered(tris, solids, y, x0, x1, 0) {
				a, b := gap.a, gap.b
				// an opening at the cell's side goes on in the neighbouring cell of the same surface
				for at := x0; a <= at+1e-9 && at > left; at -= 500 {
					next := builderUncovered(builderFloorTris(g, builderFloorDiv(int(at)-1, 500), cy, s.Height), builderFloorSolids(l, s.Height, at-500, y0, at, y1), y, at-500, at, 0)
					if len(next) == 0 || next[len(next)-1].b < at-1e-9 {
						break
					}
					a = next[len(next)-1].a
				}
				for at := x1; b >= at-1e-9 && at < right; at += 500 {
					next := builderUncovered(builderFloorTris(g, builderFloorDiv(int(at), 500), cy, s.Height), builderFloorSolids(l, s.Height, at, y0, at+500, y1), y, at, at+500, 0)
					if len(next) == 0 || next[0].a > at+1e-9 {
						break
					}
					b = next[0].b
				}
				if b-a < 2*reach-1e-9 {
					continue
				}
				// the points of this cell farther than the reach from cover along x must find cover along y
				from, to := max(a+reach, gap.a), min(b-reach, gap.b)
				for k := 0; from <= to+1e-9; k++ {
					x := min(from+float64(k), to)
					if !builderBarAlongY(l, g, s, x, y, reach) {
						return BuilderPoint{int(x), int(y), s.Height}, false
					}
					if x >= to {
						break
					}
				}
			}
		}
	}
	return BuilderPoint{}, true
}

// builderUncovered returns the stretches of [x0,x1] on the line y (along x; along y when vertical is set, with x and y
// swapped in the faces) that neither a face nor a solid's footprint covers.
func builderUncovered(tris []builderFlatTri, solids [][4]float64, y, x0, x1 float64, axis int) []builderSpan {
	u, v := axis, 1-axis // u: the scan coordinate's index in a point, v: the line's
	var spans []builderSpan
	for _, t := range tris {
		lo, hi, n := 0.0, 0.0, 0
		for i := range 3 {
			p, q := t[i], t[(i+1)%3]
			if p[v] == q[v] || (p[v]-y)*(q[v]-y) > 0 {
				continue
			}
			x := p[u] + (q[u]-p[u])*float64(y-p[v])/float64(q[v]-p[v])
			if n == 0 {
				lo, hi = x, x
			} else {
				lo, hi = min(lo, x), max(hi, x)
			}
			n++
		}
		if n >= 2 && hi > x0 && lo < x1 {
			spans = append(spans, builderSpan{max(lo, x0), min(hi, x1)})
		}
	}
	for _, r := range solids {
		a, b, c, d := r[u], r[v], r[2+u], r[2+v]
		if b <= y && y <= d && c > x0 && a < x1 {
			spans = append(spans, builderSpan{max(a, x0), min(c, x1)})
		}
	}
	slices.SortFunc(spans, func(a, b builderSpan) int {
		switch {
		case a.a < b.a:
			return -1
		case a.a > b.a:
			return 1
		}
		return 0
	})
	var out []builderSpan
	covered := x0
	for _, s := range spans {
		if s.a > covered {
			out = append(out, builderSpan{covered, s.a})
		}
		covered = max(covered, s.b)
	}
	if covered < x1 {
		out = append(out, builderSpan{covered, x1})
	}
	return out
}

// builderBarAlongY: on the vertical line x, a face (or a solid) covers the floor within the reach of y, above or below.
func builderBarAlongY(l BuilderLayout, g builderGeometry, s BuilderSurface, x, y, reach float64) bool {
	var tris []builderFlatTri
	cx := builderFloorDiv(int(x), 500)
	for cy := builderFloorDiv(int(y-reach)-1, 500); cy <= builderFloorDiv(int(y+reach)+1, 500); cy++ {
		tris = append(tris, builderFloorTris(g, cx, cy, s.Height)...)
	}
	solids := builderFloorSolids(l, s.Height, x-1, y-reach-1, x+1, y+reach+1)
	gaps := builderUncovered(tris, solids, x, y-reach, y+reach, 1)
	for _, gap := range gaps {
		if gap.a <= y && y <= gap.b {
			// the point lies in an opening along y: cover must close it on one side within the reach
			return gap.a > y-reach+1e-9 || gap.b < y+reach-1e-9
		}
	}
	return true
}

func builderFlatInside(t builderFlatTri, x, y float64) bool {
	side := func(a, b [2]float64) float64 { return float64((b[0]-a[0])*(y-a[1])) - float64((b[1]-a[1])*(x-a[0])) }
	d0, d1, d2 := side(t[0], t[1]), side(t[1], t[2]), side(t[2], t[0])
	return d0 >= 0 && d1 >= 0 && d2 >= 0 || d0 <= 0 && d1 <= 0 && d2 <= 0
}

// builderSegmentsCross: the y of the proper crossing of two segments.
func builderSegmentsCross(e, f [2][2]float64) (float64, bool) {
	r := [2]float64{e[1][0] - e[0][0], e[1][1] - e[0][1]}
	q := [2]float64{f[1][0] - f[0][0], f[1][1] - f[0][1]}
	den := float64(r[0]*q[1]) - float64(r[1]*q[0])
	if den == 0 {
		return 0, false
	}
	w := [2]float64{f[0][0] - e[0][0], f[0][1] - e[0][1]}
	t := (float64(w[0]*q[1]) - float64(w[1]*q[0])) / den
	u := (float64(w[0]*r[1]) - float64(w[1]*r[0])) / den
	if t <= 0 || t >= 1 || u <= 0 || u >= 1 {
		return 0, false
	}
	return e[0][1] + float64(t*r[1]), true
}
