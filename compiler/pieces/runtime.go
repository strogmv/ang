// Package pieces owns deterministic placement; this exact source also ships in the generated behavior kernel.
package pieces

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
)

// PieceSDKLayoutID is the id of the compiled multi-deck layout every pieces level is written as (WriteSDK, pilot_bridge_sdk).
const PieceSDKLayoutID = "example.pilot_bridge"

// PieceBodyPen is the ordinary Life body's disk/rectangle penetration test.
// The builder checks the same body against the same blocked grid squares.
func PieceBodyPen(x, y, x0, y0, x1, y1, r float64) float64 {
	qx, qy := math.Max(x0, math.Min(x, x1)), math.Max(y0, math.Min(y, y1))
	if d := math.Hypot(x-qx, y-qy); d > 0 {
		return r - d
	}
	return r + math.Min(math.Min(x-x0, x1-x), math.Min(y-y0, y1-y))
}

// PieceSegmentBoxHit is shared with DeckVolume's exact 3D AI/light ray.
func PieceSegmentBoxHit(a, b, low, high [3]float64) bool {
	start, end := 0.0, 1.0
	for axis := range a {
		d := b[axis] - a[axis]
		if d == 0 {
			if a[axis] < low[axis] || a[axis] > high[axis] {
				return false
			}
			continue
		}
		near, far := (low[axis]-a[axis])/d, (high[axis]-a[axis])/d
		if near > far {
			near, far = far, near
		}
		start, end = math.Max(start, near), math.Min(end, far)
		if start > end {
			return false
		}
	}
	return true
}

type PieceCell struct {
	X int `json:"x"`
	Y int `json:"y"`
}
type PieceRect struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func (r PieceRect) Contains(p PieceCell) bool {
	return p.X >= r.X && p.Y >= r.Y && p.X < r.X+r.W && p.Y < r.Y+r.H
}

type PieceVolume struct {
	Rect   PieceRect `json:"rect"`
	Bottom int       `json:"bottom_mm"`
	Top    int       `json:"top_mm"`
	Blocks bool      `json:"blocks_movement"`
}
type PiecePaint struct {
	Rotation int    `json:"rotation"`
	Color    string `json:"color"`
	Depth    string `json:"depth"`
	Normal   string `json:"normal"`
	Mask     string `json:"mask"`
}
type PieceEdge struct {
	Side    string   `json:"side"`
	Points  [][3]int `json:"points_mm"`
	Profile string   `json:"profile"`
}
type PieceBudget struct {
	Class     string `json:"class"`
	Triangles int    `json:"triangles"`
	Texture   int    `json:"texture_size"`
	Disk      int    `json:"disk_bytes"`
	VRAM      int    `json:"vram_bytes"`
}
type PieceKind struct {
	ID        string            `json:"id"`
	Model     string            `json:"model"`
	Layer     string            `json:"layer"`
	Footprint PieceRect         `json:"footprint"`
	Height    int               `json:"height_mm"`
	Mass      int               `json:"mass_g"`
	Rotations []int             `json:"rotations"`
	Volumes   []PieceVolume     `json:"volumes"`
	Cover     [4]int            `json:"cover"`
	Passable  bool              `json:"passable"`
	Paint     []PiecePaint      `json:"paint"`
	TextSlots []json.RawMessage `json:"text_slots"`
	Edges     []PieceEdge       `json:"edges"`
	Budget    PieceBudget       `json:"budget"`
	Reason    string            `json:"reason"`
	// Layer "lower": a floor below the base floor (a service landing). It is never in the terrain and never blocks; its
	// walking surface is LevelMM below the base floor and Rail is the height of the guard around its free edges.
	LevelMM int `json:"level_mm,omitempty"`
	Rail    int `json:"rail_mm,omitempty"`
	// Access is the passport of a ladder or spiral stair, Guard marks a guard rail along a floor edge (access.go).
	Access *PieceAccess `json:"access,omitempty"`
	Guard  *PieceGuard  `json:"guard,omitempty"`
	// WallSide: the side (piece frame) of a landing where the bank wall stands; WallBottom: a retaining wall piece goes down to this
	// height (negative, under the base floor). The SDK of the level gets the landing as a deck on consoles anchored to the wall.
	WallSide   string `json:"wall_side,omitempty"`
	WallBottom int    `json:"wall_bottom_mm,omitempty"`
}
type PiecePlaced struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"`
	At       PieceCell `json:"at"`
	Rotation int       `json:"rotation"`
	Reason   string    `json:"reason"`
}
type PieceFloorRule struct {
	Rect  PieceRect `json:"rect"`
	Kinds []string  `json:"kinds"`
}
type PieceCluster struct {
	Kinds       []string  `json:"kinds"`
	Count       int       `json:"count"`
	Area        PieceRect `json:"area"`
	Gap         int       `json:"gap_cells"`
	MaxAttempts int       `json:"max_attempts"`
}
type PieceHostile struct {
	ID      string    `json:"id"`
	Profile string    `json:"profile"`
	At      PieceCell `json:"at"`
}
type PieceLevel struct {
	Hostiles []PieceHostile   `json:"hostiles"`
	ID       string           `json:"id"`
	Seed     uint64           `json:"seed"`
	Width    int              `json:"width"`
	Depth    int              `json:"depth"`
	Fog      int              `json:"fog_band_cells"`
	Floors   []PieceFloorRule `json:"floors"`
	Fixed    []PiecePlaced    `json:"fixed"`
	Clusters []PieceCluster   `json:"clusters"`
	Route    PieceRect        `json:"route"`
	Spawn    PieceCell        `json:"spawn"`
	Goal     PieceCell        `json:"goal"`
	Budget   PieceBudget      `json:"budget"`
}
type PieceCoverRule struct {
	Probe int   `json:"probe_cells"`
	Rays  []int `json:"rays_mm"`
	Half  int   `json:"half_rays"`
	Full  int   `json:"full_rays"`
}
type PieceCatalog struct {
	Grid        int              `json:"grid_mm"`
	AccessRules PieceAccessRules `json:"access_rules"`
	Kinds       []PieceKind      `json:"kinds"`
	Levels      []PieceLevel     `json:"levels"`
}
type PieceLayout struct {
	Level     string        `json:"level"`
	Seed      uint64        `json:"seed"`
	Pieces    []PiecePlaced `json:"pieces"`
	Obstacles []PieceVolume `json:"obstacles"`
	Terrain   []string      `json:"terrain"`
	Triangles int           `json:"triangles"`
	Disk      int           `json:"disk_bytes"`
	VRAM      int           `json:"vram_bytes"`
}

// PieceCoverClass is shared with DeckVolume.CombatCoverSides. The CUE owns all thresholds.
func PieceCoverClass(hits, half, full int) int {
	if hits >= full {
		return 2
	}
	if hits >= half {
		return 1
	}
	return 0
}
func (c PieceCatalog) Kind(id string) (PieceKind, bool) {
	for _, k := range c.Kinds {
		if k.ID == id {
			return k, true
		}
	}
	return PieceKind{}, false
}
func (c PieceCatalog) Level(id string) (PieceLevel, bool) {
	for _, l := range c.Levels {
		if l.ID == id {
			return l, true
		}
	}
	return PieceLevel{}, false
}
func PieceRotateRect(r PieceRect, k PieceKind, rotation int) PieceRect {
	w, h := k.Footprint.W, k.Footprint.H
	switch rotation {
	case 90:
		return PieceRect{h - r.Y - r.H, r.X, r.H, r.W}
	case 180:
		return PieceRect{w - r.X - r.W, h - r.Y - r.H, r.W, r.H}
	case 270:
		return PieceRect{r.Y, w - r.X - r.W, r.H, r.W}
	}
	return r
}

// PieceProbeCover is the existing three-ray cover rule, shared by ANG's kind check and DeckVolume's live grid.
func PieceProbeCover(probes int, rays []int, half, full int, occludes func(step, z int) bool) int {
	hits := 0
	for _, z := range rays {
		for step := 1; step <= probes; step++ {
			if occludes(step, z) {
				hits++
				break
			}
		}
	}
	return PieceCoverClass(hits, half, full)
}
func PieceDerivedCover(k PieceKind, r PieceCoverRule) [4]int {
	var out [4]int
	for side := range 4 {
		n := k.Footprint.H
		if side == 1 || side == 3 {
			n = k.Footprint.W
		}
		lowest := 2
		for p := 0; p < n; p++ {
			value := PieceProbeCover(r.Probe, r.Rays, r.Half, r.Full, func(step, z int) bool {
				at := PieceCell{}
				switch side {
				case 0:
					at = PieceCell{k.Footprint.W - step, p}
				case 1:
					at = PieceCell{p, k.Footprint.H - step}
				case 2:
					at = PieceCell{step - 1, p}
				case 3:
					at = PieceCell{p, step - 1}
				}
				for _, v := range k.Volumes {
					if v.Blocks && z >= v.Bottom && z <= v.Top && v.Rect.Contains(at) {
						return true
					}
				}
				return false
			})
			lowest = min(lowest, value)
		}
		out[side] = lowest
	}
	return out
}

func (c PieceCatalog) Validate(r PieceCoverRule) error {
	if c.Grid != 500 || r.Probe < 1 || r.Probe > 3 || len(r.Rays) != 3 || r.Half < 1 || r.Full <= r.Half || r.Full > 3 {
		return errors.New("pieces: invalid grid or combat cover rule")
	}
	seen := map[string]bool{}
	for _, k := range c.Kinds {
		if seen[k.ID] || k.ID == "" || k.Reason == "" || k.Model == "" {
			return fmt.Errorf("pieces: missing/duplicate kind %q", k.ID)
		}
		seen[k.ID] = true
		if k.Footprint.X != 0 || k.Footprint.Y != 0 || k.Footprint.W < 1 || k.Footprint.H < 1 || len(k.Rotations) == 0 || k.Height < 1 {
			return fmt.Errorf("pieces %s: footprint off shared grid", k.ID)
		}
		limit := map[string]int{"small": 1500, "medium": 5000, "large": 15000}[k.Budget.Class]
		if limit == 0 || k.Budget.Triangles < 1 || k.Budget.Triangles > limit || k.Budget.Texture < 1 || k.Budget.Texture > 4096 || k.Budget.Disk < 0 || k.Budget.VRAM < 0 {
			return fmt.Errorf("pieces %s: budget", k.ID)
		}
		block := false
		for _, v := range k.Volumes {
			if v.Rect.W < 1 || v.Rect.H < 1 || v.Rect.X < 0 || v.Rect.Y < 0 || v.Rect.X+v.Rect.W > k.Footprint.W || v.Rect.Y+v.Rect.H > k.Footprint.H || v.Top <= v.Bottom || v.Top > k.Height {
				return fmt.Errorf("pieces %s: collision volume", k.ID)
			}
			block = block || (v.Blocks && v.Top > 0)
		}
		if k.Passable == block {
			return fmt.Errorf("pieces %s: passability differs from volumes", k.ID)
		}
		if got := PieceDerivedCover(k, r); got != k.Cover {
			return fmt.Errorf("pieces %s: declared cover %v differs from collision-derived %v", k.ID, k.Cover, got)
		}
		if err := c.validateAccessKind(k); err != nil {
			return err
		}
		rots := map[int]bool{}
		for _, rot := range k.Rotations {
			if rot%90 != 0 || rot < 0 || rot > 270 || rots[rot] {
				return fmt.Errorf("pieces %s: rotation", k.ID)
			}
			rots[rot] = true
			count := 0
			for _, p := range k.Paint {
				if p.Rotation == rot {
					count++
				}
			}
			if count != 1 {
				return fmt.Errorf("pieces %s: paint slot for rotation %d", k.ID, rot)
			}
		}
		for _, e := range k.Edges {
			if len(e.Points) < 2 || e.Profile == "" {
				return fmt.Errorf("pieces %s: seam", k.ID)
			}
			for _, p := range e.Points {
				switch e.Side {
				case "north":
					if p[1] != 0 {
						return fmt.Errorf("pieces %s: north seam", k.ID)
					}
				case "south":
					if p[1] != k.Footprint.H*c.Grid {
						return fmt.Errorf("pieces %s: south seam", k.ID)
					}
				case "west":
					if p[0] != 0 {
						return fmt.Errorf("pieces %s: west seam", k.ID)
					}
				case "east":
					if p[0] != k.Footprint.W*c.Grid {
						return fmt.Errorf("pieces %s: east seam", k.ID)
					}
				default:
					return fmt.Errorf("pieces %s: seam side", k.ID)
				}
			}
		}
	}
	// Same edge family must meet with equal heights and matching relative points, including floor variants.
	families := map[string][][2]int{}
	for _, k := range c.Kinds {
		for _, e := range k.Edges {
			points := [][2]int{}
			for _, p := range e.Points {
				a := p[0]
				if e.Side == "east" || e.Side == "west" {
					a = p[1]
				}
				points = append(points, [2]int{a, p[2]})
			}
			key := e.Profile
			if old, ok := families[key]; ok && !slices.Equal(old, points) {
				return fmt.Errorf("pieces %s: seam %s points/heights do not match", k.ID, key)
			}
			families[key] = points
		}
	}
	levelIDs := map[string]bool{}
	for _, l := range c.Levels {
		if l.ID == "" || levelIDs[l.ID] {
			return fmt.Errorf("pieces: duplicate/empty level %q", l.ID)
		}
		levelIDs[l.ID] = true
		if _, err := c.Place(l.ID, l.Seed); err != nil {
			return err
		}
	}
	return nil
}

// SplitMix64: stable integer arithmetic, independent of Go's library RNG and map iteration.
func pieceDraw(seed *uint64, n int) int {
	*seed += 0x9e3779b97f4a7c15
	z := *seed
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	z ^= z >> 31
	return int(z % uint64(n))
}

// pieceStream gives each purpose its own sequence of the same seed (plan, floor variants, cargo, paint): adding a draw
// to one purpose never moves another. The name is folded in with FNV-1a, then one SplitMix64 round.
func pieceStream(seed uint64, name string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(name); i++ {
		h = (h ^ uint64(name[i])) * 1099511628211
	}
	z := seed + h + 0x9e3779b97f4a7c15
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}
func (c PieceCatalog) Place(id string, seed uint64) (PieceLayout, error) {
	l, ok := c.Level(id)
	if !ok {
		return PieceLayout{}, fmt.Errorf("pieces: unknown level %s", id)
	}
	out := PieceLayout{Level: id, Seed: seed, Pieces: []PiecePlaced{}, Obstacles: []PieceVolume{}}
	if l.Width < 1 || l.Depth < 1 || l.Route.W < 2 || l.Route.H < 2 || l.Fog < 1 {
		return out, errors.New("pieces: level dimensions/one combat cell route/fog")
	}
	floor := map[PieceCell]bool{}
	occupied := map[PieceCell]bool{}
	floorRNG := pieceStream(seed, "floor")
	cargoRNG := pieceStream(seed, "cargo")
	unique := map[string]bool{}
	ids := map[string]bool{}
	var lowers []PieceLower
	appendPiece := func(p PiecePlaced) error {
		k, ok := c.Kind(p.Kind)
		if !ok || !slices.Contains(k.Rotations, p.Rotation) || ids[p.ID] {
			return fmt.Errorf("pieces: invalid instance %s", p.ID)
		}
		bounds := PieceRotateRect(k.Footprint, k, p.Rotation)
		bounds.X = p.At.X
		bounds.Y = p.At.Y
		if bounds.X < l.Fog || bounds.Y < l.Fog || bounds.X+bounds.W > l.Width-l.Fog || bounds.Y+bounds.H > l.Depth-l.Fog {
			return fmt.Errorf("pieces %s: outside interior/fog margin", p.ID)
		}
		if k.Layer == "lower" {
			lowers = append(lowers, PieceLower{ID: p.ID, Rect: bounds, Level: k.LevelMM, Rail: k.Rail})
		} else if k.Layer != "floor" {
			for y := bounds.Y; y < bounds.Y+bounds.H; y++ {
				for x := bounds.X; x < bounds.X+bounds.W; x++ {
					at := PieceCell{x, y}
					if !floor[at] {
						return fmt.Errorf("pieces %s: unsupported footprint", p.ID)
					}
					if k.Layer == "prop" && (occupied[at] || l.Route.Contains(at)) {
						return fmt.Errorf("pieces %s: prop on obstacle or crossing", p.ID)
					}
				}
			}
		}
		ids[p.ID] = true
		out.Pieces = append(out.Pieces, p)
		out.Triangles += k.Budget.Triangles
		if !unique[k.ID] {
			out.Disk += k.Budget.Disk
			out.VRAM += k.Budget.VRAM
			unique[k.ID] = true
		}
		for _, v := range k.Volumes {
			if k.Layer == "lower" {
				break // on its own floor, below the base: the SDK gets them as obstacles of the landing's deck (serviceDecks)
			}
			v.Rect = PieceRotateRect(v.Rect, k, p.Rotation)
			v.Rect.X += p.At.X
			v.Rect.Y += p.At.Y
			out.Obstacles = append(out.Obstacles, v)
			if v.Blocks && v.Top > 0 {
				for y := v.Rect.Y; y < v.Rect.Y+v.Rect.H; y++ {
					for x := v.Rect.X; x < v.Rect.X+v.Rect.W; x++ {
						occupied[PieceCell{x, y}] = true
					}
				}
			}
		}
		return nil
	}
	for i, f := range l.Floors {
		if len(f.Kinds) == 0 {
			return out, errors.New("pieces: empty floor palette")
		}
		k, ok := c.Kind(f.Kinds[0])
		if !ok {
			return out, errors.New("pieces: missing floor kind")
		}
		w, h := k.Footprint.W, k.Footprint.H
		if f.Rect.W%w != 0 || f.Rect.H%h != 0 {
			return out, errors.New("pieces: floor tiles off shared grid")
		}
		for y := f.Rect.Y; y < f.Rect.Y+f.Rect.H; y += h {
			for x := f.Rect.X; x < f.Rect.X+f.Rect.W; x += w {
				kind := f.Kinds[pieceDraw(&floorRNG, len(f.Kinds))]
				other, ok := c.Kind(kind)
				if !ok || other.Footprint != k.Footprint {
					return out, errors.New("pieces: incompatible floor variants")
				}
				if err := appendPiece(PiecePlaced{fmt.Sprintf("floor.%d.%d.%d", i, x, y), kind, PieceCell{x, y}, 0, "Supported hall landing or bridge deck; maintained by Bronze cargo service."}); err != nil {
					return out, err
				}
				for yy := y; yy < y+h; yy++ {
					for xx := x; xx < x+w; xx++ {
						floor[PieceCell{xx, yy}] = true
					}
				}
			}
		}
	}
	for _, p := range l.Fixed {
		if err := appendPiece(p); err != nil {
			return out, err
		}
	}
	clear := func(rect PieceRect, gap int) bool {
		for y := rect.Y - gap; y < rect.Y+rect.H+gap; y++ {
			for x := rect.X - gap; x < rect.X+rect.W+gap; x++ {
				p := PieceCell{x, y}
				inside := rect.Contains(p)
				if occupied[p] || inside && (!floor[p] || l.Route.Contains(p) || x < l.Fog || y < l.Fog || x >= l.Width-l.Fog || y >= l.Depth-l.Fog) {
					return false
				}
			}
		}
		return true
	}
	for i, cluster := range l.Clusters {
		if cluster.Count < 0 || len(cluster.Kinds) == 0 || cluster.Area.W < 1 || cluster.Area.H < 1 || cluster.MaxAttempts < 1 {
			return out, errors.New("pieces: invalid cargo rule")
		}
		for j := 0; j < cluster.Count; j++ {
			placed := false
			for attempt := 0; attempt < cluster.MaxAttempts; attempt++ {
				kind := cluster.Kinds[j%len(cluster.Kinds)]
				k, ok := c.Kind(kind)
				if !ok {
					return out, errors.New("pieces: unknown cargo kind")
				}
				rot := k.Rotations[pieceDraw(&cargoRNG, len(k.Rotations))]
				rect := PieceRotateRect(k.Footprint, k, rot)
				if rect.W > cluster.Area.W || rect.H > cluster.Area.H {
					continue
				}
				rect.X = cluster.Area.X + pieceDraw(&cargoRNG, cluster.Area.W-rect.W+1)
				rect.Y = cluster.Area.Y + pieceDraw(&cargoRNG, cluster.Area.H-rect.H+1)
				if !clear(rect, cluster.Gap) {
					continue
				}
				p := PiecePlaced{fmt.Sprintf("cargo.%d.%d", i, j), kind, PieceCell{rect.X, rect.Y}, rot, "Sealed standard cargo staged by the Bronze transfer crew for pickup; outside the walking lane."}
				if err := appendPiece(p); err != nil {
					return out, err
				}
				placed = true
				break
			}
			if !placed {
				return out, fmt.Errorf("pieces: cargo rule %d cannot place item %d without blocking route", i, j)
			}
		}
	}
	if err := c.checkAccessPlaced(out, floor, occupied, lowers); err != nil {
		return out, err
	}
	// Union shared rail/post volumes before the ordinary SDK sees them. No duplicate physical obstacle occupies a cell.
	cells := map[PieceCell][]PieceVolume{}
	for _, v := range out.Obstacles {
		for y := v.Rect.Y; y < v.Rect.Y+v.Rect.H; y++ {
			for x := v.Rect.X; x < v.Rect.X+v.Rect.W; x++ {
				key := PieceCell{x, y}
				part := v
				part.Rect = PieceRect{x, y, 1, 1}
				cells[key] = append(cells[key], part)
			}
		}
	}
	out.Obstacles = []PieceVolume{}
	for y := 0; y < l.Depth; y++ {
		for x := 0; x < l.Width; x++ {
			volumes := cells[PieceCell{x, y}]
			slices.SortFunc(volumes, func(a, b PieceVolume) int {
				if a.Bottom != b.Bottom {
					return a.Bottom - b.Bottom
				}
				return a.Top - b.Top
			})
			merged := []PieceVolume{}
			for _, v := range volumes {
				n := len(merged)
				if n > 0 && merged[n-1].Blocks == v.Blocks && v.Bottom <= merged[n-1].Top {
					merged[n-1].Top = max(merged[n-1].Top, v.Top)
				} else {
					merged = append(merged, v)
				}
			}
			out.Obstacles = append(out.Obstacles, merged...)
		}
	}
	for y := 0; y < l.Depth; y++ {
		row := make([]byte, l.Width)
		for x := range row {
			p := PieceCell{x, y}
			row[x] = ' '
			if floor[p] {
				row[x] = '.'
			}
			if occupied[p] && floor[p] {
				row[x] = '#'
			}
		}
		out.Terrain = append(out.Terrain, string(row))
	}
	for y := l.Route.Y; y < l.Route.Y+l.Route.H; y++ {
		for x := l.Route.X; x < l.Route.X+l.Route.W; x++ {
			if !floor[PieceCell{x, y}] || occupied[PieceCell{x, y}] {
				return out, errors.New("pieces: reserved crossing is blocked")
			}
		}
	}
	foeIDs := map[string]bool{}
	for _, foe := range l.Hostiles {
		if foe.ID == "" || foe.Profile == "" || foeIDs[foe.ID] || foe.At.Y < 0 || foe.At.Y >= len(out.Terrain) || foe.At.X < 0 || foe.At.X >= len(out.Terrain[foe.At.Y]) || out.Terrain[foe.At.Y][foe.At.X] != '.' {
			return out, fmt.Errorf("pieces: invalid development hostile %s", foe.ID)
		}
		foeIDs[foe.ID] = true
	}
	if !PieceRouteExists(out, l.Spawn, l.Goal) {
		return out, errors.New("pieces: no crossing")
	}
	if out.Disk > min(l.Budget.Disk, 50*1024*1024) || out.VRAM > min(l.Budget.VRAM, 128*1024*1024) || out.Triangles > l.Budget.Triangles {
		return out, fmt.Errorf("pieces: level budget triangles=%d disk=%d vram=%d", out.Triangles, out.Disk, out.VRAM)
	}
	return out, nil
}
func PieceRouteExists(l PieceLayout, start, goal PieceCell) bool {
	valid := func(p PieceCell) bool {
		return p.Y >= 0 && p.Y < len(l.Terrain) && p.X >= 0 && p.X < len(l.Terrain[p.Y]) && l.Terrain[p.Y][p.X] == '.'
	}
	if !valid(start) || !valid(goal) {
		return false
	}
	seen := map[PieceCell]bool{start: true}
	q := []PieceCell{start}
	for len(q) > 0 {
		p := q[0]
		q = q[1:]
		if p == goal {
			return true
		}
		for _, d := range []PieceCell{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
			n := PieceCell{p.X + d.X, p.Y + d.Y}
			if n.Y >= 0 && n.Y < len(l.Terrain) && n.X >= 0 && n.X < len(l.Terrain[n.Y]) && l.Terrain[n.Y][n.X] == '.' && !seen[n] {
				seen[n] = true
				q = append(q, n)
			}
		}
	}
	return false
}
