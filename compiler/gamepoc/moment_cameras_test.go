package gamepoc

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"

	"github.com/strogmv/ang/compiler/locationsdk"
)

// a 64 x 40 cell plan (0.5 m cells): '.' walkable floor everywhere but a wall block at the north
func momentTerrain() []string {
	rows := make([]string, 40)
	for i := range rows {
		rows[i] = strings.Repeat(".", 64)
	}
	rows[0] = strings.Repeat("#", 64)
	return rows
}

func momentOK() MomentCamera {
	keep := []MomentKeepPoint{
		{Name: "head", At: MomentPoint{X: 15, Y: 6, Up: 3.5}},
		{Name: "feet", At: MomentPoint{X: 15, Y: 6, Up: 2}},
	}
	return MomentCamera{
		ID: "moment.test.view", LevelID: "level.x", Why: "test", Position: MomentPoint{X: 15, Y: 16, Up: 2.2},
		LookAt: MomentPoint{X: 14, Y: 6, Up: 2.5}, FocalMM: 38, NearM: 0.05, FarM: 200, KeepInView: keep, FrameRight: 0.6,
		Enter: MomentCut{Kind: "cut"}, Leave: MomentCut{Kind: "cut"},
	}
}

func checkMoment(m MomentCamera) error {
	return m.validate(0.5, 64, 40, momentTerrain(), []string{"."}, []int{0})
}

func TestMomentCameraNumbers(t *testing.T) {
	if err := checkMoment(momentOK()); err != nil {
		t.Fatal(err)
	}
	small := momentOK()
	f := 30.0
	small.SmallScreen = &MomentSmallScreen{FocalMM: &f}
	if err := checkMoment(small); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		want   string
		change func(*MomentCamera)
	}{
		"id":             {"want moment.", func(m *MomentCamera) { m.ID = "rally" }},
		"why":            {"say why", func(m *MomentCamera) { m.Why = " " }},
		"focal":          {"focal_mm", func(m *MomentCamera) { m.FocalMM = 10 }},
		"near":           {"near_m", func(m *MomentCamera) { m.NearM = 0 }},
		"column":         {"frame_right", func(m *MomentCamera) { m.FrameRight = 0 }},
		"cut dip":        {"straight cut has no dip_s", func(m *MomentCamera) { m.Enter.DipS = 0.3 }},
		"dip zero":       {"dip_s", func(m *MomentCamera) { m.Leave = MomentCut{Kind: "dip"} }},
		"kind":           {"neither cut nor dip", func(m *MomentCamera) { m.Enter.Kind = "wipe" }},
		"outside plan":   {"outside the level's plan", func(m *MomentCamera) { m.Position.X = 99 }},
		"look outside":   {"look_at", func(m *MomentCamera) { m.LookAt.Y = -3 }},
		"on a wall":      {"not on a walkable floor cell", func(m *MomentCamera) { m.Position.Y = 0.2 }},
		"too low":        {"up_m", func(m *MomentCamera) { m.Position.Up = 0.1 }},
		"too high":       {"up_m", func(m *MomentCamera) { m.Position.Up = 9 }},
		"look at itself": {"within a metre", func(m *MomentCamera) { m.LookAt = m.Position }},
		"straight down":  {"straight up or down", func(m *MomentCamera) { m.LookAt = MomentPoint{X: 15.1, Y: 16.1, Up: 0.5} }},
		"behind":         {"behind the camera", func(m *MomentCamera) { m.KeepInView[0].At.Y = 20 }},
		"over the column": {"left of the dialogue column", func(m *MomentCamera) {
			m.KeepInView[0].At.X = 10
		}},
		"over the top": {"left of the dialogue column", func(m *MomentCamera) { m.KeepInView[0].At.Up = 12 }},
	} {
		m := momentOK()
		m.KeepInView = append([]MomentKeepPoint{}, m.KeepInView...)
		test.change(&m)
		err := checkMoment(m)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: want an error with %q, got %v", name, test.want, err)
		}
	}
}

// The small screen's override is checked at 16:10 with its own numbers: a aim that drops a point out of the picture fails.
func TestMomentSmallScreenOverrideIsChecked(t *testing.T) {
	m := momentOK()
	m.SmallScreen = &MomentSmallScreen{LookAt: &MomentPoint{X: 21, Y: 6, Up: 2.5}}
	err := checkMoment(m)
	if err == nil || !strings.Contains(err.Error(), "16:10") {
		t.Fatalf("want a 16:10 error, got %v", err)
	}
}

// project: the picture's centre is the look-at point, the horizontal field is the lens's, the vertical follows the aspect.
func TestMomentProjection(t *testing.T) {
	m := momentOK()
	r, err := m.resolved(false)
	if err != nil {
		t.Fatal(err)
	}
	u, v, ok := r.project(m.LookAt, momentAspectFull)
	if !ok || math.Abs(u-0.5) > 1e-9 || math.Abs(v-0.5) > 1e-9 {
		t.Fatalf("look-at at %.6f %.6f", u, v)
	}
	// a point 1 m to the camera's right at the look-at distance: tan(h/2) = 18/38
	dir := vec3{m.LookAt.X - m.Position.X, 0, -(m.LookAt.Y - m.Position.Y)}
	d := math.Hypot(dir.x, dir.z)
	right := vec3{-dir.z / d, 0, dir.x / d} // Godot: right = forward x up, forward (dir) with y=0
	p := MomentPoint{X: m.LookAt.X + right.x, Y: m.LookAt.Y - right.z, Up: m.LookAt.Up}
	u1, _, _ := r.project(p, momentAspectFull)
	if u1 <= 0.5 {
		t.Fatalf("a point to the camera's right must land right of the centre: %.4f", u1)
	}
	// the horizontal field does not depend on the aspect, the vertical does
	u2, v2, _ := r.project(MomentPoint{X: 15, Y: 6, Up: 3.5}, momentAspectSmall)
	u3, v3, _ := r.project(MomentPoint{X: 15, Y: 6, Up: 3.5}, momentAspectFull)
	if math.Abs(u2-u3) > 1e-9 || math.Abs(v2-v3) < 1e-4 {
		t.Fatalf("u %.6f %.6f v %.6f %.6f", u2, u3, v2, v3)
	}
}

// readMomentCameras: the refusals that need the world around the camera (levels, layouts, painted plates).
func momentWorld(t *testing.T, extra string) (Compiled, cue.Value) {
	t.Helper()
	camera := func(id string) string {
		return `{id: "` + id + `", level_id: "level.x", why: "t", position: {x_m: 15, y_m: 16, up_m: 2.2}, look_at: {x_m: 14, y_m: 6, up_m: 2.5},
			focal_mm: 38, near_m: 0.05, far_m: 200, frame_right: 0.6, enter: {kind: "cut", dip_s: 0}, leave: {kind: "cut", dip_s: 0},
			keep_in_view: [{name: "head", at: {x_m: 15, y_m: 6, up_m: 3.5}}]}`
	}
	list := camera("moment.test.a") + extra
	v := cuecontext.New().CompileString("moment_cameras: [" + list + "]")
	if v.Err() != nil {
		t.Fatal(v.Err())
	}
	c := Compiled{
		Life:             json.RawMessage(`{"locations": {"level.x": {}}}`),
		ModularLocations: []ModularLocation{{LevelID: "level.x", LayoutID: "layout.x"}},
		LocationSDK: &locationsdk.RuntimeBundle{Levels: []locationsdk.RuntimeLevel{{
			ID: "layout.x", UnitMM: 500, CellMeters: 0.5, Width: 64, Depth: 40, Terrain: momentTerrain(), WalkableGlyphs: []string{"."},
		}}},
	}
	return c, v
}

func TestReadMomentCamerasRefusals(t *testing.T) {
	c, v := momentWorld(t, "")
	if _, err := readMomentCameras(v, c); err != nil {
		t.Fatal(err)
	}
	dup := `, {id: "moment.test.a", level_id: "level.x", why: "t", position: {x_m: 15, y_m: 16, up_m: 2.2}, look_at: {x_m: 14, y_m: 6, up_m: 2.5}, focal_mm: 38}`
	other := `, {id: "moment.test.b", level_id: "level.nowhere", why: "t", position: {x_m: 15, y_m: 16, up_m: 2.2}, look_at: {x_m: 14, y_m: 6, up_m: 2.5}, focal_mm: 38}`
	for name, test := range map[string]struct {
		want   string
		extra  string
		change func(*Compiled)
	}{
		"duplicate id":  {"twice", dup, func(*Compiled) {}},
		"unknown level": {"unknown level", other, func(*Compiled) {}},
		"no layout": {"no plan layout", "", func(c *Compiled) {
			c.ModularLocations = nil
		}},
		"painted plate": {"painted plate", "", func(c *Compiled) {
			c.PaintedLocation = &PaintedLocation{Levels: []PaintedLevel{{LevelID: "level.x", Picture: "pages"}}}
		}},
		"painted corners": {"painted corners", "", func(c *Compiled) {
			c.PaintedLocation = &PaintedLocation{Corners: []PaintedCorner{{LevelID: "level.x"}}}
		}},
	} {
		c, v := momentWorld(t, test.extra)
		test.change(&c)
		_, err := readMomentCameras(v, c)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: want an error with %q, got %v", name, test.want, err)
		}
	}
}

// A multi-deck level: the camera must stand on a walkable cell of a walkable surface (terrain row NavRow + y), not just inside the plan.
func TestMomentCameraMultiDeckWalkable(t *testing.T) {
	c, v := momentWorld(t, "")
	level := &c.LocationSDK.Levels[0]
	level.Navigation = &locationsdk.Navigation{PlanWidth: 64, PlanDepth: 40, Surfaces: []locationsdk.NavSurface{{ID: "base", Walkable: true, NavRow: 0}}}
	if _, err := readMomentCameras(v, c); err != nil {
		t.Fatal(err)
	}
	// the camera's cell (30, 32) is a wall now
	rows := momentTerrain()
	rows[32] = rows[32][:30] + "#" + rows[32][31:]
	level.Terrain = rows
	_, v = momentWorld(t, "")
	_, err := readMomentCameras(v, c)
	if err == nil || !strings.Contains(err.Error(), "not on a walkable") {
		t.Fatalf("want a walkable error on the wall cell, got %v", err)
	}
}
