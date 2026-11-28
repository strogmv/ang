package levelbuilder

import (
	"fmt"
	"image"
	"image/color"
	"strings"
)

// Fixed camera basis, rounded once from the game's 35° pitch / 37° yaw.
// The raster uses integer barycentric depth and a top-left edge convention.
// It consumes evaluated triangles, including the shortened wall and its cap.
type BuilderFrame struct {
	Width  int          `json:"width"`
	Height int          `json:"height"`
	Focus  BuilderPoint `json:"focus"`
	Zoom   int          `json:"zoom_mm"`
	Depth  []int        `json:"-"`
	IDs    []int        `json:"-"`
	Names  []string     `json:"names"`
}
type builderScreenPoint struct{ X, Y, Z int }

func builderProject(p, focus BuilderPoint, w, h, zoom int) builderScreenPoint {
	p = builderSub(p, focus)
	x := (int64(p.X)*798636 - int64(p.Y)*601815) / 1000000
	back := (int64(p.X)*601815 + int64(p.Y)*798636) / 1000000
	y := (int64(p.Z)*819152 - back*573576) / 1000000
	z := (back*819152 + int64(p.Z)*573576) / 1000000
	return builderScreenPoint{w*128 + int(x*int64(h)*256/int64(zoom)), h*128 - int(y*int64(h)*256/int64(zoom)), int(z)}
}
func builderEdgeFn(a, b builderScreenPoint, x, y int) int64 {
	return int64(b.X-a.X)*int64(y-a.Y) - int64(b.Y-a.Y)*int64(x-a.X)
}

// Render draws the actual triangles as the game shows them with the hero's
// feet at focus: walls on the camera side of the hero are cut to the stub.
func (c BuilderCatalog) Render(l BuilderLayout, focus BuilderPoint, zoom, w, h int) (BuilderFrame, error) {
	g, err := c.geometry(l)
	if err != nil {
		return BuilderFrame{}, err
	}
	return builderRender(c.cutGeometry(l, g, focus), builderAdd(focus, BuilderPoint{Z: 900}), zoom, w, h), nil
}

// cutBodies models the client's camera cutaway for a hero standing at focus:
// a wall with a part of its footprint nearer the fixed camera than the hero,
// within reach, is drawn only up to the stub over the hero's floor.
func (c BuilderCatalog) cutBodies(l BuilderLayout, focus BuilderPoint) map[string]BuilderBody {
	cut := map[string]BuilderBody{}
	if c.CutawayStub <= 0 {
		return cut
	}
	top := focus.Z + c.CutawayStub
	for _, b := range l.Bodies {
		if b.Kind != "wall" || b.Box.Max.Z <= top {
			continue
		}
		// nearest point of the footprint to the hero, and its farthest reach toward the camera
		nx, ny := min(max(focus.X, b.Box.Min.X), b.Box.Max.X), min(max(focus.Y, b.Box.Min.Y), b.Box.Max.Y)
		if builderAbs(nx-focus.X)+builderAbs(ny-focus.Y) > c.CutawayReach {
			continue
		}
		// camera plan direction (0.602, 0.799): the far corner toward the camera
		front := int64(b.Box.Max.X-focus.X)*602 + int64(b.Box.Max.Y-focus.Y)*799
		if front <= 100*1000 {
			continue
		}
		b.Box.Max.Z = max(top, b.Box.Min.Z) // a wall wholly above the cut goes away
		cut[b.ID] = b
	}
	return cut
}
func (c BuilderCatalog) cutGeometry(l BuilderLayout, g builderGeometry, focus BuilderPoint) builderGeometry {
	cut := c.cutBodies(l, focus)
	if len(cut) == 0 {
		return g
	}
	out := builderGeometry{}
	for _, t := range g.Tri {
		if _, yes := cut[t.ID]; !yes {
			out.Tri = append(out.Tri, t)
		}
	}
	for _, id := range builderSortedKeys(cut) {
		b := cut[id]
		if b.Box.Max.Z <= b.Box.Min.Z {
			continue
		}
		mesh := builderMeshBox(b.Box)
		for i := 0; i < len(mesh.Indices); i += 3 {
			t := builderTriangle{ID: b.ID, Block: b.Block, Opaque: true}
			for j := range 3 {
				t.P[j] = mesh.Vertices[mesh.Indices[i+j]]
			}
			out.Tri = append(out.Tri, t)
		}
	}
	return out
}
func builderRender(g builderGeometry, focus BuilderPoint, zoom, w, h int) BuilderFrame {
	f := BuilderFrame{Width: w, Height: h, Focus: focus, Zoom: zoom, Depth: make([]int, w*h), IDs: make([]int, w*h), Names: []string{"void"}}
	for i := range f.Depth {
		f.Depth[i] = -1 << 30
	}
	ids := map[string]int{}
	for _, t := range g.Tri {
		if !t.Opaque {
			continue
		}
		id, ok := ids[t.ID]
		if !ok {
			id = len(f.Names)
			ids[t.ID] = id
			f.Names = append(f.Names, t.ID)
		}
		p := [3]builderScreenPoint{}
		for i := range 3 {
			p[i] = builderProject(t.P[i], focus, w, h, zoom)
		}
		area := builderEdgeFn(p[0], p[1], p[2].X, p[2].Y)
		if area == 0 {
			continue
		}
		if area < 0 {
			p[1], p[2] = p[2], p[1]
			area = -area
		}
		x0 := max(0, min(p[0].X, p[1].X, p[2].X)/256)
		x1 := min(w-1, max(p[0].X, p[1].X, p[2].X)/256)
		y0 := max(0, min(p[0].Y, p[1].Y, p[2].Y)/256)
		y1 := min(h-1, max(p[0].Y, p[1].Y, p[2].Y)/256)
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				sx, sy := x*256+128, y*256+128
				a := builderEdgeFn(p[1], p[2], sx, sy)
				b := builderEdgeFn(p[2], p[0], sx, sy)
				d := area - a - b
				if a < 0 || b < 0 || d < 0 {
					continue
				}
				z := int((a*int64(p[0].Z) + b*int64(p[1].Z) + d*int64(p[2].Z)) / area)
				i := y*w + x
				if z > f.Depth[i] {
					f.Depth[i] = z
					f.IDs[i] = id
				}
			}
		}
	}
	return f
}

// builderSeeDepth is how far behind a declared wall or floor plane the nearest
// drawn surface may lie (wall thickness and the grid tolerance) before the
// pixel counts as a see-through.
const builderSeeDepth = 600

// checkCamera is independent of the pieces' own data: the envelope it expects
// is derived from the expanded walkable cells (a floor under every solid walk
// surface, a wall stub on every boundary edge that is not an opening). From the
// fixed game camera, at the widest zoom, every pixel of that envelope must show
// something solid at least as near; fog, void or the far side behind it fails.
func (c BuilderCatalog) checkCamera(l BuilderLayout, g builderGeometry) error {
	edges, err := c.boundaryEdges(l)
	if err != nil {
		return err
	}
	type focusPoint struct {
		at   BuilderPoint
		name string
	}
	var focuses []focusPoint
	add := func(p BuilderPoint, name string) {
		for _, f := range focuses {
			if f.at.Z == p.Z && builderAbs(f.at.X-p.X)+builderAbs(f.at.Y-p.Y) < 4000 {
				return
			}
		}
		focuses = append(focuses, focusPoint{p, name})
	}
	for _, u := range l.Uses {
		if u.Role == "story_reserve" || u.Role == "secret" {
			add(u.Approach, u.ID)
			continue
		}
		for _, zoom := range []int{9000, 12000, 16000} {
			p := builderProject(u.At, builderAdd(u.Approach, BuilderPoint{Z: 900}), 320, 200, zoom)
			if p.X < 0 || p.Y < 0 || p.X >= 320*256 || p.Y >= 200*256 {
				return builderFail(l, "camera-frame", u.ID, u.Block, u.At, fmt.Sprintf("outside approach view at %dmm", zoom))
			}
		}
		// Readability: with the hero at the approach and the cutaway applied,
		// nothing but the object itself stands between it and the camera.
		seen := c.cutGeometry(l, g, u.Approach)
		if id, distance, yes := builderCameraOccluder(seen, u.At); yes && distance > 2 && !strings.HasPrefix(id, u.ID) && !(u.Target != "" && strings.HasPrefix(id, u.Target)) {
			return builderFail(l, "camera-readability", u.ID, id, u.At, "an actual nearer mesh hides the interaction from the fixed game camera")
		}
		add(u.Approach, u.ID)
	}
	for _, s := range l.Surfaces {
		if !s.Walkable {
			continue
		}
		// a focus every 8 m over each walk surface
		for y := s.Rect.Y*500 + 250; y < (s.Rect.Y+s.Rect.H)*500; y += 8000 {
			for x := s.Rect.X*500 + 250; x < (s.Rect.X+s.Rect.W)*500; x += 8000 {
				add(BuilderPoint{x, y, s.Height}, s.ID)
			}
		}
	}
	const w, h, zoom = 640, 400, 16000
	for _, f := range focuses {
		eye := builderAdd(f.at, BuilderPoint{Z: 900})
		envelope := builderGeometry{}
		quad := func(id string, p [4]BuilderPoint) {
			envelope.Tri = append(envelope.Tri, builderTriangle{ID: id, Opaque: true, P: [3]BuilderPoint{p[0], p[1], p[2]}}, builderTriangle{ID: id, Opaque: true, P: [3]BuilderPoint{p[0], p[2], p[3]}})
		}
		for _, s := range l.Surfaces {
			if !s.Walkable || s.MaxAperture > 0 || builderAbs(s.Height-f.at.Z) > 400 {
				continue
			}
			x0, y0, x1, y1 := s.Rect.X*500, s.Rect.Y*500, (s.Rect.X+s.Rect.W)*500, (s.Rect.Y+s.Rect.H)*500
			quad("floor "+s.ID, [4]BuilderPoint{{x0, y0, s.Height}, {x1, y0, s.Height}, {x1, y1, s.Height}, {x0, y1, s.Height}})
		}
		for _, e := range edges {
			if e.Kind != "wall" || builderAbs(e.At.Z-f.at.Z) > 400 {
				continue
			}
			top := e.At.Z + min(e.Height, c.CutawayStub)
			// The wall stands up to its thickness off the cell edge, so a cell
			// edge is expected only over its middle; exact slits at the ends
			// are the wall-gap check's job (1 mm), this one looks for holes.
			a, b := e.At, e.At
			if e.Normal.X != 0 {
				a.Y, b.Y = e.At.Y-builderSeeEdge, e.At.Y+builderSeeEdge
			} else {
				a.X, b.X = e.At.X-builderSeeEdge, e.At.X+builderSeeEdge
			}
			quad(fmt.Sprintf("wall %s at (%d,%d,%d)", e.Surface, e.At.X, e.At.Y, e.At.Z), [4]BuilderPoint{a, b, {b.X, b.Y, top}, {a.X, a.Y, top}})
		}
		actual := builderRender(c.cutGeometry(l, g, f.at), eye, zoom, w, h)
		expected := builderRender(envelope, eye, zoom, w, h)
		for i, id := range expected.IDs {
			if id == 0 {
				continue
			}
			ok := false
			for dy := -1; dy <= 1 && !ok; dy++ {
				for dx := -1; dx <= 1 && !ok; dx++ {
					x, y := i%w+dx, i/w+dy
					if x < 0 || y < 0 || x >= w || y >= h {
						continue
					}
					j := y*w + x
					ok = actual.IDs[j] != 0 && actual.Depth[j]+builderSeeDepth >= expected.Depth[i]
				}
			}
			if !ok {
				behind := "void"
				if actual.IDs[i] != 0 {
					behind = fmt.Sprintf("%s %d mm behind", actual.Names[actual.IDs[i]], expected.Depth[i]-actual.Depth[i])
				}
				return builderFail(l, "camera-see-through", expected.Names[id], behind, f.at, fmt.Sprintf("the game camera sees past a solid boundary: pixel %d,%d of %dx%d, frame %d mm, hero at %s", i%w, i/w, w, h, zoom, f.name))
			}
		}
	}
	return nil
}

// builderSeeEdge is the half-length of a cell edge the camera check expects.
const builderSeeEdge = 150

func builderCameraOccluder(g builderGeometry, p BuilderPoint) (string, int, bool) {
	dir := [3]float64{.49299, .654204, .573576}
	origin := [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
	best := 1e30
	id := ""
	cross := func(a, b [3]float64) [3]float64 {
		// explicit conversions: Go may fuse a product with a sum on some CPUs (FMA) unless each product is converted first
		return [3]float64{float64(a[1]*b[2]) - float64(a[2]*b[1]), float64(a[2]*b[0]) - float64(a[0]*b[2]), float64(a[0]*b[1]) - float64(a[1]*b[0])}
	}
	dot := func(a, b [3]float64) float64 { return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2]) }
	for _, t := range g.Tri {
		if !t.Opaque {
			continue
		}
		a, b, d := t.P[0], t.P[1], t.P[2]
		e1 := [3]float64{float64(b.X - a.X), float64(b.Y - a.Y), float64(b.Z - a.Z)}
		e2 := [3]float64{float64(d.X - a.X), float64(d.Y - a.Y), float64(d.Z - a.Z)}
		q := cross(dir, e2)
		det := dot(e1, q)
		if det > -1e-9 && det < 1e-9 {
			continue
		}
		v := [3]float64{origin[0] - float64(a.X), origin[1] - float64(a.Y), origin[2] - float64(a.Z)}
		u := dot(v, q) / det
		if u < 0 || u > 1 {
			continue
		}
		r := cross(v, e1)
		w := dot(dir, r) / det
		if w < 0 || u+w > 1 {
			continue
		}
		distance := dot(e2, r) / det
		if distance > 1 && distance < best {
			best = distance
			id = t.ID
		}
	}
	return id, int(best), id != ""
}

// Image shows the frame for people: one flat colour per drawn object, darker
// with distance, the void in near black. It is a diagnostic picture of exactly
// what the camera check sees, not the game's shading.
func (f BuilderFrame) Image() *image.NRGBA {
	im := image.NewNRGBA(image.Rect(0, 0, f.Width, f.Height))
	lo, hi := 1<<30, -1<<30
	for i, id := range f.IDs {
		if id != 0 {
			lo, hi = min(lo, f.Depth[i]), max(hi, f.Depth[i])
		}
	}
	for i, id := range f.IDs {
		c := color.NRGBA{19, 23, 29, 255}
		if id > 0 {
			n := uint32(id) * 2654435761
			shade := 255
			if hi > lo {
				shade = 110 + 145*(f.Depth[i]-lo)/(hi-lo)
			}
			c = color.NRGBA{uint8((70 + int(n%150)) * shade / 255), uint8((70 + int((n>>8)%150)) * shade / 255), uint8((70 + int((n>>16)%150)) * shade / 255), 255}
		}
		im.SetNRGBA(i%f.Width, i/f.Width, c)
	}
	return im
}
