package levelbuilder

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type builderTriangle struct {
	P      [3]BuilderPoint
	ID     string
	Block  string
	Opaque bool
}
type builderGeometry struct {
	Tri   []builderTriangle
	Cells map[[2]int][]int
}
type BuilderFloorContact struct {
	Object string `json:"object"`
	Height int    `json:"height_mm"`
}

func (c BuilderCatalog) ProbeFloor(l BuilderLayout, p BuilderPoint) []BuilderFloorContact {
	g, err := c.geometry(l)
	if err != nil {
		return nil
	}
	var out []BuilderFloorContact
	seen := map[BuilderFloorContact]bool{}
	for _, i := range g.Cells[[2]int{p.X / 500, p.Y / 500}] {
		t := g.Tri[i]
		if h, ok := builderTriangleHeight(t.P, p.X, p.Y); ok {
			v := BuilderFloorContact{t.ID, h}
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	slices.SortFunc(out, func(a, b BuilderFloorContact) int { return a.Height - b.Height })
	return out
}

func (c BuilderCatalog) geometry(l BuilderLayout) (builderGeometry, error) {
	g := builderGeometry{Cells: map[[2]int][]int{}}
	appendMesh := func(m BuilderMesh, id, block string, at BuilderPoint, rot int) {
		for i := 0; i < len(m.Indices); i += 3 {
			t := builderTriangle{ID: id, Block: block, Opaque: m.Opaque}
			for j := range 3 {
				t.P[j] = builderAdd(at, builderRot(m.Vertices[m.Indices[i+j]], rot))
			}
			n := len(g.Tri)
			g.Tri = append(g.Tri, t)
			a, b := builderTriBounds(t.P)
			for y := builderFloorDiv(a.Y, 500); y <= builderFloorDiv(b.Y, 500); y++ {
				for x := builderFloorDiv(a.X, 500); x <= builderFloorDiv(b.X, 500); x++ {
					g.Cells[[2]int{x, y}] = append(g.Cells[[2]int{x, y}], n)
				}
			}
		}
	}
	for _, b := range l.Bodies {
		if b.Kind == "cargo" || b.Kind == "piece" || b.Kind == "gate" || b.Kind == "rail" || b.Kind == "ready_volume" || b.Kind == "cavity" || b.Kind == "cavity_run" || b.Kind == "vending" {
			continue
		}
		appendMesh(builderMeshBox(b.Box), b.ID, b.Block, BuilderPoint{}, 0)
	}
	for _, m := range l.Models {
		a, ok := c.Asset(m.Asset)
		if !ok {
			return g, fmt.Errorf("builder model %s: missing asset", m.ID)
		}
		for _, mesh := range a.Meshes {
			hidden := false
			for _, joint := range m.HiddenJoints {
				hidden = hidden || slices.Contains(mesh.Joints, joint)
			}
			if hidden {
				continue
			}
			offset := BuilderPoint{}
			for _, joint := range m.JointOffsets {
				if slices.Contains(mesh.Joints, joint.Joint) {
					offset = builderAdd(offset, joint.Offset)
				}
			}
			appendMesh(mesh, m.ID+"/"+mesh.Name, m.Block, builderAdd(m.At, builderRot(offset, m.Rotation)), m.Rotation)
		}
	}
	return g, nil
}
func builderFloorDiv(n, d int) int {
	q := n / d
	if n < 0 && n%d != 0 {
		q--
	}
	return q
}
func builderTriBounds(p [3]BuilderPoint) (a, b BuilderPoint) {
	a, b = p[0], p[0]
	for _, v := range p[1:] {
		a.X = min(a.X, v.X)
		a.Y = min(a.Y, v.Y)
		a.Z = min(a.Z, v.Z)
		b.X = max(b.X, v.X)
		b.Y = max(b.Y, v.Y)
		b.Z = max(b.Z, v.Z)
	}
	return
}
func builderCross2(ax, ay, bx, by int) int64 { return int64(ax)*int64(by) - int64(ay)*int64(bx) }

// Height of an actual triangle intersected by a vertical ray. Integer barycentric
// arithmetic avoids platform/Go-version dependent accumulation order.
func builderTriangleHeight(t [3]BuilderPoint, x, y int) (int, bool) {
	a, b, d := t[0], t[1], t[2]
	area := builderCross2(b.X-a.X, b.Y-a.Y, d.X-a.X, d.Y-a.Y)
	if area == 0 {
		return 0, false
	}
	u := builderCross2(x-a.X, y-a.Y, d.X-a.X, d.Y-a.Y)
	v := builderCross2(b.X-a.X, b.Y-a.Y, x-a.X, y-a.Y)
	if area < 0 {
		area, u, v = -area, -u, -v
	}
	if u < 0 || v < 0 || u+v > area {
		return 0, false
	}
	z := int64(a.Z)*area + int64(b.Z-a.Z)*u + int64(d.Z-a.Z)*v
	return int(z / area), true
}
func (g builderGeometry) floor(p BuilderPoint, tolerance int) (int, string, bool) {
	best := -1 << 30
	id := ""
	for _, n := range g.Cells[[2]int{builderFloorDiv(p.X, 500), builderFloorDiv(p.Y, 500)}] {
		t := g.Tri[n]
		if !t.Opaque {
			continue
		}
		if builderCross2(t.P[1].X-t.P[0].X, t.P[1].Y-t.P[0].Y, t.P[2].X-t.P[0].X, t.P[2].Y-t.P[0].Y) <= 0 {
			continue
		}
		z, ok := builderTriangleHeight(t.P, p.X, p.Y)
		if ok && z <= p.Z+tolerance && z > best {
			best = z
			id = t.ID
		}
	}
	return best, id, best >= p.Z-tolerance && best <= p.Z+tolerance
}
func builderAbs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}
func builderDistance(a, b BuilderPoint) int {
	return builderAbs(a.X-b.X) + builderAbs(a.Y-b.Y) + builderAbs(a.Z-b.Z)
}
func builderDiskBox(p BuilderPoint, r, h int, b BuilderBox) bool {
	if b.Max.Z <= p.Z+1 || b.Min.Z >= p.Z+h {
		return false
	}
	x0, y0 := builderFloorDiv(b.Min.X, 500)*500, builderFloorDiv(b.Min.Y, 500)*500
	x1, y1 := -builderFloorDiv(-b.Max.X, 500)*500, -builderFloorDiv(-b.Max.Y, 500)*500
	return builderBodyPen(float64(p.X), float64(p.Y), float64(x0), float64(y0), float64(x1), float64(y1), float64(r)) > 0
}
func builderBodyFree(l BuilderLayout, p BuilderPoint, r, h int, closed map[string]bool) bool {
	for _, b := range l.Bodies {
		if !b.Solid || b.State != "" && !closed[b.State] {
			continue
		}
		if builderDiskBox(p, r, h, b.Box) {
			return false
		}
	}
	return true
}

type builderNav struct {
	Points    []BuilderPoint
	Index     map[BuilderPoint]int
	Neighbors [][]int
	Closed    map[string]bool
}

func (c BuilderCatalog) navigation(l BuilderLayout, closed map[string]bool) builderNav {
	return c.navigationFromDecks(l, closed)
}
func (c BuilderCatalog) navigationFromDecks(l BuilderLayout, closed map[string]bool) builderNav {
	n := builderNav{Index: map[BuilderPoint]int{}, Closed: closed}
	byNav := map[PieceCell]int{}
	add := func(at PieceCell, p BuilderPoint) {
		if _, yes := n.Index[p]; yes || !builderBodyFree(l, p, c.BodyRadius, c.BodyHeight, closed) {
			return
		}
		n.Index[p] = len(n.Points)
		byNav[at] = len(n.Points)
		n.Points = append(n.Points, p)
	}
	volume, err := c.NavigationState(l, closed)
	if err != nil {
		return n
	}
	for _, s := range volume.Surfaces {
		for _, r := range s.Slab {
			for y := r.Y; y < r.Y+r.H; y++ {
				for x := r.X; x < r.X+r.W; x++ {
					at := PieceCell{X: x, Y: y + s.NavRow}
					if volume.Terrain[at.Y][at.X] == '.' {
						add(at, BuilderPoint{x*500 + 250, y*500 + 250, s.Elevation})
					}
				}
			}
		}
	}
	for _, v := range volume.Connectors {
		for _, p := range v.Nodes {
			if volume.Terrain[p.Nav.Y][p.Nav.X] == '.' {
				add(p.Nav, BuilderPoint{p.Plan.X*500 + 250, p.Plan.Y*500 + 250, p.Height})
			}
		}
	}
	n.Neighbors = make([][]int, len(n.Points))
	for y := 0; y < volume.NavDepth; y++ {
		for x := 0; x < volume.NavWidth; x++ {
			at := PieceCell{X: x, Y: y}
			i, ok := byNav[at]
			if !ok {
				continue
			}
			for _, delta := range []PieceCell{{X: 1}, {Y: 1}, {X: -1}, {Y: -1}} {
				q := PieceCell{X: x + delta.X, Y: y + delta.Y}
				if j, yes := byNav[q]; yes {
					n.Neighbors[i] = append(n.Neighbors[i], j)
				}
			}
		}
	}
	for _, e := range volume.Links {
		a, ok := byNav[e.A]
		b, ok2 := byNav[e.B]
		if ok && ok2 {
			n.Neighbors[a] = append(n.Neighbors[a], b)
			n.Neighbors[b] = append(n.Neighbors[b], a)
		}
	}
	for _, v := range l.Vertical {
		if v.Kind != "platform" && !builderIsAccess(v.Kind) { // a platform, a ladder and a spiral join their two ends
			continue
		}
		for i := 1; i < len(v.Nodes); i++ {
			a, ok := n.Index[v.Nodes[i-1]]
			b, ok2 := n.Index[v.Nodes[i]]
			if ok && ok2 {
				n.Neighbors[a] = append(n.Neighbors[a], b)
				n.Neighbors[b] = append(n.Neighbors[b], a)
			}
		}
	}
	return n
}
func (n builderNav) nearest(p BuilderPoint) (int, bool) {
	best, distance := -1, 751
	for i, q := range n.Points {
		d := builderDistance(p, q)
		if d < distance {
			best, distance = i, d
		}
	}
	return best, best >= 0
}
func (n builderNav) distances(start int, deny map[int]bool) []int {
	d := make([]int, len(n.Points))
	for i := range d {
		d[i] = -1
	}
	if start < 0 || start >= len(d) || deny[start] {
		return d
	}
	d[start] = 0
	queue := []int{start}
	for head := 0; head < len(queue); head++ {
		at := queue[head]
		for _, to := range n.Neighbors[at] {
			if d[to] >= 0 || deny[to] {
				continue
			}
			d[to] = d[at] + builderDistance(n.Points[at], n.Points[to])
			queue = append(queue, to)
		}
	}
	return d
}
func builderUse(l BuilderLayout, role string) (BuilderUse, bool) {
	for _, u := range l.Uses {
		if u.Role == role {
			return u, true
		}
	}
	return BuilderUse{}, false
}

// BuilderSightClear uses the ordinary server's exact segment/box primitive on
// its grid-quantized volumes. It never substitutes camera visibility for AI sight.
func BuilderSightClear(l BuilderLayout, from, to BuilderPoint, closed map[string]bool) bool {
	a, b := [3]float64{float64(from.X), float64(from.Y), float64(from.Z)}, [3]float64{float64(to.X), float64(to.Y), float64(to.Z)}
	for _, v := range l.Bodies {
		if !v.Solid || v.State != "" && !closed[v.State] {
			continue
		}
		lo := [3]float64{float64(builderFloorDiv(v.Box.Min.X, 500) * 500), float64(builderFloorDiv(v.Box.Min.Y, 500) * 500), float64(v.Box.Min.Z)}
		hi := [3]float64{float64(-builderFloorDiv(-v.Box.Max.X, 500) * 500), float64(-builderFloorDiv(-v.Box.Max.Y, 500) * 500), float64(v.Box.Max.Z)}
		if builderSegmentBoxHit(a, b, lo, hi) {
			return false
		}
	}
	for _, s := range l.Surfaces {
		lo := [3]float64{float64(s.Rect.X * 500), float64(s.Rect.Y * 500), float64(s.Height - 180)}
		hi := [3]float64{float64((s.Rect.X + s.Rect.W) * 500), float64((s.Rect.Y + s.Rect.H) * 500), float64(s.Height)}
		if builderSegmentBoxHit(a, b, lo, hi) {
			return false
		}
	}
	return true
}
func (c BuilderCatalog) CoverAt(l BuilderLayout, p BuilderPoint) [4]int {
	var out [4]int
	for side, d := range []BuilderPoint{{X: 500}, {Y: 500}, {X: -500}, {Y: -500}} {
		out[side] = builderProbeCover(c.Cover.Probe, c.Cover.Rays, c.Cover.Half, c.Cover.Full, func(step, z int) bool {
			q := builderAdd(p, BuilderPoint{d.X * step, d.Y * step, z})
			for _, v := range l.Bodies {
				if v.Solid && v.State == "" && builderContains3(v.Box, q) {
					return true
				}
			}
			return false
		})
	}
	return out
}

func (c BuilderCatalog) Check(l BuilderLayout) error {
	d, ok := c.Level(l.Level)
	if !ok {
		return fmt.Errorf("builder: unknown expanded level %s", l.Level)
	}
	if l.CatalogVersion == "" || len(l.Blocks) != len(d.Nodes) {
		return builderFail(l, "catalog", l.Level, "", BuilderPoint{}, "expanded layout has no version or graph blocks")
	}
	for _, ref := range l.Assets {
		a, yes := c.Asset(ref.ID)
		if !yes || ref != a.BuilderAssetRef {
			return builderFail(l, "asset", ref.ID, "", BuilderPoint{}, "immutable mesh fingerprint/budget differs")
		}
	}
	for _, e := range l.Graph {
		a, yes := builderPort(l, e.A+"."+e.PortA)
		b, yes2 := builderPort(l, e.B+"."+e.PortB)
		if !yes || !yes2 || !builderPortsFit(a, b) || a.At != b.At {
			return builderFail(l, "seam", e.A, e.B, a.At, "connector edges/heights do not meet within 1mm")
		}
	}
	for i, a := range l.Surfaces {
		for _, b := range l.Surfaces[i+1:] {
			if a.Height != b.Height {
				continue
			}
			if a.Rect.X < b.Rect.X+b.Rect.W && a.Rect.X+a.Rect.W > b.Rect.X && a.Rect.Y < b.Rect.Y+b.Rect.H && a.Rect.Y+a.Rect.H > b.Rect.Y {
				return builderFail(l, "floor-overlap", a.ID, b.ID, BuilderPoint{a.Rect.X * 500, a.Rect.Y * 500, a.Height}, "coplanar floor surfaces overlap")
			}
		}
	}
	g, err := c.geometry(l)
	if err != nil {
		return err
	}
	// the floor at its declared height, whole at every seam: the exact union of its actual faces (floor.go)
	if err := builderCheckFloorSeams(l, g); err != nil {
		return err
	}
	if err := builderCheckCoplanar(l, g); err != nil {
		return err
	}
	if err := c.checkBoundaries(l, g); err != nil {
		return err
	}
	drawn := builderModelTris(g)
	for _, m := range l.Models {
		a, _ := c.Asset(m.Asset)
		bottom := builderTransformBox(a.Bounds, m.At, m.Rotation).Min.Z
		if m.Support == "" {
			return builderFail(l, "support", m.ID, m.Block, m.At, "model has no physical support")
		}
		found, under := false, true
		if m.Mount == "wall" {
			contact := builderAdd(m.At, builderRot(m.SupportAt, m.Rotation))
			for _, b := range l.Bodies {
				if b.ID == m.Support && builderContains3(b.Box, contact) && builderPointOnAsset(a, m.SupportAt) {
					found = true
				}
			}
		}
		// in height the base meets the support's top; in plan what rests on the support lies on it, within 1 mm (a piece
		// pushed off its support sideways hangs as surely as one lifted off it)
		var base BuilderBox
		var plan []BuilderBox
		for _, id := range m.SupportAlso {
			for _, b := range l.Bodies {
				if b.ID == id && b.Solid {
					plan = append(plan, b.Box)
				}
			}
		}
		for _, s := range l.Surfaces {
			if m.Mount != "wall" && s.ID == m.Support && (builderAbs(s.Height-m.At.Z) <= 1 || builderAbs(s.Height-bottom) <= 1) { // the model's origin, or its lowest point (a ladder's origin is its upper floor)
				found = true
				base = builderContactPlan(g, drawn[m.ID], s.Height)
				under = builderPlanWithin(base, append(plan, BuilderBox{Min: BuilderPoint{s.Rect.X * 500, s.Rect.Y * 500, 0}, Max: BuilderPoint{(s.Rect.X + s.Rect.W) * 500, (s.Rect.Y + s.Rect.H) * 500, 0}}))
			}
		}
		for _, b := range l.Bodies {
			if m.Mount != "wall" && b.ID == m.Support && builderAbs(b.Box.Max.Z-bottom) <= 1 {
				found = true
				base = builderContactPlan(g, drawn[m.ID], b.Box.Max.Z)
				under = builderPlanWithin(base, append(plan, b.Box))
			}
		}
		if len(plan) != len(m.SupportAlso) {
			return builderFail(l, "support", m.ID, strings.Join(m.SupportAlso, ","), m.At, "a declared further support is not a solid body of the layout")
		}
		if !found {
			return builderFail(l, "support", m.ID, m.Support, m.At, "support top and placement do not meet")
		}
		if !under {
			return builderFail(l, "support", m.ID, m.Support, base.Min, fmt.Sprintf("the base (x %d..%d, y %d..%d) does not lie on its support in plan", base.Min.X, base.Max.X, base.Min.Y, base.Max.Y))
		}
		if m.At.X < l.Fog*500 || m.At.Y < l.Fog*500 || m.At.X >= (l.Width-l.Fog)*500 || m.At.Y >= (l.Depth-l.Fog)*500 {
			return builderFail(l, "fog", m.ID, "fog band", m.At, "piece lies in the edge fog band")
		}
	}
	for _, b := range l.Bodies {
		if b.Kind != "cargo" {
			continue
		}
		visible := false
		for _, m := range l.Models {
			if m.Block == b.Block && len(b.ID) > len(m.ID) && b.ID[:len(m.ID)] == m.ID {
				a, _ := c.Asset(m.Asset)
				bb := builderTransformBox(a.Bounds, m.At, m.Rotation)
				if builderBoxesNear(b.Box, bb, 500) {
					visible = true
				}
			}
		}
		if !visible {
			return builderFail(l, "picture-volume", b.ID, b.Block, b.Box.Min, "server obstacle has no matching visible model within a grid cell")
		}
	}
	if c.Pieces != nil {
		for _, m := range l.Models {
			k, ok := c.Pieces.Kind(m.Asset)
			if !ok || k.Layer != "prop" {
				continue
			}
			if got := builderDerivedCover(k, c.Cover); got != k.Cover {
				return builderFail(l, "cover", m.ID, k.ID, m.At, "declared class differs from the ordinary three-ray collision-volume rule")
			}
		}
	}
	if err = c.checkAccess(l); err != nil {
		return err
	}
	for _, v := range l.Vertical {
		if builderIsAccess(v.Kind) {
			continue // a ladder or a spiral is a service way for one body: its own checks (checkAccess), not the cart lane's
		}
		if v.Width < c.CartWidth || v.Headroom < c.BodyHeight || len(v.Nodes) < 2 {
			return builderFail(l, "vertical-clearance", v.ID, "", BuilderPoint{}, "both landings, width and headroom required")
		}
		for _, p := range v.Nodes {
			if !builderBodyFree(l, p, c.BodyRadius, v.Headroom, nil) {
				return builderFail(l, "vertical-clearance", v.ID, "body", p, "landing or headroom obstructed")
			}
		}
		if v.Kind == "stair" || v.Kind == "ramp" {
			for _, p := range v.Nodes {
				if _, id, yes := g.floor(p, 180); !yes && !builderGratingStep(g, p, 180) {
					return builderFail(l, "stair-floor", v.ID, id, p, "stair node unsupported by actual treads")
				}
			}
		}
	}
	entry, yes := builderUse(l, "entry")
	if !yes {
		return builderFail(l, "entry", l.Level, "", BuilderPoint{}, "missing entry")
	}
	n := c.navigation(l, nil)
	start, yes := n.nearest(entry.Approach)
	if !yes {
		return builderFail(l, "entry", entry.ID, "", entry.Approach, "no body-clear entry")
	}
	reach := n.distances(start, nil)
	if err = c.checkPicture(l, g, n); err != nil {
		return err
	}
	for i, p := range n.Points {
		if reach[i] < 0 {
			return builderFail(l, "reachability", l.Level, builderSurfaceAt(l, p), p, "walkable cell is an island")
		}
	}
	for _, u := range l.Uses {
		i, yes := n.nearest(u.Approach)
		if !yes || reach[i] < 0 {
			return builderFail(l, "use-approach", u.ID, u.Block, u.Approach, "exit/reserve/control/pickup unreachable")
		}
	}
	if err = c.checkCart(l, g); err != nil {
		return err
	}
	if err = c.checkVending(l, n, reach); err != nil {
		return err
	}
	for _, r := range l.Reserves {
		for _, b := range l.Bodies {
			if b.Solid && b.State == "" && builderOverlap3(r.Box, b.Box) {
				return builderFail(l, "reserve", r.ID, b.ID, r.Box.Min, "reserved volume blocked")
			}
		}
	}
	// State search over all the barriers at once: everything starts shut, and a barrier opens when its control can be reached
	// and its key picked up in the state reached so far; repeat until nothing opens. What stays shut is a lock whose key
	// lies behind it, or a control behind a gate that only its own chain of controls could open: neither is accepted.
	var barriers []BuilderUse
	closed := map[string]bool{}
	for _, u := range l.Uses {
		if u.Role == "door" || u.Role == "gate" {
			barriers = append(barriers, u)
			closed[u.Target] = true
		}
	}
	reached := func() (builderNav, []int, bool) {
		nn := c.navigation(l, closed)
		from, ok := nn.nearest(entry.Approach)
		if !ok {
			return nn, nil, false
		}
		return nn, nn.distances(from, nil), true
	}
	if _, _, ok := reached(); !ok {
		return builderFail(l, "lock-order", entry.ID, "barriers", entry.Approach, "entry sealed")
	}
	for changed := true; changed; {
		changed = false
		nn, rr, _ := reached()
		for _, u := range barriers {
			if !closed[u.Target] {
				continue
			}
			j, ok := nn.nearest(u.Approach)
			if !ok || rr[j] < 0 {
				continue
			}
			if u.Requires != "" {
				keyFound := false
				for _, key := range l.Uses {
					if key.Gives == u.Requires {
						k, ok := nn.nearest(key.Approach)
						keyFound = keyFound || ok && rr[k] >= 0
					}
				}
				if !keyFound {
					continue
				}
			}
			closed[u.Target] = false
			changed = true
		}
	}
	nn, rr, _ := reached()
	for _, u := range barriers {
		if !closed[u.Target] {
			continue
		}
		if u.Requires != "" {
			keyFound := false
			for _, key := range l.Uses {
				if key.Gives == u.Requires {
					k, ok := nn.nearest(key.Approach)
					keyFound = keyFound || ok && rr[k] >= 0
				}
			}
			if !keyFound {
				return builderFail(l, "key-before-lock", u.ID, u.Requires, u.At, "key is behind its own lock (or behind barriers that need it)")
			}
		}
		return builderFail(l, "control-before-gate", u.ID, u.Target, u.Approach, "control cannot be reached before the barrier opens, with every other barrier in its real state")
	}
	if err = c.checkPower(l); err != nil {
		return err
	}
	metrics, err := c.Measure(l)
	if err != nil {
		return err
	}
	if err = builderCheckMetrics(l, d.Limits, metrics); err != nil {
		return err
	}
	return c.checkCamera(l, g)
}

// builderModelTris groups the drawn opaque triangles of the layout by model (hidden parts left out, joint offsets applied).
func builderModelTris(g builderGeometry) map[string][]int {
	out := map[string][]int{}
	for i, t := range g.Tri {
		if o, _, model := strings.Cut(t.ID, "/"); model && t.Opaque {
			out[o] = append(out[o], i)
		}
	}
	return out
}

// builderContactPlan is the plan box of what of a model rests on a support whose top is at `top`: its drawn downward faces
// that lie wholly within 50 mm above that top (the undersides of feet, a base plate, a shoe, a base frame); a model with no
// such face (a tile, a post through the deck) is taken whole.
func builderContactPlan(g builderGeometry, tris []int, top int) BuilderBox {
	var box, all BuilderBox
	found, any := false, false
	grow := func(b *BuilderBox, first *bool, lo, hi BuilderPoint) {
		if !*first {
			*b, *first = BuilderBox{Min: lo, Max: hi}, true
			return
		}
		b.Min = BuilderPoint{min(b.Min.X, lo.X), min(b.Min.Y, lo.Y), min(b.Min.Z, lo.Z)}
		b.Max = BuilderPoint{max(b.Max.X, hi.X), max(b.Max.Y, hi.Y), max(b.Max.Z, hi.Z)}
	}
	for _, i := range tris {
		t := g.Tri[i].P
		lo, hi := builderTriBounds(t)
		grow(&all, &any, lo, hi)
		if lo.Z >= top-1 && hi.Z <= top+50 && builderCross2(t[1].X-t[0].X, t[1].Y-t[0].Y, t[2].X-t[0].X, t[2].Y-t[0].Y) < 0 {
			grow(&box, &found, lo, hi)
		}
	}
	if !found {
		return all
	}
	return box
}

// builderPlanWithin: the plan of a lies within the union of the plans of the boxes, within 1 mm (each box grown by 1 mm; the
// union is tested on the grid of all their sides, one point per grid rectangle).
func builderPlanWithin(a BuilderBox, boxes []BuilderBox) bool {
	xs, ys := []int{a.Min.X, a.Max.X}, []int{a.Min.Y, a.Max.Y}
	for _, b := range boxes {
		xs = append(xs, b.Min.X-1, b.Max.X+1)
		ys = append(ys, b.Min.Y-1, b.Max.Y+1)
	}
	slices.Sort(xs)
	slices.Sort(ys)
	xs, ys = slices.Compact(xs), slices.Compact(ys)
	for i := 1; i < len(xs); i++ {
		if xs[i] <= a.Min.X || xs[i-1] >= a.Max.X {
			continue
		}
		for j := 1; j < len(ys); j++ {
			if ys[j] <= a.Min.Y || ys[j-1] >= a.Max.Y {
				continue
			}
			// twice the coordinates: the middle of a grid rectangle without halves
			x2, y2 := xs[i-1]+xs[i], ys[j-1]+ys[j]
			covered := false
			for _, b := range boxes {
				covered = covered || 2*(b.Min.X-1) <= x2 && x2 <= 2*(b.Max.X+1) && 2*(b.Min.Y-1) <= y2 && y2 <= 2*(b.Max.Y+1)
			}
			if !covered {
				return false
			}
		}
	}
	return true
}

func builderPointOnAsset(a BuilderAsset, p BuilderPoint) bool {
	for _, m := range a.Meshes {
		if !m.Opaque {
			continue
		}
		for i := 0; i < len(m.Indices); i += 3 {
			t := [3]BuilderPoint{m.Vertices[m.Indices[i]], m.Vertices[m.Indices[i+1]], m.Vertices[m.Indices[i+2]]}
			if h, ok := builderTriangleHeight(t, p.X, p.Y); ok && builderAbs(h-p.Z) <= 1 {
				return true
			}
			var x, y [3]BuilderPoint
			for j, q := range t {
				x[j] = BuilderPoint{q.Y, q.Z, q.X}
				y[j] = BuilderPoint{q.X, q.Z, q.Y}
			}
			if h, ok := builderTriangleHeight(x, p.Y, p.Z); ok && builderAbs(h-p.X) <= 1 {
				return true
			}
			if h, ok := builderTriangleHeight(y, p.X, p.Z); ok && builderAbs(h-p.Y) <= 1 {
				return true
			}
		}
	}
	return false
}

// A steel grating is deliberately porous. A foot must still meet a load bar
// within half its declared maximum opening; deleting a tile cannot pass this.
// Only the grating surface opts into this finite engineering aperture size.
func builderGratingSupport(g builderGeometry, p BuilderPoint, maxAperture int) bool {
	if maxAperture < 1 || maxAperture > 60 {
		return false
	}
	for d := 1; d <= maxAperture/2; d++ {
		for _, delta := range []BuilderPoint{{X: d}, {X: -d}, {Y: d}, {Y: -d}} {
			if _, _, ok := g.floor(builderAdd(p, delta), 1); ok {
				return true
			}
		}
	}
	return false
}

// builderStairAperture is the largest opening of the ready stair's grating.
const builderStairAperture = 60

// builderStairStep is the largest height change between two neighbouring
// half-metre stair nodes a walking body takes (two risers of a ready flight).
const builderStairStep = 400

// builderGratingStep accepts a stair node only when a load bar of the actual
// tread lies within half the grating aperture, at the node's height.
func builderGratingStep(g builderGeometry, p BuilderPoint, tolerance int) bool {
	for d := 1; d <= builderStairAperture/2; d++ {
		for _, delta := range []BuilderPoint{{X: d}, {X: -d}, {Y: d}, {Y: -d}} {
			if _, _, ok := g.floor(builderAdd(p, delta), tolerance); ok {
				return true
			}
		}
	}
	return false
}
func builderPort(l BuilderLayout, id string) (BuilderPort, bool) {
	for _, p := range l.Ports {
		if p.ID == id {
			return p, true
		}
	}
	return BuilderPort{}, false
}
func builderBoxesNear(a, b BuilderBox, tol int) bool {
	return builderAbs(a.Min.X-b.Min.X) <= tol && builderAbs(a.Min.Y-b.Min.Y) <= tol && builderAbs(a.Min.Z-b.Min.Z) <= tol && builderAbs(a.Max.X-b.Max.X) <= tol && builderAbs(a.Max.Y-b.Max.Y) <= tol && builderAbs(a.Max.Z-b.Max.Z) <= tol
}
func (c BuilderCatalog) checkPower(l BuilderLayout) error {
	networks := map[string][]BuilderPort{}
	for _, p := range l.Ports {
		if p.Kind == "cable" || p.Kind == "pipe" {
			networks[p.Network] = append(networks[p.Network], p)
		}
	}
	for _, name := range builderSortedKeys(networks) {
		ports := networks[name]
		capacity, load := 0, 0
		for _, p := range ports {
			capacity += p.Capacity
			load += p.Load
		}
		if capacity < load {
			return builderFail(l, "power", name, "source", ports[0].At, "consumer load exceeds source capacity")
		}
		for _, p := range ports {
			matched := false
			for _, e := range l.Graph {
				if e.Route != "power" && e.Route != "pipe" {
					continue
				}
				matched = matched || p.ID == e.A+"."+e.PortA || p.ID == e.B+"."+e.PortB
			}
			if !matched {
				return builderFail(l, "cable", p.ID, name, p.At, "unmatched engineering connector")
			}
		}
	}
	return nil
}
func builderSortedKeys[V any](m map[string]V) []string {
	a := make([]string, 0, len(m))
	for k := range m {
		a = append(a, k)
	}
	slices.Sort(a)
	return a
}

// A boundary is inferred from the expanded floor union, not from a declaration
// that a block is closed. Matching traversal ports are its only openings.
// builderEdge is one half-metre side of a walkable cell with no walkable
// neighbour and no declared opening: something solid must stand there.
type builderEdge struct {
	Surface string
	Kind    string // wall or rail
	At      BuilderPoint
	Normal  BuilderPoint
	Height  int
}

// boundaryEdges derives the boundary from the expanded floor union. A matched
// or closed traversal port and a stair/ramp/platform landing are the only openings.
func (c BuilderCatalog) boundaryEdges(l BuilderLayout) ([]builderEdge, error) {
	floor := map[BuilderPoint]bool{}
	for _, s := range l.Surfaces {
		if s.Walkable {
			for y := s.Rect.Y; y < s.Rect.Y+s.Rect.H; y++ {
				for x := s.Rect.X; x < s.Rect.X+s.Rect.W; x++ {
					floor[BuilderPoint{x*500 + 250, y*500 + 250, s.Height}] = true
				}
			}
		}
	}
	var out []builderEdge
	for _, s := range l.Surfaces {
		if !s.Walkable {
			continue
		}
		if s.Boundary != "wall" && s.Boundary != "rail" {
			return nil, builderFail(l, "boundary", s.ID, "", BuilderPoint{}, "floor edge protection must be wall or rail")
		}
		height := c.WallHeight
		if s.BoundaryHeight > 0 {
			height = s.BoundaryHeight
		}
		if s.Boundary == "rail" {
			height = 100
		} // the continuous opaque toe plate; the open rail above stays open.
		for y := s.Rect.Y; y < s.Rect.Y+s.Rect.H; y++ {
			for x := s.Rect.X; x < s.Rect.X+s.Rect.W; x++ {
				centre := BuilderPoint{x*500 + 250, y*500 + 250, s.Height}
				for _, d := range []BuilderPoint{{X: 500}, {Y: 500}, {X: -500}, {Y: -500}} {
					if floor[builderAdd(centre, d)] {
						continue
					}
					at := builderAdd(centre, BuilderPoint{d.X / 2, d.Y / 2, 0})
					opening := false
					for _, p := range l.Ports {
						if p.Kind == "cable" || p.Kind == "pipe" || builderAbs(p.At.Z-at.Z) > 1 {
							continue
						}
						if d.X != 0 && p.At.X == at.X && builderAbs(p.At.Y-at.Y) < p.Width/2 {
							opening = true
						}
						if d.Y != 0 && p.At.Y == at.Y && builderAbs(p.At.X-at.X) < p.Width/2 {
							opening = true
						}
					}
					// A stair or ramp opens exactly one face of the floor: the edge its first node leaves across, or its last node
					// arrives across, along the connector's own direction, of the connector's width. Nothing else near it is
					// excused; a lifting platform's deck edges are walls or planned openings of the surfaces themselves.
					for _, v := range l.Vertical {
						if v.Kind != "stair" && v.Kind != "ramp" || len(v.Nodes) < 2 {
							continue
						}
						for end := 0; end < 2; end++ {
							p, q := v.Nodes[0], v.Nodes[1]
							sign := 1
							if end == 1 {
								p, q = v.Nodes[len(v.Nodes)-1], v.Nodes[len(v.Nodes)-2]
								sign = 1
							}
							// direction of travel away from the landing into the connector
							dx, dy := q.X-p.X, q.Y-p.Y
							var dir BuilderPoint
							if builderAbs(dx) >= builderAbs(dy) {
								dir = BuilderPoint{X: 500 * builderSign(dx) * sign}
							} else {
								dir = BuilderPoint{Y: 500 * builderSign(dy) * sign}
							}
							if builderAbs(p.Z-at.Z) > 180 || dir != d {
								continue
							}
							if d.X != 0 && builderAbs(p.Y-at.Y) <= v.Width/2 && builderAbs(p.X+d.X/2-at.X) <= 250 {
								opening = true
							}
							if d.Y != 0 && builderAbs(p.X-at.X) <= v.Width/2 && builderAbs(p.Y+d.Y/2-at.Y) <= 250 {
								opening = true
							}
						}
					}
					// a ladder opens one face of the upper floor: the gate cell's, toward the climber (the guard stops at the gate)
					if !opening && c.ladderOpensEdge(l, centre, d) {
						opening = true
					}
					if !opening {
						out = append(out, builderEdge{Surface: s.ID, Kind: s.Boundary, At: at, Normal: d, Height: height})
					}
				}
			}
		}
	}
	return out, nil
}

// A boundary is inferred from the expanded floor union, not from a declaration
// that a block is closed. Matching traversal ports are its only openings.
func (c BuilderCatalog) checkBoundaries(l BuilderLayout, g builderGeometry) error {
	edges, err := c.boundaryEdges(l)
	if err != nil {
		return err
	}
	for _, e := range edges {
		if !builderWallCovers(g, e.At, e.Normal, e.Height) {
			return builderFail(l, "wall-gap", e.Surface, "expanded mesh boundary", e.At, fmt.Sprintf("actual edge faces leave an uncovered wall/railing-base interval (face normal %+v, height %d)", e.Normal, e.Height))
		}
	}
	for _, p := range l.Ports {
		if p.Kind == "cable" || p.Kind == "pipe" || p.Kind == "platform" {
			continue
		}
		used := false
		for _, e := range l.Graph {
			used = used || p.ID == e.A+"."+e.PortA || p.ID == e.B+"."+e.PortB
		}
		if !used {
			continue
		}
		if !builderBodyFree(l, p.At, c.BodyRadius, c.BodyHeight, nil) {
			return builderFail(l, "sealed-seam", p.ID, "body volumes", p.At, "declared passage is sealed in the expanded geometry")
		}
	}
	return nil
}

type builderInterval struct{ a, b int }

func builderWallCovers(g builderGeometry, p, normal BuilderPoint, height int) bool {
	var tris [][3]BuilderPoint
	zs := []int{p.Z + 1, p.Z + height - 1}
	for y := builderFloorDiv(p.Y-500, 500); y <= builderFloorDiv(p.Y+500, 500); y++ {
		for x := builderFloorDiv(p.X-500, 500); x <= builderFloorDiv(p.X+500, 500); x++ {
			for _, n := range g.Cells[[2]int{x, y}] {
				t := g.Tri[n]
				if !t.Opaque {
					continue
				}
				a, b := builderTriBounds(t.P)
				if a.Z > p.Z+height || b.Z < p.Z {
					continue
				}
				if normal.X != 0 {
					if b.X-a.X > 500 || builderAbs(a.X-p.X) > 500 {
						continue
					}
				} else if b.Y-a.Y > 500 || builderAbs(a.Y-p.Y) > 500 {
					continue
				}
				tris = append(tris, t.P)
				for _, v := range t.P {
					if v.Z > p.Z && v.Z < p.Z+height {
						zs = append(zs, v.Z)
					}
				}
			}
		}
	}
	slices.Sort(zs)
	zs = slices.Compact(zs)
	samples := append([]int{}, zs...)
	for i := 1; i < len(zs); i++ {
		if zs[i]-zs[i-1] > 1 {
			samples = append(samples, (zs[i]+zs[i-1])/2)
		}
	}
	centre := p.X
	if normal.X != 0 {
		centre = p.Y
	}
	for _, z := range samples {
		var intervals []builderInterval
		for _, t := range tris {
			var hits []int
			for i := range 3 {
				a, b := t[i], t[(i+1)%3]
				aa, bb := a.X, b.X
				if normal.X != 0 {
					aa, bb = a.Y, b.Y
				}
				if a.Z == b.Z {
					if z == a.Z {
						hits = append(hits, aa, bb)
					}
					continue
				}
				if z < min(a.Z, b.Z) || z > max(a.Z, b.Z) {
					continue
				}
				hits = append(hits, aa+int(int64(bb-aa)*int64(z-a.Z)/int64(b.Z-a.Z)))
			}
			if len(hits) >= 2 {
				lo, hi := hits[0], hits[0]
				for _, v := range hits[1:] {
					lo, hi = min(lo, v), max(hi, v)
				}
				intervals = append(intervals, builderInterval{lo, hi})
			}
		}
		slices.SortFunc(intervals, func(a, b builderInterval) int { return a.a - b.a })
		covered := centre - 250
		for _, v := range intervals {
			if v.b < covered {
				continue
			}
			if v.a > covered+1 {
				break
			}
			covered = max(covered, v.b)
		}
		if covered < centre+249 {
			return false
		}
	}
	return true
}
func (c BuilderCatalog) Measure(l BuilderLayout) (BuilderMetrics, error) {
	m := BuilderMetrics{}
	entry, ok := builderUse(l, "entry")
	if !ok {
		return m, fmt.Errorf("builder: missing entry")
	}
	exit, ok := builderUse(l, "exit")
	if !ok {
		return m, fmt.Errorf("builder: missing exit")
	}
	n := c.navigation(l, nil)
	a, ok := n.nearest(entry.Approach)
	b, ok2 := n.nearest(exit.Approach)
	if !ok || !ok2 {
		return m, fmt.Errorf("builder: entry/exit have no floor")
	}
	d := n.distances(a, nil)
	if d[b] < 0 {
		return m, builderFail(l, "exit", entry.ID, exit.ID, exit.At, "exit unreachable")
	}
	m.Route = d[b]
	for _, e := range l.Graph {
		if e.Route != "power" && e.Route != "pipe" {
			m.Loops++
		}
	}
	m.Loops -= len(l.Blocks) - 1
	degree := map[string]int{}
	for _, e := range l.Graph {
		if e.Route != "power" && e.Route != "pipe" {
			degree[e.A]++
			degree[e.B]++
		}
	}
	for _, v := range degree {
		if v == 1 {
			m.DeadEnds++
		}
	}
	// NOT a quiet route: turrets, the silver zone and the platform schedule are not connected to this level (design: the
	// non-lethal route check is not implemented). What is checked is only that the pass the guarded exit asks for can be
	// picked up where the hero can walk.
	pass := ""
	for _, u := range l.Uses {
		if u.Role == "guarded_exit" {
			pass = u.Requires
		}
	}
	if pass != "" {
		legal := false
		for _, u := range l.Uses {
			if u.Gives == pass {
				j, yes := n.nearest(u.Approach)
				legal = yes && d[j] >= 0
			}
		}
		if !legal {
			return m, builderFail(l, "pass-reachable", exit.ID, pass, exit.At, "the guarded exit's pass cannot be picked up where the hero can walk")
		}
	}
	for i, p := range n.Points {
		if len(n.Neighbors[i]) <= 2 {
			m.Chokes++
		}
		run := 0
		for _, step := range []BuilderPoint{{X: 500}, {Y: 500}} {
			count := 0
			for at := p; ; at = builderAdd(at, step) {
				if _, yes := n.Index[at]; !yes {
					break
				}
				count += 500
			}
			run = max(run, count)
		}
		m.Sightline = max(m.Sightline, run)
		m.OpenRun = max(m.OpenRun, run)
	}
	cargoCells, walkCells := 0, len(n.Points)
	for _, b := range l.Bodies {
		if b.Kind == "cargo" && b.Solid {
			cargoCells += (b.Box.Max.X - b.Box.Min.X) * (b.Box.Max.Y - b.Box.Min.Y) / 250000
		}
	}
	if walkCells > 0 {
		m.CoverPermille = cargoCells * 1000 / walkCells
	}
	for _, b := range l.Bodies {
		if b.Kind != "cargo" {
			m.Triangles += 12
		}
	}
	for _, p := range l.Models {
		a, ok := c.Asset(p.Asset)
		if !ok {
			return m, fmt.Errorf("builder missing asset %s", p.Asset)
		}
		m.Triangles += a.Triangles
	}
	textures := map[string]bool{}
	for _, ref := range l.Assets {
		kit := strings.HasPrefix(ref.Resource, "res://builder-kit/")
		if kit {
			m.KitDisk += ref.Disk
		} else {
			m.Disk += ref.Disk
		}
		a, _ := c.Asset(ref.ID)
		for _, t := range a.Textures {
			if textures[t.SHA] {
				continue
			}
			textures[t.SHA] = true
			imported := t.Width * t.Height * 4 / 3 // BC7 with mips (what the build keeps), not the PNG source
			if kit {
				m.KitVRAM += t.VRAM
				if t.External {
					m.KitDisk += imported
				}
			} else {
				m.VRAM += t.VRAM
				if t.External {
					m.Disk += imported
				}
			}
		}
	}
	return m, nil
}
func builderCheckMetrics(l BuilderLayout, d BuilderLimits, m BuilderMetrics) error {
	for _, v := range []struct {
		name           string
		actual, lo, hi int
	}{{"route", m.Route, d.MinRoute, d.MaxRoute}, {"loops", m.Loops, d.MinLoops, 100}, {"dead ends", m.DeadEnds, 0, d.MaxDeadEnds}, {"open run", m.OpenRun, 0, d.MaxOpenRun}, {"cover density", m.CoverPermille, d.MinCoverPermille, d.MaxCoverPermille}, {"sightline", m.Sightline, 0, d.MaxSightline}, {"chokes", m.Chokes, 0, d.MaxChokes}, {"triangles", m.Triangles, 0, d.Triangles}, {"own disk", m.Disk, 0, d.Disk}, {"own VRAM", m.VRAM, 0, d.VRAM}, {"kit disk", m.KitDisk, 0, d.KitDisk}, {"kit VRAM", m.KitVRAM, 0, d.KitVRAM}} {
		if v.actual < v.lo || v.actual > v.hi {
			return builderFail(l, "metric", l.Level, v.name, BuilderPoint{}, fmt.Sprintf("%d outside [%d,%d]", v.actual, v.lo, v.hi))
		}
	}
	return nil
}

func builderSign(n int) int {
	if n < 0 {
		return -1
	}
	if n > 0 {
		return 1
	}
	return 0
}

// builderCheckCoplanar finds z-fighting in the actual triangles: two opaque triangles of different objects on one plane
// (any slope, vertical walls included; planes within builderCoplanarTol of each other count as one, because a few
// millimetres of depth buffer is no separation at the camera) that face the same way and whose areas overlap (touching
// edges are a seam, not an overlap).
const builderCoplanarTol = 3.0 // mm

func builderCheckCoplanar(l BuilderLayout, g builderGeometry) error {
	found := builderCoplanar(l, g, 1)
	if len(found) == 0 {
		return nil
	}
	return found[0]
}

// CoplanarFindings lists, for diagnostics, up to limit z-fighting pairs of the layout's actual triangles.
func (c BuilderCatalog) CoplanarFindings(l BuilderLayout, limit int) []string {
	g, err := c.geometry(l)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, f := range builderCoplanar(l, g, limit) {
		out = append(out, f.Error())
	}
	return out
}

func builderCoplanar(l BuilderLayout, g builderGeometry, limit int) []error {
	var found []error
	pairs := map[[2]string]bool{}
	type key struct{ x, y, z int }
	type plane struct {
		n   [3]int64
		len float64
	}
	planes := make([]plane, len(g.Tri))
	cells := map[key][]int{}
	for i, t := range g.Tri {
		if !t.Opaque {
			continue
		}
		u := [3]int64{int64(t.P[1].X - t.P[0].X), int64(t.P[1].Y - t.P[0].Y), int64(t.P[1].Z - t.P[0].Z)}
		v := [3]int64{int64(t.P[2].X - t.P[0].X), int64(t.P[2].Y - t.P[0].Y), int64(t.P[2].Z - t.P[0].Z)}
		n := [3]int64{u[1]*v[2] - u[2]*v[1], u[2]*v[0] - u[0]*v[2], u[0]*v[1] - u[1]*v[0]}
		if n == [3]int64{} {
			continue
		}
		// only a face the fixed camera sees can fight (the others are culled): its normal has a positive part toward the
		// camera, which stands on the +x/+y side above the plan (35 degree pitch, 37 degree yaw)
		if float64(n[0])*0.493+float64(n[1])*0.654+float64(n[2])*0.574 <= 0 {
			continue
		}
		planes[i] = plane{n, math.Sqrt(float64(n[0])*float64(n[0]) + float64(n[1])*float64(n[1]) + float64(n[2])*float64(n[2]))}
		a, b := builderTriBounds(t.P)
		for z := builderFloorDiv(a.Z-4, 500); z <= builderFloorDiv(b.Z+4, 500); z++ {
			for y := builderFloorDiv(a.Y-4, 500); y <= builderFloorDiv(b.Y+4, 500); y++ {
				for x := builderFloorDiv(a.X-4, 500); x <= builderFloorDiv(b.X+4, 500); x++ {
					cells[key{x, y, z}] = append(cells[key{x, y, z}], i)
				}
			}
		}
	}
	owner := func(id string) string { return strings.SplitN(id, "/", 2)[0] }
	modelOwner := map[string]bool{}
	modelAsset := map[string]string{}
	for _, m := range l.Models {
		modelOwner[m.ID] = true
		modelAsset[m.ID] = m.Asset
	}
	body := func(id string) bool { return !modelOwner[owner(id)] }
	// A pair whose overlap is hidden behind a nearer solid cannot fight in any view: the middle of the smaller triangle,
	// nudged 10 mm out of the face, lies inside another body (a wall's skirt, a neighbouring wall) or another floor tile.
	tileBox := map[string]BuilderBox{}
	for _, t := range g.Tri {
		o := owner(t.ID)
		if !modelOwner[o] || !strings.HasPrefix(modelAsset[o], "floor.") {
			continue
		}
		lo, hi := builderTriBounds(t.P)
		if bb, ok := tileBox[o]; ok {
			lo = BuilderPoint{min(bb.Min.X, lo.X), min(bb.Min.Y, lo.Y), min(bb.Min.Z, lo.Z)}
			hi = BuilderPoint{max(bb.Max.X, hi.X), max(bb.Max.Y, hi.Y), max(bb.Max.Z, hi.Z)}
		}
		tileBox[o] = BuilderBox{Min: lo, Max: hi}
	}
	area := func(i int) float64 { return planes[i].len }
	hidden := func(a, b int) bool {
		small := a
		if area(b) < area(a) {
			small = b
		}
		t := g.Tri[small]
		n := planes[small]
		px := float64(t.P[0].X+t.P[1].X+t.P[2].X)/3 + 10*float64(n.n[0])/n.len
		py := float64(t.P[0].Y+t.P[1].Y+t.P[2].Y)/3 + 10*float64(n.n[1])/n.len
		pz := float64(t.P[0].Z+t.P[1].Z+t.P[2].Z)/3 + 10*float64(n.n[2])/n.len
		in := func(bb BuilderBox) bool {
			return float64(bb.Min.X) <= px && px <= float64(bb.Max.X) && float64(bb.Min.Y) <= py && py <= float64(bb.Max.Y) && float64(bb.Min.Z) <= pz && pz <= float64(bb.Max.Z)
		}
		oa, ob := owner(g.Tri[a].ID), owner(g.Tri[b].ID)
		for _, body := range l.Bodies {
			if body.ID != oa && body.ID != ob && in(body.Box) {
				return true
			}
		}
		for o, bb := range tileBox {
			if o != oa && o != ob && in(bb) {
				return true
			}
		}
		return false
	}
	keys := make([]key, 0, len(cells))
	for k, list := range cells {
		if len(list) > 1 {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b key) int {
		if a.z != b.z {
			return a.z - b.z
		}
		if a.y != b.y {
			return a.y - b.y
		}
		return a.x - b.x
	})
	for _, k := range keys {
		list := cells[k]
		for i, a := range list {
			for _, b := range list[i+1:] {
				ta, tb := g.Tri[a], g.Tri[b]
				pa, pb := planes[a], planes[b]
				if owner(ta.ID) == owner(tb.ID) {
					continue
				}
				// a wall, board, post or panel the builder authors itself keeps the camera tolerance from everything; two ready
				// models (and their floor tiles) fight only when their planes are exactly one (their own near misses are authored)
				tol := 0.5
				if body(ta.ID) || body(tb.ID) {
					tol = builderCoplanarTol
				} else if !(ta.P[0].Z == ta.P[1].Z && ta.P[0].Z == ta.P[2].Z && tb.P[0].Z == tb.P[1].Z && tb.P[0].Z == tb.P[2].Z && ta.P[0].Z == tb.P[0].Z) {
					continue
				}
				// the same way: the normals are parallel and point alike
				dot := float64(pa.n[0])*float64(pb.n[0]) + float64(pa.n[1])*float64(pb.n[1]) + float64(pa.n[2])*float64(pb.n[2])
				if dot <= 0 || dot < 0.99999*pa.len*pb.len {
					continue
				}
				// one plane: the vertices of b lie within the tolerance of a's plane
				near := true
				for _, p := range tb.P {
					d := (float64(pa.n[0])*float64(p.X-ta.P[0].X) + float64(pa.n[1])*float64(p.Y-ta.P[0].Y) + float64(pa.n[2])*float64(p.Z-ta.P[0].Z)) / pa.len
					if math.Abs(d) > tol {
						near = false
						break
					}
				}
				if !near {
					continue
				}
				// the overlap of the areas, in the plane of the dominant axis of the normal
				drop := 0
				for axis := 1; axis < 3; axis++ {
					if abs64(pa.n[axis]) > abs64(pa.n[drop]) {
						drop = axis
					}
				}
				flat := func(t [3]BuilderPoint) [3]BuilderPoint {
					var out [3]BuilderPoint
					for i, p := range t {
						switch drop {
						case 0:
							out[i] = BuilderPoint{X: p.Y, Y: p.Z}
						case 1:
							out[i] = BuilderPoint{X: p.X, Y: p.Z}
						default:
							out[i] = BuilderPoint{X: p.X, Y: p.Y}
						}
					}
					return out
				}
				if !builderTriOverlap2D(flat(ta.P), flat(tb.P)) || pairs[[2]string{ta.ID, tb.ID}] || pairs[[2]string{tb.ID, ta.ID}] || hidden(a, b) {
					continue
				}
				pairs[[2]string{ta.ID, tb.ID}] = true
				name := "wall-overlap"
				if drop == 2 {
					name = "floor-overlap"
				}
				plane := [3]string{"x", "y", "z"}[drop]
				at := [3]int{ta.P[0].X, ta.P[0].Y, ta.P[0].Z}[drop]
				found = append(found, builderFail(l, name, ta.ID, tb.ID, BuilderPoint{k.x * 500, k.y * 500, k.z * 500}, fmt.Sprintf("coplanar opaque triangles of two objects overlap: z-fighting (plane %s=%d, %s)", plane, at, map[bool]string{true: "facing +", false: "facing -"}[pa.n[drop] > 0]+plane)))
				if len(found) >= limit {
					return found
				}
			}
		}
	}
	return found
}

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

// builderTriOverlap2D: do two triangles share area? Separating-axis test in integers, touching is not overlap.
func builderTriOverlap2D(a, b [3]BuilderPoint) bool {
	axes := func(t [3]BuilderPoint) [][2]int {
		var out [][2]int
		for i := range 3 {
			p, q := t[i], t[(i+1)%3]
			out = append(out, [2]int{-(q.Y - p.Y), q.X - p.X})
		}
		return out
	}
	project := func(t [3]BuilderPoint, ax [2]int) (int64, int64) {
		lo, hi := int64(1)<<62, -int64(1)<<62
		for _, p := range t {
			v := int64(p.X)*int64(ax[0]) + int64(p.Y)*int64(ax[1])
			lo, hi = min(lo, v), max(hi, v)
		}
		return lo, hi
	}
	for _, ax := range append(axes(a), axes(b)...) {
		l1, h1 := project(a, ax)
		l2, h2 := project(b, ax)
		if h1 <= l2 || h2 <= l1 {
			return false
		}
	}
	return true
}

// FloorHoles lists, for diagnostics, the 100 mm floor samples of every walkable surface that have no actual triangle at the
// declared height (at most limit), grouped by surface.
func (c BuilderCatalog) FloorHoles(l BuilderLayout, limit, step int) []string {
	g, err := c.geometry(l)
	if err != nil {
		return []string{err.Error()}
	}
	var out []string
	for _, s := range l.Surfaces {
		if !s.Walkable {
			continue
		}
		n := 0
		var lo, hi BuilderPoint
		for y := s.Rect.Y * 500 / step; y < (s.Rect.Y+s.Rect.H)*500/step; y++ {
			for x := s.Rect.X * 500 / step; x < (s.Rect.X+s.Rect.W)*500/step; x++ {
				p := BuilderPoint{x*step + step/2, y*step + step/2, s.Height}
				if builderUnderSolid(l, p) {
					continue
				}
				if _, _, yes := g.floor(p, 1); !yes && !builderGratingSupport(g, p, s.MaxAperture) {
					if n == 0 {
						lo, hi = p, p
					}
					lo.X, lo.Y, hi.X, hi.Y = min(lo.X, p.X), min(lo.Y, p.Y), max(hi.X, p.X), max(hi.Y, p.Y)
					n++
				}
			}
		}
		if n > 0 && len(out) < limit {
			out = append(out, fmt.Sprintf("%s: %d holes, x %d..%d y %d..%d z %d", s.ID, n, lo.X, hi.X, lo.Y, hi.Y, s.Height))
		}
	}
	return out
}

// builderUnderSolid: the floor point lies inside a solid body the server blocks (which reaches above the floor).
func builderUnderSolid(l BuilderLayout, p BuilderPoint) bool {
	for _, b := range l.Bodies {
		if b.Solid && b.Kind != "floor" && b.Kind != "foundation" && b.Box.Min.X <= p.X && p.X < b.Box.Max.X && b.Box.Min.Y <= p.Y && p.Y < b.Box.Max.Y && b.Box.Min.Z <= p.Z+300 && b.Box.Max.Z > p.Z+300 {
			return true
		}
	}
	return false
}
