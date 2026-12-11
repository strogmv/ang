package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	hfnv "hash/fnv"
	"math"
	"sort"

	"cuelang.org/go/cue"
	"github.com/strogmv/ang/compiler/locationsdk"
)

// Rally is world.rally (the rally in the transport hub, owner 10.12 and 11.12: «200 рабочих бронзы вскидывают кулак», layout D, the
// formation faces the lift, the silver speaker stands on the built-in lifting platform between two turrets, the hero is one of the
// formation). The formation is DATA: where its origin and axis are, how many across and deep, the steps and the stagger, the wave's
// delays and seed, the place of the hero, who stands in every other place. ANG expands the places and the people by the rule (seeded by
// hashes, the same on every machine, never a list written by hand), checks them against the level's own data (the hall floor, solids,
// clearances, columns, reserved paths) and hands the client a table (presentation only: the server reads none). The people are
// ACTORS of the scene (they only play the recording); each place still has the id and the look of a person of the world, a look
// that the existing people rules (art.people_rules) draw by the hash of the id and the age.
type Rally struct {
	LevelID     string         `json:"level_id"`
	Why         string         `json:"why"`
	FloorMM     int            `json:"floor_mm"`
	BodyRadiusM float64        `json:"body_radius_m"`
	Platform    RallyPlatform  `json:"platform"`
	Formation   RallyFormation `json:"formation"`
	Hero        RallyHero      `json:"hero"`
	Wave        RallyWave      `json:"wave"`
	Full        RallyFull      `json:"full"`
	People      RallyPeople    `json:"people"`
	// ClosesPaths: reserved paths of the level that the formation stands on while the rally lasts (the hall is closed for it).
	ClosesPaths []RallyClosedPath `json:"closes_paths,omitempty"`
	// Walk is what stays true while the rally closes those paths: the hero reaches his place from the level's west entrance, and the edges of the square stay walkable.
	Walk RallyWalk `json:"walk"`
	// KeepOff: instances of the level nobody stands on or beside during the rally (the perron with its safety line along the rails): every place keeps margin_m from their footprint.
	KeepOff []RallyKeepOff `json:"keep_off,omitempty"`
}

type RallyKeepOff struct {
	Instance string  `json:"instance"`
	MarginM  float64 `json:"margin_m"`
	Why      string  `json:"why"`
}

type RallyWalk struct {
	PersonRM float64 `json:"person_r_m"` // a standing person's disc for the hero to pass between
	HeroRM   float64 `json:"hero_r_m"`   // the hero's disc
	EdgeM    float64 `json:"edge_m"`     // width of the walkable strip along the west, east and south edges of the formation
}

type RallyPlatform struct {
	XM   float64 `json:"x_m"`
	YM   float64 `json:"y_m"`
	WM   float64 `json:"w_m"`
	DM   float64 `json:"d_m"`
	TopM float64 `json:"top_m"`
	Why  string  `json:"why"`
}

type RallyFormation struct {
	Across      int      `json:"across"`
	Deep        int      `json:"deep"`
	StepAcrossM float64  `json:"step_across_m"`
	StepDeepM   float64  `json:"step_deep_m"`
	StaggerM    float64  `json:"stagger_m"`
	AxisXM      float64  `json:"axis_x_m"`
	AxisAcross  int      `json:"axis_across"`
	FrontYM     float64  `json:"front_y_m"`
	Facing      RallyVec `json:"facing"`
}

type RallyVec struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type RallyHero struct {
	Across int `json:"across"`
	Deep   int `json:"deep"`
	// LaneM: behind the hero the places within this distance of his axis are left empty, so that he can step into his place from the south edge of the square
	LaneM float64 `json:"lane_m"`
}

type RallyWave struct {
	RowMS    float64 `json:"row_ms"`
	JitterMS float64 `json:"jitter_ms"`
	Seed     int64   `json:"seed"`
	HoldS    float64 `json:"hold_s"`
	Clip     string  `json:"clip"`
	Gesture  string  `json:"gesture"`
}

// RallyFull: the places drawn as full people; the rest are cheap. DeepRows from the front, and every place within WithinHeroM of the hero's.
type RallyFull struct {
	DeepRows    []int   `json:"deep_rows"`
	WithinHeroM float64 `json:"within_hero_m"`
}

type RallyPeople struct {
	Seed          int64      `json:"seed"`
	RuleM         string     `json:"rule_m"`
	RuleF         string     `json:"rule_f"`
	ShareFPercent int        `json:"share_f_percent"`
	Ages          []RallyAge `json:"ages"`
}

type RallyAge struct {
	From  int `json:"from"`
	To    int `json:"to"`
	Share int `json:"share"`
}

type RallyClosedPath struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

// RallySlot is one place of the formation in the client's table.
type RallySlot struct {
	I      int     `json:"i"`
	Deep   int     `json:"deep"`
	Across int     `json:"across"`
	XM     float64 `json:"x_m"`
	YM     float64 `json:"y_m"`
	Hero   bool    `json:"hero,omitempty"`
	Empty  bool    `json:"empty,omitempty"` // left empty behind the hero (his lane)
	Person string  `json:"person,omitempty"`
	Rule   string  `json:"rule,omitempty"`
	Age    int     `json:"age,omitempty"`
	Jit    float64 `json:"jit"`
	Full   bool    `json:"full"`
}

// rallyNamed is a cell with the name of what stands on it.
type rallyNamed struct {
	Cell locationsdk.Cell
	Name string
}

// rallyEnv is what the level says about its own floor, in cells (metres = cell * CellM).
type rallyEnv struct {
	CellM      float64
	Terrain    []string
	Walk       map[string]bool
	FloorSlabs map[int][]locationsdk.Rect // walkable surface slabs by elevation in mm
	Solids     []locationsdk.SightSpan
	Blocked    []rallyNamed
	Reserved   []rallyNamed
	Entries    []locationsdk.Cell          // the level's entries (cells)
	Zones      map[string]locationsdk.Rect // the footprints of the level's instances, in cells
	Rules      map[string]PeopleRule
	Bodies     map[string]PeopleBody
}

func (e rallyEnv) walkable(cx, cy int) bool {
	if cy < 0 || cy >= len(e.Terrain) || cx < 0 || cx >= len(e.Terrain[cy]) {
		return false
	}
	return e.Walk[string(e.Terrain[cy][cx])]
}

func (e rallyEnv) onFloor(floorMM, cx, cy int) bool {
	for _, r := range e.FloorSlabs[floorMM] {
		if cx >= r.X && cx < r.X+r.W && cy >= r.Y && cy < r.Y+r.H {
			return true
		}
	}
	return false
}

// standing names what stands in the cell between the floor and the head height (2 m), "" when clear.
func (e rallyEnv) standing(floorMM, cx, cy int) string {
	for _, s := range e.Solids {
		r := s.Rect
		if cx >= r.X && cx < r.X+r.W && cy >= r.Y && cy < r.Y+r.H && s.BottomMM < floorMM+2000 && s.TopMM > floorMM {
			return s.Source + " (solid)"
		}
	}
	for _, b := range e.Blocked {
		if b.Cell.X == cx && b.Cell.Y == cy {
			return b.Name
		}
	}
	return ""
}

func (e rallyEnv) reserved(cx, cy int) string {
	for _, b := range e.Reserved {
		if b.Cell.X == cx && b.Cell.Y == cy {
			return b.Name
		}
	}
	return ""
}

func rallyUnit(seed int64, i int, salt string) float64 {
	h := hfnv.New64a()
	fmt.Fprintf(h, "%d|%d|%s", seed, i, salt)
	return float64(h.Sum64()>>11) / float64(uint64(1)<<53)
}

func (r *Rally) centre(across, deep int) (float64, float64) {
	f := r.Formation
	x := f.AxisXM + f.StepAcrossM*float64(across-f.AxisAcross)
	if deep%2 == 1 {
		x += f.StaggerM
	}
	return x, f.FrontYM + f.StepDeepM*float64(deep)
}

// Slots expands the formation by its rule; the hero's place has no person.
func (r *Rally) Slots() []RallySlot {
	f := r.Formation
	var out []RallySlot
	heroX, heroY := r.centre(r.Hero.Across, r.Hero.Deep)
	for k := 0; k < f.Deep; k++ {
		for i := 0; i < f.Across; i++ {
			n := k*f.Across + i
			x, y := r.centre(i, k)
			s := RallySlot{I: n, Deep: k, Across: i, XM: round(x, 3), YM: round(y, 3), Jit: round(rallyUnit(r.Wave.Seed, n, "jit"), 4)}
			rowFull := false
			for _, d := range r.Full.DeepRows {
				rowFull = rowFull || d == k
			}
			s.Full = rowFull || math.Hypot(x-heroX, y-heroY) <= r.Full.WithinHeroM
			if i == r.Hero.Across && k == r.Hero.Deep {
				s.Hero = true
				s.Full = true
			} else if k > r.Hero.Deep && math.Abs(x-heroX) <= r.Hero.LaneM+1e-9 {
				s.Empty = true
			} else {
				s.Person = fmt.Sprintf("char.rally_%03d", n)
				s.Rule = r.People.RuleM
				if rallyUnit(r.People.Seed, n, "sex")*100 < float64(r.People.ShareFPercent) {
					s.Rule = r.People.RuleF
				}
				s.Age = r.People.age(n)
			}
			out = append(out, s)
		}
	}
	return out
}

func (p RallyPeople) age(n int) int {
	total := 0
	for _, a := range p.Ages {
		total += a.Share
	}
	at := rallyUnit(p.Seed, n, "band") * float64(total)
	for _, a := range p.Ages {
		at -= float64(a.Share)
		if at < 0 {
			return a.From + int(rallyUnit(p.Seed, n, "age")*float64(a.To-a.From+1))
		}
	}
	last := p.Ages[len(p.Ages)-1]
	return last.To
}

func round(v float64, places int) float64 {
	k := math.Pow(10, float64(places))
	return math.Round(v*k) / k
}

// readRally reads world.rally; nil when the world has none.
func readRally(world cue.Value, c Compiled) (*Rally, error) {
	v := world.LookupPath(cue.ParsePath("rally"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.rally: %w", err)
	}
	var out Rally
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("world.rally: %w", err)
	}
	env, err := rallyEnvOf(out.LevelID, c)
	if err != nil {
		return nil, fmt.Errorf("world.rally: %w", err)
	}
	if err := checkRally(out, env); err != nil {
		return nil, fmt.Errorf("world.rally: %w", err)
	}
	return &out, nil
}

// rallyRules names the people rules the rally's people wear (art.people_rules must know them and count them as worn).
func rallyRules(world cue.Value) []string {
	var names []string
	for _, key := range []string{"rule_m", "rule_f"} {
		if s, err := world.LookupPath(cue.ParsePath("rally.people." + key)).String(); err == nil {
			names = append(names, s)
		}
	}
	return names
}

func rallyEnvOf(levelID string, c Compiled) (rallyEnv, error) {
	env := rallyEnv{Rules: c.Art.PeopleRules, Bodies: c.Art.PeopleBodies, Walk: c.Walkable}
	var life struct {
		Locations map[string]struct {
			CellMM  int      `json:"cell_mm"`
			Terrain []string `json:"terrain"`
		} `json:"locations"`
	}
	if len(c.Life) > 0 {
		if err := json.Unmarshal(c.Life, &life); err != nil {
			return env, err
		}
	}
	loc, ok := life.Locations[levelID]
	if !ok {
		return env, fmt.Errorf("level %s is not a location of the life", levelID)
	}
	env.CellM = float64(loc.CellMM) / 1000
	env.Terrain = loc.Terrain
	if c.LocationSDK == nil {
		return env, fmt.Errorf("the world has no location SDK: nothing to check the hall floor against")
	}
	layout := ""
	for _, m := range c.ModularLocations {
		if m.LevelID == levelID {
			layout = m.LayoutID
		}
	}
	var level *locationsdk.RuntimeLevel
	for i := range c.LocationSDK.Levels {
		if c.LocationSDK.Levels[i].ID == layout {
			level = &c.LocationSDK.Levels[i]
		}
	}
	if level == nil || level.Navigation == nil {
		return env, fmt.Errorf("level %s has no authored layout (%q) with a navigation plane", levelID, layout)
	}
	if math.Abs(level.CellMeters-env.CellM) > 1e-9 {
		return env, fmt.Errorf("level %s: the life's cell %.3f m and the layout's %.3f m differ", levelID, env.CellM, level.CellMeters)
	}
	nav := level.Navigation
	env.FloorSlabs = map[int][]locationsdk.Rect{}
	for _, s := range nav.Surfaces {
		if s.Walkable {
			env.FloorSlabs[s.ElevationMM] = append(env.FloorSlabs[s.ElevationMM], s.Slab...)
		}
	}
	env.Entries = level.Entries
	env.Zones = map[string]locationsdk.Rect{}
	for _, in := range level.Instances {
		env.Zones[in.ID] = locationsdk.Rect{X: in.At.X, Y: in.At.Y, W: in.Width, H: in.Depth}
	}
	env.Solids = nav.Solids
	// Blocked cells, clearances and barriers (and the reserved paths below) are collected for the whole layout and are NOT filtered by deck: a cell blocked on another
	// deck refuses a place of the hall floor that is not really blocked. The check can only over-refuse (never let a bad place through); if it ever does on a
	// multi-deck hall, key them by the surface the way env.FloorSlabs is.
	for _, in := range level.Instances {
		for _, b := range in.Blocked {
			env.Blocked = append(env.Blocked, rallyNamed{b, in.ID + " (blocked cell)"})
		}
		// a column: a one-cell instance that stands up (the engineering kit's riser, a turret's foot)
		if in.Width*in.Depth == 1 && in.Height > 1 {
			env.Blocked = append(env.Blocked, rallyNamed{in.At, in.ID + " (column)"})
		}
	}
	for _, cl := range level.Clearances {
		for _, b := range cl.Cells {
			env.Blocked = append(env.Blocked, rallyNamed{b, cl.InstanceID + " (" + cl.Kind + " clearance)"})
		}
	}
	for _, b := range level.Barriers {
		env.Blocked = append(env.Blocked, rallyNamed{b.At, b.ID + " (barrier)"})
	}
	for _, p := range level.ReservedPaths {
		for _, b := range p.Cells {
			env.Reserved = append(env.Reserved, rallyNamed{b, p.ID})
		}
	}
	return env, nil
}

// cellsUnder lists the cells a disc of radius r metres at (x, y) touches.
func (e rallyEnv) cellsUnder(x, y, r float64) [][2]int {
	var out [][2]int
	x0, x1 := int(math.Floor((x-r)/e.CellM)), int(math.Floor((x+r)/e.CellM))
	y0, y1 := int(math.Floor((y-r)/e.CellM)), int(math.Floor((y+r)/e.CellM))
	for cy := y0; cy <= y1; cy++ {
		for cx := x0; cx <= x1; cx++ {
			// nearest point of the cell to the centre
			nx := math.Max(float64(cx)*e.CellM, math.Min(x, float64(cx+1)*e.CellM))
			ny := math.Max(float64(cy)*e.CellM, math.Min(y, float64(cy+1)*e.CellM))
			if math.Hypot(nx-x, ny-y) <= r {
				out = append(out, [2]int{cx, cy})
			}
		}
	}
	return out
}

// checkRally checks the rally's numbers and every place of the formation against the level's own data.
func checkRally(r Rally, env rallyEnv) error {
	f, w, h := r.Formation, r.Wave, r.Hero
	switch {
	case r.Why == "":
		return fmt.Errorf("say why the rally is in this level")
	case r.FloorMM < 0 || len(env.FloorSlabs[r.FloorMM]) == 0:
		return fmt.Errorf("floor_mm %d: the level has no walkable surface at this height", r.FloorMM)
	case r.BodyRadiusM < 0.15 || r.BodyRadiusM > 0.4:
		return fmt.Errorf("body_radius_m %v: a person's disc is 0.15..0.4 m", r.BodyRadiusM)
	case f.Across < 1 || f.Across > 40 || f.Deep < 1 || f.Deep > 20:
		return fmt.Errorf("formation %d across x %d deep: 1..40 across and 1..20 deep", f.Across, f.Deep)
	case f.StepAcrossM < 2*r.BodyRadiusM || f.StepDeepM < 2*r.BodyRadiusM || f.StepAcrossM > 2 || f.StepDeepM > 2:
		return fmt.Errorf("steps %v x %v m: at least two body radii (people do not stand in each other) and at most 2 m", f.StepAcrossM, f.StepDeepM)
	case f.StaggerM < 0 || f.StaggerM > f.StepAcrossM/2+1e-9:
		return fmt.Errorf("stagger_m %v: 0 .. half a step across", f.StaggerM)
	case w.RowMS < 0 || w.RowMS > 100 || w.JitterMS < 0 || w.JitterMS > 100:
		return fmt.Errorf("wave delays row_ms %v / jitter_ms %v: 0..100 ms", w.RowMS, w.JitterMS)
	case w.HoldS < 0.2 || w.HoldS > 3 || w.Clip == "" || w.Gesture == "":
		return fmt.Errorf("wave hold_s %v, clip %q, gesture %q: a hold of 0.2..3 s, the clip and the gesture named", w.HoldS, w.Clip, w.Gesture)
	case f.AxisAcross < 0 || f.AxisAcross >= f.Across:
		return fmt.Errorf("axis_across %d is not a place across the formation", f.AxisAcross)
	case h.Across < 0 || h.Across >= f.Across || h.Deep < 0 || h.Deep >= f.Deep:
		return fmt.Errorf("the hero's place %d,%d is not in the formation of %d x %d", h.Across, h.Deep, f.Across, f.Deep)
	case r.Platform.WM <= 0 || r.Platform.DM <= 0 || r.Platform.TopM <= 0 || r.Platform.TopM > 2 || r.Platform.Why == "":
		return fmt.Errorf("platform: a size, a top of at most 2 m (owner 10.12) and a reason")
	case r.People.Seed == 0 || len(r.People.Ages) == 0 || r.People.ShareFPercent < 0 || r.People.ShareFPercent > 100:
		return fmt.Errorf("people: a seed, ages with shares and share_f_percent within 0..100")
	}
	for i, d := range r.Full.DeepRows {
		if d < 0 || d >= f.Deep || (i > 0 && d <= r.Full.DeepRows[i-1]) {
			return fmt.Errorf("full.deep_rows %v: ascending rows inside the formation", r.Full.DeepRows)
		}
	}
	if r.Full.WithinHeroM < 0 || r.Full.WithinHeroM > 10 {
		return fmt.Errorf("full.within_hero_m %v: 0..10 m", r.Full.WithinHeroM)
	}
	if n := math.Hypot(f.Facing.X, f.Facing.Y); math.Abs(n-1) > 1e-6 {
		return fmt.Errorf("formation.facing is a unit vector of the plan (length %v)", n)
	}
	// the rules and the ages: every person's look must resolve (a body of the rule that suits the age)
	for _, name := range []string{r.People.RuleM, r.People.RuleF} {
		rule, ok := env.Rules[name]
		if !ok {
			return fmt.Errorf("people rule %q: not in art.people_rules", name)
		}
		for _, a := range r.People.Ages {
			if int64(a.From) < ageMin || int64(a.To) > ageMax || a.From > a.To || a.Share < 0 || a.Share > 100 {
				return fmt.Errorf("people ages %d..%d (share %d): within %d..%d, share 0..100", a.From, a.To, a.Share, ageMin, ageMax)
			}
			if a.Share == 0 {
				continue
			}
			for age := a.From; age <= a.To; age++ {
				suited := false
				for body, share := range rule.Bodies {
					b := env.Bodies[body]
					suited = suited || (share > 0 && age >= int(b.AgeFrom) && age <= int(b.AgeTo))
				}
				if !suited {
					return fmt.Errorf("people rule %s: no body of the rule suits the age %d", name, age)
				}
			}
		}
	}
	slots := r.Slots()
	heroes := 0
	var heroX, cx, cy float64
	for _, s := range slots {
		cx += s.XM
		cy += s.YM
		if s.Hero {
			heroes++
			heroX = s.XM
		}
	}
	if heroes != 1 {
		return fmt.Errorf("the formation has %d places for the hero: exactly one", heroes)
	}
	cx /= float64(len(slots))
	cy /= float64(len(slots))
	// the formation faces the platform
	px, py := r.Platform.XM, r.Platform.YM
	toX, toY := px-cx, py-cy
	cos := (toX*f.Facing.X + toY*f.Facing.Y) / math.Hypot(toX, toY)
	if cos < math.Cos(15*math.Pi/180) {
		return fmt.Errorf("the formation faces (%v, %v) but the platform lies %.0f degrees off its facing", f.Facing.X, f.Facing.Y, math.Acos(math.Min(cos, 1))*180/math.Pi)
	}
	if math.Abs(heroX-px) > 0.1 {
		return fmt.Errorf("the hero stands at x %.2f m, %.2f m off the speaker's axis (x %.2f)", heroX, math.Abs(heroX-px), px)
	}
	// the platform itself stands on the floor, clear of the formation
	for _, rc := range [][2]float64{{px - r.Platform.WM/2, py - r.Platform.DM/2}, {px + r.Platform.WM/2, py + r.Platform.DM/2}} {
		cxi, cyi := int(math.Floor(rc[0]/env.CellM)), int(math.Floor(rc[1]/env.CellM))
		if !env.onFloor(r.FloorMM, cxi, cyi) {
			return fmt.Errorf("the platform's corner (%.2f, %.2f) is not on the hall floor", rc[0], rc[1])
		}
	}
	// people stand apart and every place is on the floor, clear, outside reserved paths unless the rally closes them
	used := map[string]bool{}
	for _, c := range r.ClosesPaths {
		if c.ID == "" || c.Why == "" {
			return fmt.Errorf("closes_paths: the path id and the reason")
		}
		used[c.ID] = false
	}
	for _, k := range r.KeepOff {
		z, found := env.Zones[k.Instance]
		if !found || k.Why == "" || k.MarginM < 0 {
			return fmt.Errorf("keep_off %q: an instance of the level, a margin of at least 0 and a reason", k.Instance)
		}
		x0, y0 := float64(z.X)*env.CellM, float64(z.Y)*env.CellM
		x1, y1 := float64(z.X+z.W)*env.CellM, float64(z.Y+z.H)*env.CellM
		for _, s := range slots {
			dx := math.Max(math.Max(x0-s.XM, s.XM-x1), 0)
			dy := math.Max(math.Max(y0-s.YM, s.YM-y1), 0)
			if d := math.Hypot(dx, dy) - r.BodyRadiusM; d < k.MarginM-1e-9 {
				return fmt.Errorf("place %d (%.2f, %.2f) stands %.2f m from %s (%s): at least %.2f m", s.I, s.XM, s.YM, math.Max(d, 0), k.Instance, k.Why, k.MarginM)
			}
		}
	}
	for i, s := range slots {
		dx := math.Max(math.Abs(s.XM-px)-r.Platform.WM/2, 0)
		dy := math.Max(math.Abs(s.YM-py)-r.Platform.DM/2, 0)
		if math.Hypot(dx, dy) < 1.0 {
			return fmt.Errorf("place %d (%.2f, %.2f) stands %.2f m from the platform: at least 1 m", s.I, s.XM, s.YM, math.Hypot(dx, dy))
		}
		for _, o := range slots[i+1:] {
			if math.Hypot(s.XM-o.XM, s.YM-o.YM) < 2*r.BodyRadiusM-1e-9 {
				return fmt.Errorf("places %d and %d stand in each other", s.I, o.I)
			}
		}
		for _, c := range env.cellsUnder(s.XM, s.YM, r.BodyRadiusM) {
			if !env.walkable(c[0], c[1]) {
				return fmt.Errorf("place %d (%.2f, %.2f): cell %d,%d is not walkable terrain", s.I, s.XM, s.YM, c[0], c[1])
			}
			if !env.onFloor(r.FloorMM, c[0], c[1]) {
				return fmt.Errorf("place %d (%.2f, %.2f): cell %d,%d is not on the hall floor", s.I, s.XM, s.YM, c[0], c[1])
			}
			if what := env.standing(r.FloorMM, c[0], c[1]); what != "" {
				return fmt.Errorf("place %d (%.2f, %.2f): cell %d,%d is taken by %s", s.I, s.XM, s.YM, c[0], c[1], what)
			}
			if path := env.reserved(c[0], c[1]); path != "" {
				if _, closed := used[path]; !closed {
					return fmt.Errorf("place %d (%.2f, %.2f) stands on the reserved path %s: say in closes_paths that the rally closes it, with the reason", s.I, s.XM, s.YM, path)
				}
				used[path] = true
			}
		}
	}
	if err := checkRallyWalk(r, env, slots); err != nil {
		return err
	}
	var idle []string
	for id, hit := range used {
		if !hit {
			idle = append(idle, id)
		}
	}
	sort.Strings(idle)
	if len(idle) > 0 {
		return fmt.Errorf("closes_paths names %v but no place stands on them", idle)
	}
	return nil
}

// clientRally is the client's table: the formation's frame, the wave, the platform and every place with its person.
func clientRally(r *Rally) map[string]any {
	slots := r.Slots()
	rows := make([]map[string]any, 0, len(slots))
	for _, s := range slots {
		row := map[string]any{"i": s.I, "deep": s.Deep, "across": s.Across, "x_m": s.XM, "y_m": s.YM, "jit": s.Jit, "full": s.Full}
		if s.Hero {
			row["hero"] = true
		} else if s.Empty {
			row["empty"] = true
		} else {
			row["person"], row["rule"], row["age"] = s.Person, s.Rule, s.Age
		}
		rows = append(rows, row)
	}
	return map[string]any{
		"level_id": r.LevelID, "floor_m": float64(r.FloorMM) / 1000,
		"facing":   map[string]any{"x": r.Formation.Facing.X, "y": r.Formation.Facing.Y},
		"platform": map[string]any{"x_m": r.Platform.XM, "y_m": r.Platform.YM, "w_m": r.Platform.WM, "d_m": r.Platform.DM, "top_m": r.Platform.TopM},
		"wave":     map[string]any{"row_ms": r.Wave.RowMS, "jitter_ms": r.Wave.JitterMS, "seed": r.Wave.Seed, "hold_s": r.Wave.HoldS, "clip": r.Wave.Clip, "gesture": r.Wave.Gesture},
		"slots":    rows,
	}
}

// checkRallyWalk states what the rally leaves walkable (PLAN.md beat 1): on a 0.1 m grid the hero (a disc of walk.hero_r_m) walks from the level's west entrance
// to his own place between the standing people (discs of walk.person_r_m), and the strips of walk.edge_m along the west, east and south edges of the formation
// are walkable and reachable from the entrance. The reserved paths the rally closes are not obstacles for him; the level's solids, columns, clearances and
// barriers are.
func checkRallyWalk(r Rally, env rallyEnv, slots []RallySlot) error {
	w := r.Walk
	if w.HeroRM < 0.1 || w.HeroRM > 0.4 || w.PersonRM < 0.1 || w.PersonRM > r.BodyRadiusM || w.EdgeM < 0.5 || w.EdgeM > 3 {
		return fmt.Errorf("walk: hero_r_m %v and person_r_m %v within 0.1..0.4 (people at most body_radius_m), edge_m %v within 0.5..3", w.HeroRM, w.PersonRM, w.EdgeM)
	}
	if len(env.Entries) == 0 {
		return fmt.Errorf("walk: the level has no entry")
	}
	west := env.Entries[0]
	for _, e := range env.Entries {
		if e.X < west.X {
			west = e
		}
	}
	const g = 0.05
	// the grid covers the hall floor's slabs from the west edge to three metres past the formation's east edge
	fx1, fy0, fy1 := 0.0, 1e9, 0.0
	for _, sl := range env.FloorSlabs[r.FloorMM] {
		fy0 = math.Min(fy0, float64(sl.Y)*env.CellM)
		fy1 = math.Max(fy1, float64(sl.Y+sl.H)*env.CellM)
	}
	for _, s := range slots {
		fx1 = math.Max(fx1, s.XM)
	}
	fx1 += 3
	oy := math.Floor(fy0/g) * g // the grid's origin in y; x starts at 0
	nx, ny := int(fx1/g), int((fy1-oy)/g)
	ok := make([]bool, nx*ny)
	cellOK := map[[2]int]bool{}
	cellGood := func(cx, cy int) bool {
		k := [2]int{cx, cy}
		if v, seen := cellOK[k]; seen {
			return v
		}
		v := env.walkable(cx, cy) && env.onFloor(r.FloorMM, cx, cy) && env.standing(r.FloorMM, cx, cy) == ""
		cellOK[k] = v
		return v
	}
	// the points of the grid the hero's disc can stand on
	for j := 0; j < ny; j++ {
		for i := 0; i < nx; i++ {
			x, y := (float64(i)+0.5)*g, oy+(float64(j)+0.5)*g
			good := true
			for _, c := range env.cellsUnder(x, y, w.HeroRM) {
				if !cellGood(c[0], c[1]) {
					good = false
					break
				}
			}
			ok[j*nx+i] = good
		}
	}
	// the standing people
	for _, s := range slots {
		if s.Hero || s.Empty {
			continue
		}
		rad := w.PersonRM + w.HeroRM
		for j := int((s.YM - rad - oy) / g); j <= int((s.YM+rad-oy)/g); j++ {
			for i := int((s.XM - rad) / g); i <= int((s.XM+rad)/g); i++ {
				if i < 0 || j < 0 || i >= nx || j >= ny {
					continue
				}
				if math.Hypot((float64(i)+0.5)*g-s.XM, oy+(float64(j)+0.5)*g-s.YM) < rad {
					ok[j*nx+i] = false
				}
			}
		}
	}
	// breadth-first from the entrance
	sx, sy := int((float64(west.X)+0.5)*env.CellM/g), int(((float64(west.Y)+0.5)*env.CellM-oy)/g)
	if sx < 0 || sy < 0 || sx >= nx || sy >= ny || !ok[sy*nx+sx] {
		return fmt.Errorf("walk: the west entrance (cell %d,%d) is not a place the hero can stand", west.X, west.Y)
	}
	seen := make([]bool, nx*ny)
	queue := []int{sy*nx + sx}
	seen[sy*nx+sx] = true
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		px, py := p%nx, p/nx
		for _, d := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			qx, qy := px+d[0], py+d[1]
			if qx < 0 || qy < 0 || qx >= nx || qy >= ny || seen[qy*nx+qx] || !ok[qy*nx+qx] {
				continue
			}
			seen[qy*nx+qx] = true
			queue = append(queue, qy*nx+qx)
		}
	}
	var hx, hy float64
	for _, s := range slots {
		if s.Hero {
			hx, hy = s.XM, s.YM
		}
	}
	if !seen[int((hy-oy)/g)*nx+int(hx/g)] {
		return fmt.Errorf("walk: the hero (disc %.2f m) cannot reach his place (%.2f, %.2f) from the west entrance between people of disc %.2f m: widen the steps or the lane", w.HeroRM, hx, hy, w.PersonRM)
	}
	// the strips along the west, east and south edges of the formation
	minX, maxX, minY, maxY := 1e9, -1e9, 1e9, -1e9
	for _, s := range slots {
		minX, maxX = math.Min(minX, s.XM), math.Max(maxX, s.XM)
		minY, maxY = math.Min(minY, s.YM), math.Max(maxY, s.YM)
	}
	minX -= r.BodyRadiusM
	maxX += r.BodyRadiusM
	maxY += r.BodyRadiusM
	reach := func(x, y float64) bool {
		i, j := int(x/g), int((y-oy)/g)
		return i >= 0 && j >= 0 && i < nx && j < ny && seen[j*nx+i]
	}
	mid := w.EdgeM / 2
	for _, strip := range []struct {
		name           string
		x0, y0, x1, y1 float64
	}{
		{"west", minX - mid, minY, minX - mid, maxY},
		{"east", maxX + mid, minY, maxX + mid, maxY},
		{"south", minX, maxY + mid, maxX, maxY + mid},
	} {
		for t := 0.0; t <= 1.0+1e-9; t += 0.02 {
			x, y := strip.x0+(strip.x1-strip.x0)*t, strip.y0+(strip.y1-strip.y0)*t
			if !reach(x, y) {
				return fmt.Errorf("walk: the %s edge of the square is not walkable at (%.2f, %.2f), the strip of %.1f m beside the formation must stay open and reachable", strip.name, x, y, w.EdgeM)
			}
		}
	}
	return nil
}
