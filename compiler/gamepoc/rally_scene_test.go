package gamepoc

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/strogmv/ang/compiler/locationsdk"
)

const (
	rsGuard = "char.guard"
	rsSide  = "char.side"
	rsFar   = "char.far"
	rsFront = "char.front"
	rsBack  = "char.back"
	rsLead  = "char.lead"
)

func rallySceneFixture() (*Compiled, rallyEnv) {
	r, env := rallyFixture()
	hx, hy := r.centre(r.Hero.Across, r.Hero.Deep)
	s := &RallyScene{
		Conversation: "dlg.rally", Quest: "quest.rally",
		Arrival:   ConvBeat{Ranks: "silent", Portrait: "none", Camera: "rally.cam.walk"},
		Portraits: map[string]RallyAbout{"none": {About: "nobody"}},
		Cameras:   map[string]RallyCamera{"rally.cam.walk": {Shot: "s01", View: "ortho", About: "the walk"}},
	}
	s.HeroCell.X, s.HeroCell.Y = int(math.Floor(hx/env.CellM+1e-9)), int(math.Floor(hy/env.CellM+1e-9))
	s.Witness.Ranks.SideM, s.Witness.Ranks.SightM, s.Witness.Ranks.FovDeg = 0.85, 2.0, 200
	s.Witness.Post.RangeM, s.Witness.Post.HeadM = 25, 1.7
	add := func(person, role string, across, deep int, rel bool) {
		c := RallyCast{Person: person, Role: role, Why: "because"}
		ref := &RallyPlaceRef{Across: across, Deep: deep}
		if rel {
			c.Place.Rel = ref
		} else {
			c.Place.At = ref
		}
		s.Cast = append(s.Cast, c)
	}
	add(rsSide, "side", 1, 0, true)    // beside the hero
	add(rsFront, "front", 0, -1, true) // the row in front: the hero is behind his back
	add(rsBack, "back", 1, 1, true)    // the row behind, a place aside: the hero is in front of his eyes
	add(rsFar, "far", 4, 0, true)      // 3.2 m along the row
	add(rsLead, "lead", 0, 0, false)
	life, _ := json.Marshal(map[string]any{"actors": []map[string]string{{"id": rsGuard}, {"id": rsSide}, {"id": rsFar}, {"id": rsFront}, {"id": rsBack}, {"id": rsLead}}})
	c := &Compiled{
		Rally: &r, Life: life,
		Memory:        &Memory{Quests: map[string][]string{"quest.rally": {"a"}}, Facts: map[string]*MemoryFact{}},
		Conversations: map[string]*Conversation{"dlg.rally": {ID: "dlg.rally", Event: true, StageLevel: r.LevelID, Nodes: map[string]*ConvNode{}}},
		TurretWatch: &TurretWatchCatalog{
			Rule:  TurretWatchRule{PanHalfRangeDeg: 120, TiltMinDeg: -75, TiltMaxDeg: 15},
			Posts: []TurretWatchPost{{ID: "p", PivotM: []float64{hx, hy - 8, 2.98}, FacingDeg: 90, Guards: []string{rsGuard}}},
		},
	}
	c.RallyScene = s
	return c, env
}

func TestRallySceneWitnessRules(t *testing.T) {
	c, env := rallySceneFixture()
	if err := c.RallyScene.check(c, env); err != nil {
		t.Fatal(err)
	}
	if err := c.RallyScene.work(c, env); err != nil {
		t.Fatal(err)
	}
	got := c.RallyScene.witnesses
	// beside (0.8 m) and behind the hero (0.9-1.0 m, he is in front of the eyes) see him; the row in front (his back) and the far place do not
	if want := []string{rsBack, rsSide}; !slices.Equal(got["ranks"], want) {
		t.Fatalf("ranks witnesses = %v, want %v", got["ranks"], want)
	}
	if want := []string{rsGuard}; !slices.Equal(got["post"], want) {
		t.Fatalf("post witnesses = %v, want %v", got["post"], want)
	}
	// the same rule, a wider eye: the row in front is still not in sight (its back is to the hero), the place 3.2 m along the row is out of the sight
	c.RallyScene.Witness.Ranks.SightM = 3.5
	if err := c.RallyScene.work(c, env); err != nil {
		t.Fatal(err)
	}
	if want := []string{rsBack, rsFar, rsSide}; !slices.Equal(c.RallyScene.witnesses["ranks"], want) {
		t.Fatalf("wider sight = %v, want %v", c.RallyScene.witnesses["ranks"], want)
	}
}

func TestRallySceneMovedPlaceMovesWitnesses(t *testing.T) {
	c, env := rallySceneFixture()
	c.RallyScene.Cast[3].Place.Rel.Across = -1 // far -> beside on the other side
	if err := c.RallyScene.check(c, env); err != nil {
		t.Fatal(err)
	}
	if err := c.RallyScene.work(c, env); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(c.RallyScene.witnesses["ranks"], rsFar) {
		t.Fatalf("a moved place did not move the witness: %v", c.RallyScene.witnesses["ranks"])
	}
}

func TestRallyScenePostBehindASolidSeesNothing(t *testing.T) {
	c, env := rallySceneFixture()
	if err := c.RallyScene.check(c, env); err != nil {
		t.Fatal(err)
	}
	hx, hy := c.Rally.centre(c.Rally.Hero.Across, c.Rally.Hero.Deep)
	// a wall between the post and the hero's head, higher than the line
	cx, cy := int(hx/env.CellM), int((hy-4)/env.CellM)
	env.Solids = append(env.Solids, locationsdk.SightSpan{Rect: locationsdk.Rect{X: cx - 3, Y: cy, W: 6, H: 1}, BottomMM: 18000, TopMM: 24000, Source: "wall"})
	if err := c.RallyScene.work(c, env); err == nil || !strings.Contains(err.Error(), "no turret") {
		t.Fatalf("a wall in the line of sight must leave the post blind: %v", err)
	}
}

func TestRallySceneRefusals(t *testing.T) {
	for name, edit := range map[string]func(*Compiled){
		"hero's own place":    func(c *Compiled) { c.RallyScene.Cast[0].Place.Rel = &RallyPlaceRef{} },
		"outside the lane":    func(c *Compiled) { c.RallyScene.Cast[0].Place.Rel = &RallyPlaceRef{Across: 40} },
		"two on a place":      func(c *Compiled) { c.RallyScene.Cast[4].Place.At = &RallyPlaceRef{Across: 10, Deep: 6} },
		"person twice":        func(c *Compiled) { c.RallyScene.Cast[1].Person = rsSide },
		"stranger":            func(c *Compiled) { c.RallyScene.Cast[1].Person = "char.nobody" },
		"both rel and at":     func(c *Compiled) { c.RallyScene.Cast[4].Place.Rel = &RallyPlaceRef{Across: 1} },
		"wrong hero cell":     func(c *Compiled) { c.RallyScene.HeroCell.X++ },
		"unknown camera":      func(c *Compiled) { c.RallyScene.Arrival.Camera = "rally.cam.nowhere" },
		"unknown portrait":    func(c *Compiled) { c.RallyScene.Arrival.Portrait = "ghost" },
		"unknown ranks state": func(c *Compiled) { c.RallyScene.Arrival.Ranks = "dance" },
		"no sight":            func(c *Compiled) { c.RallyScene.Witness.Ranks.SightM = 0.1 },
		"guard not a person":  func(c *Compiled) { c.TurretWatch.Posts[0].Guards = []string{"char.nobody"} },
		"no turret post":      func(c *Compiled) { c.TurretWatch.Posts = nil },
		"not an event talk":   func(c *Compiled) { c.Conversations["dlg.rally"].Event = false },
		"unknown quest":       func(c *Compiled) { c.RallyScene.Quest = "quest.none" },
	} {
		t.Run(name, func(t *testing.T) {
			c, env := rallySceneFixture()
			edit(c)
			if err := c.RallyScene.check(c, env); err == nil {
				t.Fatal("the scene was accepted")
			}
		})
	}
}

func TestApplyRallyWitnessesFillsKnownByAndChecksBeats(t *testing.T) {
	c, env := rallySceneFixture()
	if err := c.RallyScene.check(c, env); err != nil {
		t.Fatal(err)
	}
	if err := c.RallyScene.work(c, env); err != nil {
		t.Fatal(err)
	}
	c.Memory.Facts["fact.fist"] = &MemoryFact{Visibility: "witnessed", RallyWitness: "ranks", KnownBy: []string{rsLead}}
	c.Memory.Facts["fact.note"] = &MemoryFact{Visibility: "witnessed", RallyWitness: "post"}
	c.Memory.Facts["fact.other"] = &MemoryFact{Visibility: "private"}
	c.Conversations["dlg.rally"].Nodes["a"] = &ConvNode{Beat: &ConvBeat{Ranks: "wave", Portrait: "none", Camera: "rally.cam.walk"}}
	if err := ApplyRallyWitnesses(c); err != nil {
		t.Fatal(err)
	}
	if want := []string{rsBack, rsLead, rsSide}; !slices.Equal(c.Memory.Facts["fact.fist"].KnownBy, want) {
		t.Fatalf("fist known_by = %v, want %v (the explicit one kept)", c.Memory.Facts["fact.fist"].KnownBy, want)
	}
	if !slices.Equal(c.Memory.Facts["fact.note"].KnownBy, []string{rsGuard}) || len(c.Memory.Facts["fact.other"].KnownBy) != 0 {
		t.Fatalf("note %v, other %v", c.Memory.Facts["fact.note"].KnownBy, c.Memory.Facts["fact.other"].KnownBy)
	}
	// refusals: a rule that does not exist, a beat naming nothing, a rule with no scene
	c.Memory.Facts["fact.bad"] = &MemoryFact{Visibility: "witnessed", RallyWitness: "moon"}
	if err := ApplyRallyWitnesses(c); err == nil {
		t.Fatal("an unknown rule was accepted")
	}
	delete(c.Memory.Facts, "fact.bad")
	c.Conversations["dlg.rally"].Nodes["a"].Beat.Camera = "rally.cam.nowhere"
	if err := ApplyRallyWitnesses(c); err == nil {
		t.Fatal("a beat with an unknown camera was accepted")
	}
	c.RallyScene = nil
	if err := ApplyRallyWitnesses(c); err == nil {
		t.Fatal("a witness rule without a scene was accepted")
	}
}

// Two posts: one sees the hero's head, the other is behind a wall. Only the guard of the seeing post is a witness.
func TestRallyScenePostWitnessIsTheGuardOfThePostThatSees(t *testing.T) {
	c, env := rallySceneFixture()
	hx, hy := c.Rally.centre(c.Rally.Hero.Across, c.Rally.Hero.Deep)
	c.TurretWatch.Posts[0].Guards = []string{rsSide}
	c.TurretWatch.Posts = append(c.TurretWatch.Posts, TurretWatchPost{ID: "blind", PivotM: []float64{hx + 6, hy - 8, 2.98}, FacingDeg: 90, Guards: []string{rsGuard}})
	// a wall in front of the second post only
	cx, cy := int((hx+6)/env.CellM), int((hy-6)/env.CellM)
	env.Solids = append(env.Solids, locationsdk.SightSpan{Rect: locationsdk.Rect{X: cx - 8, Y: cy, W: 16, H: 1}, BottomMM: 18000, TopMM: 24000, Source: "wall"})
	// the first post's line (straight down the lane) must stay clear of that wall
	if err := c.RallyScene.check(c, env); err != nil {
		t.Fatal(err)
	}
	if err := c.RallyScene.work(c, env); err != nil {
		t.Fatal(err)
	}
	if got := c.RallyScene.witnesses["post"]; !slices.Equal(got, []string{rsSide}) {
		t.Fatalf("post witnesses = %v, want only the guard of the seeing post", got)
	}
}
