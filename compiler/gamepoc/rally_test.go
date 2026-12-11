package gamepoc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/strogmv/ang/compiler/locationsdk"
)

func rallyFixture() (Rally, rallyEnv) {
	terrain := make([]string, 64)
	for y := range terrain {
		terrain[y] = strings.Repeat(".", 128)
	}
	env := rallyEnv{
		Entries: []locationsdk.Cell{{X: 1, Y: 36}, {X: 126, Y: 36}},
		CellM:   0.5, Terrain: terrain, Walk: map[string]bool{".": true},
		FloorSlabs: map[int][]locationsdk.Rect{18000: {{X: 0, Y: 22, W: 128, H: 30}}},
		Solids:     []locationsdk.SightSpan{{Rect: locationsdk.Rect{X: 62, Y: 10, W: 12, H: 2}, BottomMM: 18000, TopMM: 24000, Source: "th.lift.north"}},
		Blocked:    []rallyNamed{{locationsdk.Cell{X: 74, Y: 22}, "th.security.post (blocked cell)"}},
		Reserved:   nil,
		Zones:      map[string]locationsdk.Rect{"th.platform": {X: 2, Y: 42, W: 124, H: 10}},
		Rules: map[string]PeopleRule{
			"bronze_rally_m": {Bodies: map[string]int64{"m-young": 3, "m-old": 1}},
			"bronze_rally_f": {Bodies: map[string]int64{"f-adult-heavy": 1}},
		},
		Bodies: map[string]PeopleBody{
			"m-young": {AgeFrom: 18, AgeTo: 49}, "m-old": {AgeFrom: 50, AgeTo: 85}, "f-adult-heavy": {AgeFrom: 18, AgeTo: 80},
		},
	}
	// the bypass lies behind the formation, y 19..21 m
	for y := 38; y < 42; y++ {
		for x := 16; x < 112; x++ {
			env.Reserved = append(env.Reserved, rallyNamed{locationsdk.Cell{X: x, Y: y}, "th.bypass"})
		}
	}
	r := Rally{
		LevelID: "level.hub", Why: "the demo's scene two", FloorMM: 18000, BodyRadiusM: 0.25,
		Platform:  RallyPlatform{XM: 34, YM: 12.2, WM: 3, DM: 2, TopM: 2, Why: "the built-in lifting platform"},
		Formation: RallyFormation{Across: 20, Deep: 8, StepAcrossM: 0.8, StepDeepM: 0.92, StaggerM: 0.4, AxisXM: 34, AxisAcross: 9, FrontYM: 14.25, Facing: RallyVec{0, -1}},
		Hero:      RallyHero{Across: 9, Deep: 6, LaneM: 0.5},
		Wave:      RallyWave{RowMS: 20, JitterMS: 20, Seed: 3140, HoldS: 0.6, Clip: "P_rally", Gesture: "shake_fist"},
		Full:      RallyFull{DeepRows: []int{}, WithinHeroM: 3.5},
		Walk:      RallyWalk{PersonRM: 0.2, HeroRM: 0.18, EdgeM: 1.0},
		People: RallyPeople{Seed: 1211, RuleM: "bronze_rally_m", RuleF: "bronze_rally_f", ShareFPercent: 40,
			Ages: []RallyAge{{18, 23, 70}, {24, 39, 20}, {50, 62, 10}}},
		KeepOff:     []RallyKeepOff{{Instance: "th.platform", MarginM: 0.05, Why: "the perron with the yellow safety line along the rails"}},
		ClosesPaths: []RallyClosedPath{{ID: "th.bypass", Why: "the hall is closed while the rally lasts"}},
	}
	return r, env
}

func TestRallyAcceptedAndExpanded(t *testing.T) {
	r, env := rallyFixture()
	if err := checkRally(r, env); err != nil {
		t.Fatal(err)
	}
	slots := r.Slots()
	if len(slots) != 160 {
		t.Fatalf("160 places, got %d", len(slots))
	}
	heroes, full, young, empty := 0, 0, 0, 0
	people := map[string]bool{}
	for _, s := range slots {
		if s.Hero {
			heroes++
			if s.Person != "" || s.XM != 34 {
				t.Fatalf("the hero's place is empty and on the axis: %+v", s)
			}
			continue
		}
		if s.Empty {
			empty++
			continue
		}
		if people[s.Person] {
			t.Fatalf("person %s twice", s.Person)
		}
		people[s.Person] = true
		if s.Age < 30 {
			young++
		}
		if s.Full {
			full++
		}
	}
	if heroes != 1 || empty != 2 || len(people) != 157 {
		t.Fatalf("one hero, two empty places behind him and 157 persons: %d, %d, %d", heroes, empty, len(people))
	}
	if young < 90 {
		t.Fatalf("a graduation: most people are young, got %d of 199", young)
	}
	if full < 20 || full > 100 {
		t.Fatalf("the near places are full people (the hero's neighbours within within_hero_m): %d", full)
	}
	again, _ := json.Marshal(clientRally(&r))
	r2, _ := rallyFixture()
	other, _ := json.Marshal(clientRally(&r2))
	if string(again) != string(other) {
		t.Fatal("the same data must give the same table")
	}
	// odd deep rows are staggered
	x0, _ := r.centre(0, 0)
	x1, _ := r.centre(0, 1)
	if d := x1 - x0; d < 0.3999 || d > 0.4001 {
		t.Fatalf("stagger: %v", x1-x0)
	}
}

func TestRallyRejected(t *testing.T) {
	cases := map[string]struct {
		edit func(r *Rally, e *rallyEnv)
		want string
	}{
		"off_floor":    {func(r *Rally, e *rallyEnv) { e.FloorSlabs[18000] = []locationsdk.Rect{{X: 0, Y: 22, W: 128, H: 16}} }, "not on the hall floor"},
		"not_walkable": {func(r *Rally, e *rallyEnv) { e.Terrain[30] = strings.Repeat("#", 128) }, "not walkable"},
		"in_solid":     {func(r *Rally, e *rallyEnv) { e.Solids[0].Rect = locationsdk.Rect{X: 60, Y: 28, W: 12, H: 4} }, "(solid)"},
		"in_column": {func(r *Rally, e *rallyEnv) {
			e.Blocked = append(e.Blocked, rallyNamed{locationsdk.Cell{X: 66, Y: 34}, "th.riser (column)"})
		}, "(column)"},
		"bypass_not_named": {func(r *Rally, e *rallyEnv) { r.ClosesPaths = nil }, "reserved path th.bypass"},
		"hero_cannot_pass": {func(r *Rally, e *rallyEnv) { r.Hero.LaneM = 0; r.Formation.StepDeepM = 0.7 }, "cannot reach his place"},
		"west_edge_blocked": {func(r *Rally, e *rallyEnv) {
			for y := 28; y < 44; y++ {
				e.Blocked = append(e.Blocked, rallyNamed{locationsdk.Cell{X: 51, Y: y}, "test.wall (barrier)"})
			}
		}, "west edge of the square"},
		"east_edge_blocked": {func(r *Rally, e *rallyEnv) {
			for y := 28; y < 44; y++ {
				e.Blocked = append(e.Blocked, rallyNamed{locationsdk.Cell{X: 86, Y: y}, "test.wall (barrier)"})
			}
		}, "east edge of the square"},
		"south_edge_blocked": {func(r *Rally, e *rallyEnv) {
			for x := 50; x < 90; x++ {
				e.Blocked = append(e.Blocked, rallyNamed{locationsdk.Cell{X: x, Y: 43}, "test.wall (barrier)"})
			}
		}, "south edge of the square"},
		"no_slab_at_floor_mm": {func(r *Rally, e *rallyEnv) { r.FloorMM = 12000 }, "no walkable surface at this height"},
		"keep_off_unknown":    {func(r *Rally, e *rallyEnv) { r.KeepOff[0].Instance = "th.nowhere" }, "keep_off \"th.nowhere\""},
		"walk_not_stated":     {func(r *Rally, e *rallyEnv) { r.Walk = RallyWalk{} }, "walk: hero_r_m"},
		"on_the_perron":       {func(r *Rally, e *rallyEnv) { r.Formation.FrontYM = 16.2 }, "th.platform"},
		"idle_closing":        {func(r *Rally, e *rallyEnv) { r.ClosesPaths = append(r.ClosesPaths, RallyClosedPath{"th.nowhere", "x"}) }, "no place stands on them"},
		"hero_outside":        {func(r *Rally, e *rallyEnv) { r.Hero.Deep = 10 }, "not in the formation"},
		"hero_off_axis":       {func(r *Rally, e *rallyEnv) { r.Hero.Across = 8 }, "off the speaker's axis"},
		"facing_away":         {func(r *Rally, e *rallyEnv) { r.Formation.Facing = RallyVec{0, 1} }, "off its facing"},
		"facing_not_unit":     {func(r *Rally, e *rallyEnv) { r.Formation.Facing = RallyVec{0, -2} }, "unit vector"},
		"too_close":           {func(r *Rally, e *rallyEnv) { r.Formation.FrontYM = 13.4 }, "from the platform"},
		"stand_in_each":       {func(r *Rally, e *rallyEnv) { r.Formation.StepAcrossM = 0.4 }, "at least two body radii"},
		"unknown_rule":        {func(r *Rally, e *rallyEnv) { r.People.RuleF = "nobody" }, "not in art.people_rules"},
		"age_no_body": {func(r *Rally, e *rallyEnv) {
			r.People.Ages = []RallyAge{{86, 90, 1}}
			e.Bodies["f-adult-heavy"] = PeopleBody{AgeFrom: 18, AgeTo: 40}
		}, "no body of the rule suits"},
		"platform_high":   {func(r *Rally, e *rallyEnv) { r.Platform.TopM = 2.5 }, "top of at most 2 m"},
		"platform_off":    {func(r *Rally, e *rallyEnv) { r.Platform.YM = 5 }, "not on the hall floor"},
		"full_rows_order": {func(r *Rally, e *rallyEnv) { r.Full.DeepRows = []int{2, 1} }, "ascending rows"},
		"wave_far":        {func(r *Rally, e *rallyEnv) { r.Wave.RowMS = 200 }, "0..100 ms"},
		"no_reason":       {func(r *Rally, e *rallyEnv) { r.Why = "" }, "say why"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r, env := rallyFixture()
			c.edit(&r, &env)
			err := checkRally(r, env)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error with %q, got %v", c.want, err)
			}
		})
	}
}

// rallyCompiledFixture is the smallest Compiled that rallyEnvOf accepts: one location of the life, one authored layout with a navigation plane.
func rallyCompiledFixture() Compiled {
	var c Compiled
	c.Life = json.RawMessage(`{"locations":{"level.hub":{"cell_mm":500,"terrain":["...","..."]}}}`)
	c.Walkable = map[string]bool{".": true}
	c.ModularLocations = []ModularLocation{{LevelID: "level.hub", LayoutID: "layout.hub"}}
	c.LocationSDK = &locationsdk.RuntimeBundle{Levels: []locationsdk.RuntimeLevel{{
		ID: "layout.hub", CellMeters: 0.5, Entries: []locationsdk.Cell{{X: 1, Y: 1}},
		Navigation: &locationsdk.Navigation{Surfaces: []locationsdk.NavSurface{
			{ID: "floor", Walkable: true, ElevationMM: 18000, Slab: []locationsdk.Rect{{X: 0, Y: 0, W: 3, H: 2}}},
			{ID: "roof", Walkable: false, ElevationMM: 24000, Slab: []locationsdk.Rect{{X: 0, Y: 0, W: 3, H: 2}}},
		}},
		Instances: []locationsdk.CompiledInstance{
			{ID: "th.platform", At: locationsdk.Cell{X: 0, Y: 1}, Width: 3, Depth: 1, Height: 2},
			{ID: "th.riser", At: locationsdk.Cell{X: 2, Y: 0}, Width: 1, Depth: 1, Height: 4},
			{ID: "th.post", At: locationsdk.Cell{X: 1, Y: 0}, Width: 1, Depth: 1, Height: 1, Blocked: []locationsdk.Cell{{X: 1, Y: 0}}},
		},
		Clearances:    []locationsdk.CompiledClearance{{InstanceID: "th.lift", Kind: "door", Cells: []locationsdk.Cell{{X: 0, Y: 0}}}},
		Barriers:      []locationsdk.Barrier{{ID: "bar.1", At: locationsdk.Cell{X: 2, Y: 1}}},
		ReservedPaths: []locationsdk.RuntimePath{{ID: "th.bypass", Cells: []locationsdk.Cell{{X: 1, Y: 1}}}},
	}}}
	return c
}

func TestRallyEnvOfAcceptsAndCollects(t *testing.T) {
	env, err := rallyEnvOf("level.hub", rallyCompiledFixture())
	if err != nil {
		t.Fatal(err)
	}
	if env.CellM != 0.5 || len(env.FloorSlabs[18000]) != 1 || len(env.FloorSlabs[24000]) != 0 {
		t.Fatalf("only walkable surfaces are floors, cell 0.5 m: %+v", env)
	}
	// a blocked cell, a column (one cell, stands up), a clearance and a barrier are blocked; a reserved path is not (the rally may close it)
	names := map[string]bool{}
	for _, b := range env.Blocked {
		names[b.Name] = true
	}
	for _, want := range []string{"th.post (blocked cell)", "th.riser (column)", "th.lift (door clearance)", "bar.1 (barrier)"} {
		if !names[want] {
			t.Fatalf("%q must block, got %v", want, names)
		}
	}
	if len(env.Reserved) != 1 || env.Reserved[0].Name != "th.bypass" || len(env.Zones) != 3 {
		t.Fatalf("one reserved path and three zones: %+v", env)
	}
}

func TestRallyEnvOfRefuses(t *testing.T) {
	cases := map[string]struct {
		edit func(c *Compiled)
		want string
	}{
		"no_sdk":          {func(c *Compiled) { c.LocationSDK = nil }, "no location SDK"},
		"no_layout":       {func(c *Compiled) { c.ModularLocations = nil }, "no authored layout"},
		"layout_unknown":  {func(c *Compiled) { c.ModularLocations[0].LayoutID = "layout.other" }, "no authored layout"},
		"no_navigation":   {func(c *Compiled) { c.LocationSDK.Levels[0].Navigation = nil }, "no authored layout"},
		"cell_mismatch":   {func(c *Compiled) { c.LocationSDK.Levels[0].CellMeters = 0.25 }, "differ"},
		"not_in_the_life": {func(c *Compiled) { c.Life = json.RawMessage(`{"locations":{}}`) }, "not a location of the life"},
		"life_broken":     {func(c *Compiled) { c.Life = json.RawMessage(`{`) }, "unexpected end"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			comp := rallyCompiledFixture()
			c.edit(&comp)
			_, err := rallyEnvOf("level.hub", comp)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error with %q, got %v", c.want, err)
			}
		})
	}
}
