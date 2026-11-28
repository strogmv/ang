package levelbuilder

import (
	"fmt"
	"slices"
	"strings"
)

// Asset vertices are evaluated from the actual glTF hierarchy by ANG, quantized
// to millimetres, and fingerprinted together with the source resource bytes.
// There are no authored "closed" verdicts in the catalog.
type BuilderMesh struct {
	Name     string         `json:"name"`
	Vertices []BuilderPoint `json:"vertices"`
	Indices  []int          `json:"indices"`
	Opaque   bool           `json:"opaque"`
	Moving   string         `json:"moving,omitempty"`
	Joints   []string       `json:"joints,omitempty"`
}
type BuilderAssetRef struct {
	ID        string `json:"id"`
	Resource  string `json:"resource"`
	SHA       string `json:"sha256"`
	Triangles int    `json:"triangles"`
	Disk      int    `json:"disk_bytes"`
	VRAM      int    `json:"vram_bytes"`
	PlanZSign int    `json:"plan_z_sign"`
}
type BuilderAsset struct {
	BuilderAssetRef
	Meshes []BuilderMesh `json:"meshes"`
	Bounds BuilderBox    `json:"bounds"`
	// Designed openings (steel grating, optical windows) are explicit geometry,
	// never per-seed exceptions to a missing wall/floor panel.
	Apertures []BuilderBox     `json:"apertures"`
	Textures  []BuilderTexture `json:"textures"`
}
type BuilderTexture struct {
	SHA      string `json:"sha256"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Disk     int    `json:"disk_bytes"`
	VRAM     int    `json:"vram_bytes"`
	External bool   `json:"external"`
	Format   string `json:"format"`
}

func (a BuilderAsset) Validate() error {
	if a.ID == "" || a.Resource == "" || len(a.SHA) != 64 || len(a.Meshes) == 0 || a.Disk < 1 || a.VRAM < 0 {
		return fmt.Errorf("builder asset %s: missing evaluated geometry/fingerprint", a.ID)
	}
	n := 0
	for _, m := range a.Meshes {
		if len(m.Vertices) == 0 || len(m.Indices)%3 != 0 {
			return fmt.Errorf("builder asset %s/%s: triangles", a.ID, m.Name)
		}
		for _, i := range m.Indices {
			if i < 0 || i >= len(m.Vertices) {
				return fmt.Errorf("builder asset %s/%s: index", a.ID, m.Name)
			}
		}
		n += len(m.Indices) / 3
		if len(m.Indices)/3 > 15000 {
			return fmt.Errorf("builder asset %s/%s: component exceeds 15k triangles", a.ID, m.Name)
		}
	}
	if n != a.Triangles {
		return fmt.Errorf("builder asset %s: measured triangle count differs", a.ID)
	}
	return nil
}
func builderTransformBox(b BuilderBox, at BuilderPoint, rot int) BuilderBox {
	a, z := builderAdd(at, builderRot(b.Min, rot)), builderAdd(at, builderRot(b.Max, rot))
	return BuilderBox{BuilderPoint{min(a.X, z.X), min(a.Y, z.Y), min(a.Z, z.Z)}, BuilderPoint{max(a.X, z.X), max(a.Y, z.Y), max(a.Z, z.Z)}}
}
func builderOverlap3(a, b BuilderBox) bool {
	return a.Min.X < b.Max.X && a.Max.X > b.Min.X && a.Min.Y < b.Max.Y && a.Max.Y > b.Min.Y && a.Min.Z < b.Max.Z && a.Max.Z > b.Min.Z
}
func builderContains3(b BuilderBox, p BuilderPoint) bool {
	return p.X >= b.Min.X && p.Y >= b.Min.Y && p.Z >= b.Min.Z && p.X <= b.Max.X && p.Y <= b.Max.Y && p.Z <= b.Max.Z
}
func builderMeshBox(b BuilderBox) BuilderMesh {
	x, y := b.Min, b.Max
	v := []BuilderPoint{x, {y.X, x.Y, x.Z}, {y.X, y.Y, x.Z}, {x.X, y.Y, x.Z}, {x.X, x.Y, y.Z}, {y.X, x.Y, y.Z}, y, {x.X, y.Y, y.Z}}
	return BuilderMesh{Name: "box", Vertices: v, Indices: []int{0, 2, 1, 0, 3, 2, 4, 5, 6, 4, 6, 7, 0, 1, 5, 0, 5, 4, 1, 2, 6, 1, 6, 5, 2, 3, 7, 2, 7, 6, 3, 0, 4, 3, 4, 7}, Opaque: true}
}
func builderRectTransform(r PieceRect, height int, p BuilderPlacement) PieceRect {
	b := builderTransformBox(BuilderBox{Min: BuilderPoint{r.X * 500, r.Y * 500, height}, Max: BuilderPoint{(r.X + r.W) * 500, (r.Y + r.H) * 500, height}}, p.At, p.Rotation)
	return PieceRect{X: b.Min.X / 500, Y: b.Min.Y / 500, W: (b.Max.X - b.Min.X) / 500, H: (b.Max.Y - b.Min.Y) / 500}
}
func (c BuilderCatalog) expand(d BuilderLevel, seed uint64, chosen map[string]BuilderPlacement, attempts int, paint *builderRNG) (BuilderLayout, error) {
	l := BuilderLayout{Level: d.ID, Seed: seed, CatalogVersion: c.Version, Width: d.Width, Depth: d.Depth, Fog: d.Fog, Attempts: attempts, Graph: append([]BuilderLink{}, d.Links...)}
	var fills []struct {
		p    BuilderPlacement
		rule BuilderCargo
	}
	var vendBlocks []builderVendBlock
	for _, n := range d.Nodes {
		p := chosen[n.ID]
		k, _ := c.Kind(p.Kind)
		v, _ := k.Variant(p.Variant)
		if v.People > 0 {
			vendBlocks = append(vendBlocks, builderVendBlock{p: p, v: v})
		}
		if !p.Pinned {
			p.Paint = int(paint.next() % uint64(len(k.PaintVariants)))
		}
		l.Blocks = append(l.Blocks, p)
		for _, port := range v.Ports {
			q, _ := c.port(p, port.ID)
			q.ID = p.ID + "." + q.ID
			l.Ports = append(l.Ports, q)
			used := false
			for _, e := range d.Links {
				used = used || (e.A == p.ID && e.PortA == port.ID) || (e.B == p.ID && e.PortB == port.ID)
			}
			if !used && q.Kind != "cable" && q.Kind != "pipe" {
				half := q.Width / 2
				box := BuilderBox{Min: builderAdd(q.At, BuilderPoint{-half, -100, 0}), Max: builderAdd(q.At, BuilderPoint{half, 100, c.WallHeight})}
				if q.Side == "east" || q.Side == "west" {
					box = BuilderBox{Min: builderAdd(q.At, BuilderPoint{-100, -half, 0}), Max: builderAdd(q.At, BuilderPoint{100, half, c.WallHeight})}
				}
				l.Bodies = append(l.Bodies, BuilderBody{ID: q.ID + ".closure", Block: p.ID, Kind: "wall", Box: box, Solid: true, Material: k.Closure})
			}
		}
		for _, s := range v.Surfaces {
			q := s
			q.ID = p.ID + "." + s.ID
			q.Rect = builderRectTransform(s.Rect, s.Height, p)
			q.Height += p.At.Z
			l.Surfaces = append(l.Surfaces, q)
			if !q.Walkable {
				continue
			}
			for y := q.Rect.Y; y < q.Rect.Y+q.Rect.H; y++ {
				for x := q.Rect.X; x < q.Rect.X+q.Rect.W; x++ {
					l.Walk = append(l.Walk, BuilderWalkCell{At: BuilderPoint{x*500 + 250, y*500 + 250, q.Height}, Surface: q.ID, Block: p.ID})
				}
			}
		}
		for _, b := range v.Bodies {
			q := b
			q.ID = p.ID + "." + b.ID
			q.Block = p.ID
			q.Box = builderTransformBox(b.Box, p.At, p.Rotation)
			if q.State != "" {
				q.State = p.ID + "." + q.State
			}
			if q.Support != "" {
				q.Support = p.ID + "." + q.Support
			}
			l.Bodies = append(l.Bodies, q)
		}
		for _, b := range v.Reserves {
			q := b
			q.ID = p.ID + "." + b.ID
			q.Block = p.ID
			q.Box = builderTransformBox(b.Box, p.At, p.Rotation)
			l.Reserves = append(l.Reserves, q)
		}
		for _, m := range v.Models {
			q := m
			q.ID = p.ID + "." + m.ID
			q.Block = p.ID
			q.At = builderAdd(p.At, builderRot(m.At, p.Rotation))
			q.Rotation = (m.Rotation + p.Rotation) % 360
			q.Paint = p.Paint
			if q.Support != "" {
				q.Support = p.ID + "." + q.Support
			}
			q.SupportAlso = nil
			for _, id := range m.SupportAlso {
				q.SupportAlso = append(q.SupportAlso, p.ID+"."+id)
			}
			l.Models = append(l.Models, q)
		}
		for _, u := range v.Uses {
			q := u
			q.ID = p.ID + "." + u.ID
			q.Block = p.ID
			q.At = builderAdd(p.At, builderRot(u.At, p.Rotation))
			q.Approach = builderAdd(p.At, builderRot(u.Approach, p.Rotation))
			if q.Target != "" {
				q.Target = p.ID + "." + q.Target
			}
			l.Uses = append(l.Uses, q)
		}
		for _, rule := range v.Cargo {
			q := rule
			q.ID = p.ID + "." + rule.ID
			q.Area = builderRectTransform(rule.Area, rule.Height, p)
			q.Height += p.At.Z
			fills = append(fills, struct {
				p    BuilderPlacement
				rule BuilderCargo
			}{p, q})
		}
		for _, link := range v.Vertical {
			q := link
			q.ID = p.ID + "." + link.ID
			q.Model = p.ID + "." + link.Model
			q.Nodes = nil
			for _, at := range link.Nodes {
				q.Nodes = append(q.Nodes, builderAdd(p.At, builderRot(at, p.Rotation)))
			}
			l.Vertical = append(l.Vertical, q)
		}
	}
	// The floor mesh is instantiated once per grid tile, after all walk surfaces
	// and connector reservations exist. Models are reused, never repainted here.
	if c.Pieces != nil {
		floors := builderStream(seed, "floor") // floor variants have their own stream: plan, floor, cargo, paint never shift each other
		for _, s := range l.Surfaces {
			if s.Floor == "none" {
				continue
			}
			k, ok := c.Pieces.Kind(s.Floor)
			if !ok {
				return l, fmt.Errorf("builder floor %s: unknown pilot kind", s.ID)
			}
			if s.Rect.W%k.Footprint.W != 0 || s.Rect.H%k.Footprint.H != 0 {
				return l, fmt.Errorf("builder floor %s: incomplete tile at seam", s.ID)
			}
			for y := s.Rect.Y; y < s.Rect.Y+s.Rect.H; y += k.Footprint.H {
				for x := s.Rect.X; x < s.Rect.X+s.Rect.W; x += k.Footprint.W {
					kind := k.ID
					if k.ID == "floor.concrete.a" && floors.next()%2 != 0 {
						kind = "floor.concrete.b"
					}
					if k.ID == "floor.grating.a" && floors.next()%2 != 0 {
						kind = "floor.grating.b"
					}
					l.Models = append(l.Models, BuilderModel{ID: fmt.Sprintf("%s.tile.%d.%d", s.ID, x, y), Block: builderBlockOf(l, s.ID), Asset: kind, At: BuilderPoint{x * 500, y * 500, s.Height}, Support: s.ID})
				}
			}
		}
	}
	// Fixed pilot models use their ordinary collision volumes too. These are
	// navigation/cover bodies, never extra boxes drawn over the detailed mesh.
	if c.Pieces != nil {
		for _, m := range l.Models {
			k, ok := c.Pieces.Kind(m.Asset)
			if !ok || k.Layer == "floor" {
				continue
			}
			origin := builderPieceOrigin(k, m.Rotation)
			anchor := builderSub(m.At, origin)
			for i, v := range k.Volumes {
				r := builderRotatePieceRect(v.Rect, k, m.Rotation)
				l.Bodies = append(l.Bodies, BuilderBody{ID: fmt.Sprintf("%s.volume.%d", m.ID, i), Block: m.Block, Kind: "piece", Box: BuilderBox{Min: BuilderPoint{anchor.X + r.X*500, anchor.Y + r.Y*500, m.At.Z + v.Bottom}, Max: BuilderPoint{anchor.X + (r.X+r.W)*500, anchor.Y + (r.Y+r.H)*500, m.At.Z + v.Top}}, Solid: v.Blocks, Support: m.Support, Material: "steel"})
			}
		}
	}
	// A ready model keeps its form, so its blocking cells come from the form:
	// a walk cell whose middle the drawn model enters is a server obstacle.
	var derived []BuilderModel
	for _, m := range l.Models {
		if m.Volumes == "derived" {
			derived = append(derived, m)
		} else if m.Volumes != "" {
			return l, fmt.Errorf("builder model %s: unknown volumes rule %q", m.ID, m.Volumes)
		}
	}
	if len(derived) > 0 {
		g, err := c.geometry(BuilderLayout{Models: derived})
		if err != nil {
			return l, err
		}
		for _, w := range l.Walk {
			core := BuilderBox{Min: BuilderPoint{w.At.X - builderCore, w.At.Y - builderCore, w.At.Z + builderCoreBottom}, Max: BuilderPoint{w.At.X + builderCore, w.At.Y + builderCore, w.At.Z + builderCoreTop}}
			for _, i := range g.Cells[[2]int{builderFloorDiv(w.At.X, 500), builderFloorDiv(w.At.Y, 500)}] {
				t := g.Tri[i]
				if !t.Opaque || !builderTriangleBox(t.P, core) {
					continue
				}
				owner := strings.SplitN(t.ID, "/", 2)[0]
				l.Bodies = append(l.Bodies, BuilderBody{ID: fmt.Sprintf("%s.volume.%d.%d.%d:%s", owner, w.At.X/500, w.At.Y/500, w.At.Z, strings.TrimPrefix(t.ID, owner+"/")), Block: t.Block, Kind: "ready_volume", Box: BuilderBox{Min: BuilderPoint{w.At.X - 250, w.At.Y - 250, w.At.Z}, Max: BuilderPoint{w.At.X + 250, w.At.Y + 250, w.At.Z + c.BodyHeight}}, Solid: true, Material: "steel"})
				break
			}
		}
	}
	builderOutsetExposedWalls(&l)
	// Reserve all routes, landings, uses and story volumes before cargo RNG runs.
	reserved := builderReservations(l, c.CartLane())
	if err := c.placeVending(&l, vendBlocks, &reserved, seed); err != nil {
		return l, err
	}
	// a retry of the same plan (the previous try could not seat its cargo among the reserved lanes) deals the cargo anew
	cargoName := "cargo"
	if attempts > 1 {
		cargoName = fmt.Sprintf("cargo.%d", attempts)
	}
	cargo := builderStream(seed, cargoName)
	for _, f := range fills {
		if c.Pieces == nil {
			return l, fmt.Errorf("builder cargo without pilot catalog")
		}
		placed := 0
		for tries := 0; placed < f.rule.Count && tries < 1024; tries++ {
			kind := f.rule.Kinds[int(cargo.next()%uint64(len(f.rule.Kinds)))]
			k, ok := c.Pieces.Kind(kind)
			if !ok {
				return l, fmt.Errorf("builder cargo kind %s", kind)
			}
			rot := k.Rotations[int(cargo.next()%uint64(len(k.Rotations)))]
			rr := builderRotatePieceRect(k.Footprint, k, rot)
			if rr.W > f.rule.Area.W || rr.H > f.rule.Area.H {
				continue
			}
			x := f.rule.Area.X + int(cargo.next()%uint64(f.rule.Area.W-rr.W+1))
			y := f.rule.Area.Y + int(cargo.next()%uint64(f.rule.Area.H-rr.H+1))
			b := BuilderBox{Min: BuilderPoint{x * 500, y * 500, f.rule.Height}, Max: BuilderPoint{(x + rr.W) * 500, (y + rr.H) * 500, f.rule.Height + k.Height}}
			clear := true
			for _, r := range reserved {
				if builderOverlap3(b, r) {
					clear = false
					break
				}
			}
			if !clear {
				continue
			}
			for _, m := range l.Models {
				if !slices.Contains(f.rule.Kinds, m.Asset) {
					continue
				}
				a, yes := c.Asset(m.Asset)
				if !yes {
					continue
				}
				q := builderTransformBox(a.Bounds, m.At, m.Rotation)
				q.Min.X -= f.rule.Gap * 500
				q.Min.Y -= f.rule.Gap * 500
				q.Max.X += f.rule.Gap * 500
				q.Max.Y += f.rule.Gap * 500
				if builderOverlap3(b, q) {
					clear = false
					break
				}
			}
			if !clear {
				continue
			}
			m := BuilderModel{ID: fmt.Sprintf("%s.%d", f.rule.ID, placed), Block: f.p.ID, Asset: kind, At: BuilderPoint{x * 500, y * 500, f.rule.Height}, Rotation: rot, Support: builderSurfaceAt(l, BuilderPoint{x*500 + 250, y*500 + 250, f.rule.Height})}
			if m.Support == "" {
				continue
			}
			m.At = builderAdd(m.At, builderPieceOrigin(k, rot))
			l.Models = append(l.Models, m)
			for i, v := range k.Volumes {
				r := builderRotatePieceRect(v.Rect, k, rot)
				l.Bodies = append(l.Bodies, BuilderBody{ID: fmt.Sprintf("%s.volume.%d", m.ID, i), Block: m.Block, Kind: "cargo", Box: BuilderBox{Min: BuilderPoint{(x + r.X) * 500, (y + r.Y) * 500, f.rule.Height + v.Bottom}, Max: BuilderPoint{(x + r.X + r.W) * 500, (y + r.Y + r.H) * 500, f.rule.Height + v.Top}}, Solid: v.Blocks, Support: m.Support, Material: "steel"})
			}
			placed++
		}
		if placed != f.rule.Count {
			return l, builderFail(l, "cargo", f.p.ID, "reserved paths", f.p.At, fmt.Sprintf("bounded cargo search exhausted (%s: %d of %d placed)", f.rule.ID, placed, f.rule.Count))
		}
	}
	slices.SortFunc(l.Models, func(a, b BuilderModel) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	refs := map[string]bool{}
	for _, m := range l.Models {
		if !refs[m.Asset] {
			a, ok := c.Asset(m.Asset)
			if !ok {
				return l, fmt.Errorf("builder model %s: missing evaluated asset %s", m.ID, m.Asset)
			}
			l.Assets = append(l.Assets, a.BuilderAssetRef)
			refs[m.Asset] = true
		}
	}
	slices.SortFunc(l.Assets, func(a, b BuilderAssetRef) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	return l, nil
}
func builderPieceOrigin(k PieceKind, rot int) BuilderPoint {
	switch rot {
	case 90:
		return BuilderPoint{X: k.Footprint.H * 500}
	case 180:
		return BuilderPoint{X: k.Footprint.W * 500, Y: k.Footprint.H * 500}
	case 270:
		return BuilderPoint{Y: k.Footprint.W * 500}
	}
	return BuilderPoint{}
}
func builderBlockOf(l BuilderLayout, surface string) string {
	for _, w := range l.Walk {
		if w.Surface == surface {
			return w.Block
		}
	}
	return ""
}
func builderSurfaceAt(l BuilderLayout, p BuilderPoint) string {
	for _, s := range l.Surfaces {
		if s.Walkable && s.Height == p.Z && s.Rect.Contains(PieceCell{X: p.X / 500, Y: p.Y / 500}) {
			return s.ID
		}
	}
	return ""
}
func builderReservations(l BuilderLayout, width int) []BuilderBox {
	var out []BuilderBox
	for _, u := range l.Uses {
		a, b := u.Approach, u.At
		out = append(out, BuilderBox{Min: BuilderPoint{min(a.X, b.X) - width/2, min(a.Y, b.Y) - width/2, min(a.Z, b.Z)}, Max: BuilderPoint{max(a.X, b.X) + width/2, max(a.Y, b.Y) + width/2, max(a.Z, b.Z) + 1900}})
	}
	for _, b := range l.Reserves {
		out = append(out, b.Box)
	}
	for _, v := range l.Vertical {
		for _, p := range v.Nodes {
			out = append(out, BuilderBox{Min: BuilderPoint{p.X - v.Width/2, p.Y - v.Width/2, p.Z}, Max: BuilderPoint{p.X + v.Width/2, p.Y + v.Width/2, p.Z + v.Headroom}})
		}
	}
	// Graph paths join the matched ports through the centre of each walk region.
	// The same explicit paths are retained and checked; no random fill may take them.
	for _, s := range l.Surfaces {
		if !s.Walkable {
			continue
		}
		x := (s.Rect.X + s.Rect.W/2) * 500
		y := (s.Rect.Y + s.Rect.H/2) * 500
		out = append(out, BuilderBox{Min: BuilderPoint{s.Rect.X * 500, y - width/2, s.Height}, Max: BuilderPoint{(s.Rect.X + s.Rect.W) * 500, y + width/2, s.Height + 1900}}, BuilderBox{Min: BuilderPoint{x - width/2, s.Rect.Y * 500, s.Height}, Max: BuilderPoint{x + width/2, (s.Rect.Y + s.Rect.H) * 500, s.Height + 1900}})
	}
	return out
}

// builderWallSkirt is how far the faces the camera sees (the south and east outer faces of a room's walls, which run 300 mm
// below the floor) stand outside the floor tiles' edge: such a face never lies in the plane of a tile's side face, which
// would fight it (z-fighting at the wall foot). A face against a neighbouring block is not exposed and stays put.
const builderWallSkirt = 20

func builderOutsetExposedWalls(l *BuilderLayout) {
	inside := func(p BuilderPoint, except string) bool {
		for _, b := range l.Bodies {
			if b.ID != except && b.Solid && b.Kind != "floor" && b.Kind != "foundation" && b.Box.Min.X <= p.X && p.X < b.Box.Max.X && b.Box.Min.Y <= p.Y && p.Y < b.Box.Max.Y && b.Box.Min.Z <= p.Z && p.Z < b.Box.Max.Z {
				return true
			}
		}
		for _, s := range l.Surfaces {
			if s.Rect.X*500 <= p.X && p.X < (s.Rect.X+s.Rect.W)*500 && s.Rect.Y*500 <= p.Y && p.Y < (s.Rect.Y+s.Rect.H)*500 && s.Height <= p.Z+200 && p.Z-200 <= s.Height {
				return true
			}
		}
		return false
	}
	// the stretches of a face (along x or y, from..to) with nothing of another block standing against them
	exposed := func(from, to int, along byte, fixed BuilderPoint, self string) [][2]int {
		var out [][2]int
		for t := from; t < to; t += 500 {
			hi := min(t+500, to)
			p := fixed
			if along == 'x' {
				p.X = (t + hi) / 2
			} else {
				p.Y = (t + hi) / 2
			}
			if inside(p, self) {
				continue
			}
			if n := len(out); n > 0 && out[n-1][1] == t {
				out[n-1][1] = hi
			} else {
				out = append(out, [2]int{t, hi})
			}
		}
		return out
	}
	var skirts []BuilderBody
	skirt := func(w BuilderBody, n int, min, max BuilderPoint) {
		skirts = append(skirts, BuilderBody{ID: fmt.Sprintf("%s.skirt.%d", w.ID, n), Block: w.Block, Kind: "wall", Box: BuilderBox{Min: min, Max: max}, Material: w.Material})
	}
	for _, w := range l.Bodies {
		if w.Kind != "wall" || w.Block == "" {
			continue
		}
		north := strings.HasPrefix(w.ID, w.Block+".wall.north.")
		south := strings.HasPrefix(w.ID, w.Block+".wall.south.")
		east := strings.HasPrefix(w.ID, w.Block+".wall.east.")
		if !north && !south && !east {
			continue
		}
		box := w.Box
		probeZ := box.Min.Z + 400 // just above the wall foot, which runs 300 mm below the floor
		top := box.Min.Z + 310    // the skirt covers the tiles' side faces and the foot, up to the floor
		switch {
		case south:
			for i, iv := range exposed(box.Min.X, box.Max.X, 'x', BuilderPoint{0, box.Max.Y + 60, probeZ}, w.ID) {
				hi := iv[1]
				if hi == box.Max.X && !inside(BuilderPoint{box.Max.X + 60, box.Max.Y - 100, probeZ}, w.ID) {
					hi += builderWallSkirt // the room's corner
				}
				skirt(w, i, BuilderPoint{iv[0], box.Max.Y, box.Min.Z}, BuilderPoint{hi, box.Max.Y + builderWallSkirt, top})
			}
		case east:
			// the south wall's end face stands in the same plane: the skirt runs on to the south wall's outer face, where the
			// south wall's own skirt, which takes the corner, begins (the two skirts touch there and never overlap)
			hi := box.Max.Y
			if !inside(BuilderPoint{box.Max.X + 60, box.Max.Y + 100, probeZ}, w.ID) {
				for _, s := range l.Bodies {
					if s.Kind == "wall" && strings.HasPrefix(s.ID, w.Block+".wall.south.") && s.Box.Min.X <= box.Max.X-100 && box.Max.X-100 < s.Box.Max.X &&
						s.Box.Min.Y <= box.Max.Y+100 && box.Max.Y+100 < s.Box.Max.Y {
						hi = s.Box.Max.Y
					}
				}
			}
			for i, iv := range exposed(box.Min.Y, hi, 'y', BuilderPoint{box.Max.X + 60, 0, probeZ}, w.ID) {
				skirt(w, i, BuilderPoint{box.Max.X, iv[0], box.Min.Z}, BuilderPoint{box.Max.X + builderWallSkirt, iv[1], top})
			}
		case north:
			if !inside(BuilderPoint{box.Max.X + 60, box.Min.Y + 100, probeZ}, w.ID) {
				skirt(w, 0, BuilderPoint{box.Max.X, box.Min.Y, box.Min.Z}, BuilderPoint{box.Max.X + builderWallSkirt, box.Max.Y, top})
			}
		}
	}
	l.Bodies = append(l.Bodies, skirts...)
}
