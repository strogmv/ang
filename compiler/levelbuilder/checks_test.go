package levelbuilder

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// One deliberate defect per check, each asserting that exact check name (no alternatives): a refusal by another check does
// not count. The layout is a real assembled one of the fixture catalog; the camera checks are called directly, because
// the wall and floor checks that run before them would catch the same defects first.
func fixtureLayout(t *testing.T) (BuilderCatalog, BuilderLayout) {
	t.Helper()
	c := builderFixture()
	l, err := c.Assemble("test.loop", 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, l
}

func cloneLayout(t *testing.T, l BuilderLayout) BuilderLayout {
	t.Helper()
	raw, _ := json.Marshal(l)
	var out BuilderLayout
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func wantCheck(t *testing.T, err error, name string) {
	t.Helper()
	var f *BuilderFailure
	if !errors.As(err, &f) || f.Check != name {
		t.Fatalf("expected exactly %q, got %v", name, err)
	}
}

func dropBody(l *BuilderLayout, id string) {
	l.Bodies = slices.DeleteFunc(l.Bodies, func(b BuilderBody) bool { return b.ID == id })
}

func TestEachCheckRefusesItsOwnDefect(t *testing.T) {
	c, base := fixtureLayout(t)
	camera := func(l BuilderLayout) error {
		g, err := c.geometry(l)
		if err != nil {
			t.Fatal(err)
		}
		return c.checkCamera(l, g)
	}
	if err := camera(base); err != nil {
		t.Fatal("the camera check must pass the untouched layout:", err)
	}
	for _, test := range []struct {
		name   string
		check  string
		run    func(BuilderLayout) error
		mutate func(*BuilderLayout)
	}{
		{"a missing wall panel is seen through from the camera", "camera-see-through", camera, func(l *BuilderLayout) { dropBody(l, "a.n0") }},
		{"a tall piece stands between the camera and a use", "camera-readability", camera, func(l *BuilderLayout) {
			for _, u := range l.Uses {
				if u.Role == "exit" {
					l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.screen", Kind: "power_input", Solid: false, Material: "steel", Box: BuilderBox{
						Min: BuilderPoint{u.Approach.X + 600, u.Approach.Y + 600, u.Approach.Z}, Max: BuilderPoint{u.Approach.X + 1400, u.Approach.Y + 1400, u.Approach.Z + 2800}}})
				}
			}
		}},
		{"a use outside the camera's view of its approach", "camera-frame", camera, func(l *BuilderLayout) {
			for i := range l.Uses {
				if l.Uses[i].Role == "exit" {
					l.Uses[i].At.X += 30000
				}
			}
		}},
		{"a drawn solid stands in the middle of a walkable cell", "walk-through", c.Check, func(l *BuilderLayout) {
			l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.post", Kind: "railing", Solid: false, Material: "steel", Box: BuilderBox{
				Min: BuilderPoint{l.Walk[10].At.X - 100, l.Walk[10].At.Y - 100, l.Walk[10].At.Z}, Max: BuilderPoint{l.Walk[10].At.X + 100, l.Walk[10].At.Y + 100, l.Walk[10].At.Z + 1200}}})
		}},
		{"a volume the server blocks is drawn only by a small nub in its corner", "invisible-wall", func(l BuilderLayout) error {
			g, err := c.geometry(l)
			if err != nil {
				t.Fatal(err)
			}
			return c.checkPicture(l, g, c.navigation(l, nil))
		}, func(l *BuilderLayout) {
			w := l.Walk[40].At
			l.Bodies = append(l.Bodies,
				BuilderBody{ID: "bad.volume", Kind: "piece", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{w.X - 1000, w.Y - 1000, w.Z}, Max: BuilderPoint{w.X + 1000, w.Y + 1000, w.Z + 1000}}},
				BuilderBody{ID: "bad.nub", Kind: "railing", Solid: false, Material: "steel", Box: BuilderBox{Min: BuilderPoint{w.X - 1000, w.Y - 1000, w.Z}, Max: BuilderPoint{w.X - 800, w.Y - 800, w.Z + 200}}})
		}},
		{"a wall panel is missing from the picture", "wall-gap", c.Check, func(l *BuilderLayout) { dropBody(l, "a.n0") }},
		{"a floor slab is missing", "floor-hole", c.Check, func(l *BuilderLayout) { dropBody(l, "a.slab") }},
		{"a 20 mm slit at the seam of two rooms' floors", "floor-hole", c.Check, func(l *BuilderLayout) {
			for i := range l.Bodies {
				if l.Bodies[i].ID == "a.slab" {
					l.Bodies[i].Box.Max.X -= 20
				}
			}
		}},
		{"a 1 mm slit at the same seam is found too (the union of faces is exact, not sampled)", "floor-hole", c.Check, func(l *BuilderLayout) {
			for i := range l.Bodies {
				if l.Bodies[i].ID == "a.slab" {
					l.Bodies[i].Box.Max.X--
				}
			}
		}},
		{"a plate's side face lies in the plane of a wall's outer face (vertical z-fighting)", "wall-overlap", c.Check, func(l *BuilderLayout) {
			// the exposed outer face of the exit room's east wall, and a plate whose side shares that plane over 100 mm
			var wall BuilderBox
			for _, b := range l.Bodies {
				if b.ID == "d.e1" {
					wall = b.Box
				}
			}
			l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.plate", Kind: "floor", Solid: false, Material: "steel", Box: BuilderBox{
				Min: BuilderPoint{wall.Max.X - 400, wall.Min.Y + 100, -250}, Max: BuilderPoint{wall.Max.X, wall.Min.Y + 600, 100}}})
		}},
		{"two floor plates of two objects overlap on one plane", "floor-overlap", c.Check, func(l *BuilderLayout) {
			w := l.Walk[10].At
			l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.plate", Kind: "floor", Solid: false, Material: "steel", Box: BuilderBox{
				Min: BuilderPoint{w.X - 300, w.Y - 300, w.Z - 20}, Max: BuilderPoint{w.X + 300, w.Y + 300, w.Z}}})
		}},
		{"the floor edge is protected by neither wall nor rail", "boundary", c.Check, func(l *BuilderLayout) { l.Surfaces[0].Boundary = "fence" }},
		{"a declared passage is sealed", "sealed-seam", c.Check, func(l *BuilderLayout) {
			l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.panel", Kind: "wall", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{5900, 3500, 0}, Max: BuilderPoint{6100, 4500, 3000}}})
		}},
		{"the mesh of an asset is not the fingerprinted one", "asset", c.Check, func(l *BuilderLayout) {
			if len(l.Assets) == 0 {
				l.Assets = append(l.Assets, BuilderAssetRef{ID: "ghost", SHA: "00"})
			} else {
				l.Assets[0].SHA = "00"
			}
		}},
		{"the expanded layout has no version", "catalog", c.Check, func(l *BuilderLayout) { l.CatalogVersion = "" }},
		{"the level has no entry", "entry", c.Check, func(l *BuilderLayout) {
			l.Uses = slices.DeleteFunc(l.Uses, func(u BuilderUse) bool { return u.Role == "entry" })
		}},
		{"the doorway is narrowed to 1000 mm: a person passes, a cart does not", "cart-route", c.Check, func(l *BuilderLayout) {
			for _, p := range l.Ports {
				if p.ID == "a.e" {
					for _, side := range []int{-1, 1} {
						y0, y1 := p.At.Y+side*500, p.At.Y+side*1000
						l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.jamb", Kind: "wall", Solid: true, Material: "steel", Box: BuilderBox{
							Min: BuilderPoint{p.At.X - 100, min(y0, y1), p.At.Z}, Max: BuilderPoint{p.At.X + 100, max(y0, y1), p.At.Z + 3000}}})
						l.Bodies[len(l.Bodies)-1].ID += fmt.Sprint(side)
					}
				}
			}
		}},
		{"a barrier, shut, covers the entry itself", "lock-order", c.Check, func(l *BuilderLayout) {
			var entry BuilderUse
			for _, u := range l.Uses {
				if u.Role == "entry" {
					entry = u
				}
			}
			l.Bodies = append(l.Bodies, BuilderBody{ID: "bad.trap", Kind: "door", State: "a.trap", Solid: true, Material: "steel", Box: BuilderBox{
				Min: BuilderPoint{entry.Approach.X - 700, entry.Approach.Y - 700, entry.Approach.Z}, Max: BuilderPoint{entry.Approach.X + 700, entry.Approach.Y + 700, entry.Approach.Z + 2000}}})
			l.Uses = append(l.Uses, BuilderUse{ID: "a.trapctl", Block: "a", Role: "door", Target: "a.trap", At: l.Walk[30].At, Approach: l.Walk[30].At, NameKey: "ui.builder.door"})
		}},
		{"a reserved volume is blocked", "reserve", c.Check, func(l *BuilderLayout) {
			l.Reserves = append(l.Reserves, BuilderBody{ID: "story", Box: l.Bodies[1].Box})
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			l := cloneLayout(t, base)
			test.mutate(&l)
			wantCheck(t, test.run(l), test.check)
		})
	}
}

// Barriers are searched together, every other one in its real state: two doors in series whose controls lie before them pass;
// the same two doors with each control behind the other door are refused, though each door alone could be passed.
func TestBarriersAreSearchedTogether(t *testing.T) {
	build := func(control1 BuilderPoint) BuilderCatalog {
		c := builderFixture()
		c.Kinds[0].Min, c.Kinds[0].Max = 1, 1
		d := &c.Levels[0]
		d.Nodes = []BuilderNode{d.Nodes[0], d.Nodes[1], d.Nodes[3]}
		d.Links = []BuilderLink{d.Links[0], d.Links[2]}
		d.Limits.MinLoops = 0
		entry := &c.Kinds[1]
		a := entry.Variants[0]
		a.Bodies = append(append([]BuilderBody{}, a.Bodies...), BuilderBody{ID: "door1.panel", Kind: "door", State: "door1", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{3900, 1000, 0}, Max: BuilderPoint{4000, 3000, 2400}}})
		a.Uses = append(append([]BuilderUse{}, a.Uses...), BuilderUse{ID: "ctl1", Role: "door", At: control1, Approach: control1, Target: "door1", NameKey: "ui.builder.door"})
		entry.Variants = []BuilderVariant{a}
		room := &c.Kinds[0]
		b := room.Variants[0]
		b.Bodies = append(append([]BuilderBody{}, b.Bodies...), BuilderBody{ID: "door2.panel", Kind: "door", State: "door2", Solid: true, Material: "steel", Box: BuilderBox{Min: BuilderPoint{1000, 3900, 0}, Max: BuilderPoint{3000, 4000, 2400}}})
		b.Uses = append(append([]BuilderUse{}, b.Uses...), BuilderUse{ID: "ctl2", Role: "door", At: BuilderPoint{2250, 2250, 0}, Approach: BuilderPoint{2250, 2250, 0}, Target: "door2", NameKey: "ui.builder.door"})
		room.Variants = []BuilderVariant{b}
		return c
	}
	if _, err := build(BuilderPoint{2250, 2250, 0}).Assemble("test.loop", 0, nil); err != nil {
		t.Fatal("two doors in series, each control before its door, must pass:", err)
	}
	_, err := build(BuilderPoint{6250, 6250, 0}).Assemble("test.loop", 0, nil)
	wantCheck(t, err, "control-before-gate")
}

// A conduit lies on a wall face along its whole length and below the stub the camera cuts the walls to: any wall near the
// hero can be cut (a long north wall too), so a conduit high on any wall would hang over the cut wall.
func TestWallRunsStayOnTheirWallAndUnderTheCut(t *testing.T) {
	c := BuilderCatalog{CutawayStub: 1200}
	north := BuilderBox{Min: BuilderPoint{0, 0, -300}, Max: BuilderPoint{10000, 200, 6000}}      // the run lies on its +y face
	south := BuilderBox{Min: BuilderPoint{0, 9800, -300}, Max: BuilderPoint{10000, 10000, 6000}} // the run lies on its -y face
	walls := []BuilderBox{north, south}
	l := BuilderLayout{Seed: 1}
	run := func(y0, y1, z0, z1, x1 int) error {
		return c.checkWallRun(l, walls, BuilderVend{ID: "v"}, BuilderRunPiece{ID: "v.run.0", Kind: "wall_run", Box: BuilderBox{Min: BuilderPoint{1000, y0, z0}, Max: BuilderPoint{x1, y1, z1}}})
	}
	if err := run(200, 260, 1080, 1140, 4000); err != nil {
		t.Fatal("a conduit under the stub on the north wall must pass:", err)
	}
	if err := run(9740, 9800, 1000, 1060, 4000); err != nil {
		t.Fatal("a conduit under the stub on the south wall must pass:", err)
	}
	if err := run(9740, 9800, 20, 1100, 1060); err != nil {
		t.Fatal("a riser square in plan on the south wall must pass:", err)
	}
	wantCheck(t, run(9740, 9800, 2300, 2360, 4000), "vending-power") // above the stub on the south wall
	wantCheck(t, run(200, 260, 2300, 2360, 4000), "vending-power")   // above the stub on the north wall: cut too
	wantCheck(t, run(500, 560, 1000, 1060, 4000), "vending-power")   // 300 mm off the wall: in the air
	wantCheck(t, run(200, 260, 1000, 1060, 12000), "vending-power")  // past the wall's end
}
