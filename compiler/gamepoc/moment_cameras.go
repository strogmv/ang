package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	"cuelang.org/go/cue"
)

// MomentCamera is one entry of world.moment_cameras (content/world/moment_cameras.cue, rally view 11.12): a perspective point
// of view inside a place that the game uses for one moment instead of its orthographic camera. Authored in the level's plan
// metres (x east, y plan row, up over the floor) with a look-at point and a 36 mm-width lens; presentation only, so it goes to
// the client (presentation.json "moment_cameras") and never into the server's world (json:"-" on Compiled).
type MomentCamera struct {
	ID          string             `json:"id"`
	LevelID     string             `json:"level_id"`
	Why         string             `json:"why"`
	Position    MomentPoint        `json:"position"`
	LookAt      MomentPoint        `json:"look_at"`
	FocalMM     float64            `json:"focal_mm"`
	NearM       float64            `json:"near_m"`
	FarM        float64            `json:"far_m"`
	KeepInView  []MomentKeepPoint  `json:"keep_in_view"`
	FrameRight  float64            `json:"frame_right"`
	SmallScreen *MomentSmallScreen `json:"small_screen,omitempty"`
	Enter       MomentCut          `json:"enter"`
	Leave       MomentCut          `json:"leave"`
}

// MomentPoint: plan metres of the level (x east, y plan row, Up over the level's floor).
type MomentPoint struct {
	X  float64 `json:"x_m"`
	Y  float64 `json:"y_m"`
	Up float64 `json:"up_m"`
}

// MomentKeepPoint is a point of the world that must stay in the picture left of the dialogue column.
type MomentKeepPoint struct {
	Name string      `json:"name"`
	At   MomentPoint `json:"at"`
}

// MomentSmallScreen overrides the camera for a window not higher than camera_frame.small_screen.max_height_px.
type MomentSmallScreen struct {
	Position *MomentPoint `json:"position,omitempty"`
	LookAt   *MomentPoint `json:"look_at,omitempty"`
	FocalMM  *float64     `json:"focal_mm,omitempty"`
}

// MomentCut: how a camera is entered or left: "cut" (a straight cut) or "dip" (through black, DipS seconds).
type MomentCut struct {
	Kind string  `json:"kind"`
	DipS float64 `json:"dip_s"`
}

var momentID = regexp.MustCompile(`^moment\.[a-z0-9_]+(\.[a-z0-9_]+)+$`)

const (
	// the sensor width the lens is quoted on (full frame), mm
	momentSensorWidthMM = 36.0
	// the two picture shapes the camera must frame: the full screen and the Steam Deck's
	momentAspectFull  = 16.0 / 9.0
	momentAspectSmall = 16.0 / 10.0
	// the bounds of a camera's height over the floor (a person's eyes to a gallery's rail), m
	momentMinUpM = 0.3
	momentMaxUpM = 6.0
	// a keep-in-view point is a margin inside the picture's other three edges
	momentEdgeMargin = 0.01
)

func readMomentCameras(world cue.Value, c Compiled) ([]MomentCamera, error) {
	v := world.LookupPath(cue.ParsePath("moment_cameras"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.moment_cameras: %w", err)
	}
	var out []MomentCamera
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("world.moment_cameras: %w", err)
	}
	var life struct {
		Locations map[string]json.RawMessage `json:"locations"`
	}
	if len(c.Life) > 0 {
		if err := json.Unmarshal(c.Life, &life); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	for i := range out {
		m := &out[i]
		if seen[m.ID] {
			return nil, fmt.Errorf("world.moment_cameras: %s twice", m.ID)
		}
		seen[m.ID] = true
		if _, ok := life.Locations[m.LevelID]; !ok {
			return nil, fmt.Errorf("world.moment_cameras %s: unknown level %s", m.ID, m.LevelID)
		}
		// a painted level's plate (and its corners) is drawn for the orthographic camera; a perspective view would show it wrong
		if c.PaintedLocation != nil {
			for _, l := range c.PaintedLocation.Levels {
				if l.LevelID == m.LevelID && l.Picture != "none" {
					return nil, fmt.Errorf("world.moment_cameras %s: level %s is drawn as a painted plate for the orthographic camera; a moment camera cannot look at it", m.ID, m.LevelID)
				}
			}
			for _, k := range c.PaintedLocation.Corners {
				if k.LevelID == m.LevelID {
					return nil, fmt.Errorf("world.moment_cameras %s: level %s has painted corners for the orthographic camera; a moment camera cannot look at it", m.ID, m.LevelID)
				}
			}
		}
		layout := exitZoneLayout(c, m.LevelID)
		if layout == nil {
			return nil, fmt.Errorf("world.moment_cameras %s: level %s has no plan layout to check the camera against", m.ID, m.LevelID)
		}
		planW, planD, rows := layout.Width, layout.Depth, []int{0}
		if nav := layout.Navigation; nav != nil {
			// multi-deck: the terrain is the navigation plane; a walkable surface's plan cell (x, y) is terrain row NavRow+y
			planW, planD, rows = nav.PlanWidth, nav.PlanDepth, nil
			for _, s := range nav.Surfaces {
				if s.Walkable && s.NavRow >= 0 {
					rows = append(rows, s.NavRow)
				}
			}
		}
		if err := m.validate(layout.CellMeters, planW, planD, layout.Terrain, layout.WalkableGlyphs, rows); err != nil {
			return nil, fmt.Errorf("world.moment_cameras %s: %w", m.ID, err)
		}
	}
	return out, nil
}

func finiteNum(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// validate: the numbers' ranges, the camera inside the level (on a walkable cell of a planar level; inside the plan of a multi-deck
// one), the look-at inside the plan, the keep-in-view points inside the picture left of the column at both picture shapes.
func (m MomentCamera) validate(cell float64, width, depth int, terrain, walkable []string, navRows []int) error {
	if !momentID.MatchString(m.ID) {
		return fmt.Errorf("id %q: want moment.<scene>.<view>", m.ID)
	}
	if strings.TrimSpace(m.Why) == "" {
		return fmt.Errorf("say why: the frame and the moment it serves")
	}
	if !finiteNum(m.FocalMM) || m.FocalMM < 18 || m.FocalMM > 85 {
		return fmt.Errorf("focal_mm %v: 18..85 (36 mm sensor width equivalent)", m.FocalMM)
	}
	if !finiteNum(m.NearM) || m.NearM <= 0 || m.NearM > 1 || !finiteNum(m.FarM) || m.FarM < 20 || m.FarM > 500 || m.NearM >= m.FarM {
		return fmt.Errorf("near_m %v / far_m %v: 0 < near <= 1, 20 <= far <= 500", m.NearM, m.FarM)
	}
	if m.FrameRight <= 0 || m.FrameRight > 1 {
		return fmt.Errorf("frame_right %v: a share of the width, 0..1", m.FrameRight)
	}
	for _, cut := range []struct {
		name string
		c    MomentCut
	}{{"enter", m.Enter}, {"leave", m.Leave}} {
		switch cut.c.Kind {
		case "cut":
			if cut.c.DipS != 0 {
				return fmt.Errorf("%s: a straight cut has no dip_s", cut.name)
			}
		case "dip":
			if cut.c.DipS <= 0 || cut.c.DipS > 1.5 {
				return fmt.Errorf("%s: dip_s %v: 0 < dip_s <= 1.5 s", cut.name, cut.c.DipS)
			}
		default:
			return fmt.Errorf("%s: kind %q is neither cut nor dip", cut.name, cut.c.Kind)
		}
	}
	if cell <= 0 || width <= 0 || depth <= 0 {
		return fmt.Errorf("the level has no plan size")
	}
	for _, name := range []string{"base", "small"} {
		cam, err := m.resolved(name == "small")
		if err != nil {
			return err
		}
		label := name + " screen"
		if name == "small" && m.SmallScreen == nil {
			continue // the same camera: checked once at 16:9, and below at 16:10
		}
		if err := checkMomentPlace(cam, cell, width, depth, terrain, walkable, navRows); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
	}
	for _, shape := range []struct {
		name   string
		small  bool
		aspect float64
	}{{"16:9", false, momentAspectFull}, {"16:10", true, momentAspectSmall}} {
		cam, err := m.resolved(shape.small)
		if err != nil {
			return err
		}
		for _, k := range m.KeepInView {
			u, vv, ok := cam.project(k.At, shape.aspect)
			if !ok {
				return fmt.Errorf("%s: %q is behind the camera", shape.name, k.Name)
			}
			if u < momentEdgeMargin || u > m.FrameRight || vv < momentEdgeMargin || vv > 1-momentEdgeMargin {
				return fmt.Errorf("%s: %q lands at u %.3f, v %.3f; it must stay in u %.2f..%.3f (left of the dialogue column) and v %.2f..%.2f",
					shape.name, k.Name, u, vv, momentEdgeMargin, m.FrameRight, momentEdgeMargin, 1-momentEdgeMargin)
			}
		}
	}
	return nil
}

// ResolvedMoment is the camera a screen really uses: the base one with the small screen's overrides laid on top.
type ResolvedMoment struct {
	Position MomentPoint
	LookAt   MomentPoint
	FocalMM  float64
}

func (m MomentCamera) resolved(small bool) (ResolvedMoment, error) {
	r := ResolvedMoment{Position: m.Position, LookAt: m.LookAt, FocalMM: m.FocalMM}
	if small && m.SmallScreen != nil {
		if p := m.SmallScreen.Position; p != nil {
			r.Position = *p
		}
		if p := m.SmallScreen.LookAt; p != nil {
			r.LookAt = *p
		}
		if f := m.SmallScreen.FocalMM; f != nil {
			r.FocalMM = *f
		}
	}
	if !finiteNum(r.FocalMM) || r.FocalMM < 18 || r.FocalMM > 85 {
		return r, fmt.Errorf("focal_mm %v: 18..85", r.FocalMM)
	}
	d := vec3{r.LookAt.X - r.Position.X, r.LookAt.Up - r.Position.Up, -(r.LookAt.Y - r.Position.Y)}
	if d.length() < 1 {
		return r, fmt.Errorf("look_at is within a metre of the position")
	}
	if math.Hypot(d.x, d.z) < 0.5 {
		return r, fmt.Errorf("the camera looks nearly straight up or down: no roll-free aim")
	}
	return r, nil
}

func checkMomentPlace(r ResolvedMoment, cell float64, width, depth int, terrain, walkable []string, navRows []int) error {
	inPlan := func(p MomentPoint) bool {
		return p.X >= 0 && p.Y >= 0 && p.X < float64(width)*cell && p.Y < float64(depth)*cell
	}
	if !inPlan(r.Position) {
		return fmt.Errorf("position (%.2f, %.2f) is outside the level's plan %.1f x %.1f m", r.Position.X, r.Position.Y, float64(width)*cell, float64(depth)*cell)
	}
	if !inPlan(r.LookAt) {
		return fmt.Errorf("look_at (%.2f, %.2f) is outside the level's plan", r.LookAt.X, r.LookAt.Y)
	}
	if r.Position.Up < momentMinUpM || r.Position.Up > momentMaxUpM {
		return fmt.Errorf("position up_m %.2f: %.1f..%.1f m over the floor", r.Position.Up, momentMinUpM, momentMaxUpM)
	}
	if r.LookAt.Up < 0 || r.LookAt.Up > 20 {
		return fmt.Errorf("look_at up_m %.2f: 0..20", r.LookAt.Up)
	}
	if len(navRows) == 0 {
		return fmt.Errorf("the level has no walkable surface to stand a camera on")
	}
	col, row := int(r.Position.X/cell), int(r.Position.Y/cell)
	glyph := "?"
	for _, base := range navRows {
		if base+row >= len(terrain) {
			continue
		}
		line := []rune(terrain[base+row])
		if col >= len(line) {
			continue
		}
		glyph = string(line[col])
		for _, w := range walkable {
			if w == glyph {
				return nil
			}
		}
	}
	return fmt.Errorf("position (%.2f, %.2f) stands on %q, not on a walkable floor cell (%v): a camera is somebody's place in the room", r.Position.X, r.Position.Y, glyph, walkable)
}

type vec3 struct{ x, y, z float64 }

func (a vec3) sub(b vec3) vec3      { return vec3{a.x - b.x, a.y - b.y, a.z - b.z} }
func (a vec3) dot(b vec3) float64   { return a.x*b.x + a.y*b.y + a.z*b.z }
func (a vec3) length() float64      { return math.Sqrt(a.dot(a)) }
func (a vec3) scale(k float64) vec3 { return vec3{a.x * k, a.y * k, a.z * k} }
func (a vec3) cross(b vec3) vec3 {
	return vec3{a.y*b.z - a.z*b.y, a.z*b.x - a.x*b.z, a.x*b.y - a.y*b.x}
}
func (a vec3) unit() vec3 { return a.scale(1 / a.length()) }

// godotPoint maps plan metres to the client's world: X east, Y up (the floor's height added by the client), Z = -plan y.
// floorM is added to up (the level's floor height, metres).
func godotPoint(p MomentPoint, floorM float64) vec3 { return vec3{p.X, floorM + p.Up, -p.Y} }

func (r ResolvedMoment) hfovRad() float64 { return 2 * math.Atan(momentSensorWidthMM/2/r.FocalMM) }

// project returns where a plan point lands in the picture (u from the left, v from the top, both 0..1) for the given aspect, with
// Godot's look_at(target, UP) basis and a horizontal field of view (keep_aspect = KEEP_WIDTH). ok is false behind the camera.
func (r ResolvedMoment) project(p MomentPoint, aspect float64) (u, v float64, ok bool) {
	pos, at, pt := godotPoint(r.Position, 0), godotPoint(r.LookAt, 0), godotPoint(p, 0)
	z := pos.sub(at).unit()
	x := (vec3{0, 1, 0}).cross(z).unit()
	y := z.cross(x)
	d := pt.sub(pos)
	depth := -d.dot(z)
	if depth <= 0 {
		return 0, 0, false
	}
	th := math.Tan(r.hfovRad() / 2)
	ndcX := d.dot(x) / depth / th
	ndcY := d.dot(y) / depth / (th / aspect)
	return 0.5 + 0.5*ndcX, 0.5 - 0.5*ndcY, true
}

// clientMomentCameras is the view the client reads: the world coordinates of the camera and the point it looks at (so nothing is
// converted twice), the horizontal field of view in degrees, and the small screen's camera whole (the base one when there is no
// override). The keep-in-view points go too: the proofs project them.
func clientMomentCameras(c Compiled) map[string]any {
	items := make([]map[string]any, 0, len(c.MomentCameras))
	for _, m := range c.MomentCameras {
		layout := exitZoneLayout(c, m.LevelID)
		floorM := float64(layout.Elevation) * float64(layout.UnitMM) / 1000
		pack := func(small bool) map[string]any {
			r, _ := m.resolved(small)
			p, a := godotPoint(r.Position, floorM), godotPoint(r.LookAt, floorM)
			return map[string]any{
				"position": []float64{p.x, p.y, p.z}, "look_at": []float64{a.x, a.y, a.z},
				"focal_mm": r.FocalMM, "hfov_deg": r.hfovRad() * 180 / math.Pi,
			}
		}
		keep := make([]map[string]any, 0, len(m.KeepInView))
		for _, k := range m.KeepInView {
			p := godotPoint(k.At, floorM)
			keep = append(keep, map[string]any{"name": k.Name, "world": []float64{p.x, p.y, p.z}})
		}
		items = append(items, map[string]any{
			"id": m.ID, "level_id": m.LevelID, "floor_m": floorM, "near_m": m.NearM, "far_m": m.FarM, "frame_right": m.FrameRight,
			"enter": m.Enter, "leave": m.Leave, "full": pack(false), "small": pack(true), "keep_in_view": keep,
		})
	}
	return map[string]any{"cameras": items}
}
