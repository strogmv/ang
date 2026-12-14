package gamepoc

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"

	"cuelang.org/go/cue"
)

// RallyScene is world.rally_scene: the rally in the transport hub as a story (the conversation dlg.rally, one node per beat) around the
// formation of rally.go. The scene's data says who of the world stands on which place of the formation, how far a person sees the hero's
// hands, and which turrets of the post see the hero's place over the heads. ANG works out, by that one rule and from the places alone, who
// witnessed every fact that carries rally_witness, and puts them in the fact's known_by: no list of witnesses is written by hand, and a
// moved place or a changed rule moves them. The client gets the table (cast, cameras, portraits, the beats of the talk) as presentation.
type RallyScene struct {
	Conversation string                 `json:"conversation"`
	Quest        string                 `json:"quest"`
	HeroCell     struct{ X, Y int }     `json:"hero_cell"`
	Arrival      ConvBeat               `json:"arrival"`
	Portraits    map[string]RallyAbout  `json:"portraits"`
	Cameras      map[string]RallyCamera `json:"cameras"`
	Cast         []RallyCast            `json:"cast"`
	Witness      RallyWitness           `json:"witness"`
	witnesses    map[string][]string    // rule name -> persons, worked out by ApplyWitnesses
	castSlots    map[string]int         // person -> index of the place in Rally.Slots()
}

type RallyAbout struct {
	About string `json:"about"`
}

type RallyCamera struct {
	Shot  string `json:"shot"`
	View  string `json:"view"`
	About string `json:"about"`
}

type RallyCast struct {
	Person string `json:"person"`
	Role   string `json:"role"`
	Why    string `json:"why"`
	Place  struct {
		Rel *RallyPlaceRef `json:"rel,omitempty"`
		At  *RallyPlaceRef `json:"at,omitempty"`
	} `json:"place"`
}

type RallyPlaceRef struct {
	Across int `json:"across"`
	Deep   int `json:"deep"`
}

type RallyWitness struct {
	Ranks struct {
		SideM  float64 `json:"side_m"`
		SightM float64 `json:"sight_m"`
		FovDeg float64 `json:"fov_deg"`
	} `json:"ranks"`
	Post struct {
		RangeM float64 `json:"range_m"`
		HeadM  float64 `json:"head_m"`
	} `json:"post"`
}

// ConvBeat is what the scene around a conversation does while a node is on (the rally: what the ranks do, the portrait the column shows,
// the camera the client plays, whether the hero's full HUD may open).
type ConvBeat struct {
	Ranks    string `json:"ranks"`
	Portrait string `json:"portrait"`
	Camera   string `json:"camera"`
	Hud      string `json:"hud,omitempty"`
}

var (
	rallyBeatRanks = map[string]bool{"silent": true, "shout": true, "wave": true, "step_in": true, "visors": true, "leave": true}
	rallyWord      = regexp.MustCompile(`^[a-z_]+$`)
	rallyCamWord   = regexp.MustCompile(`^rally\.cam\.[a-z0-9_]+$`)
)

// readRallyScene reads world.rally_scene (nil when the world has none) and checks it against the formation, the people of the life, the
// post's turrets and the level's solids. It does not touch the facts: ApplyRallyWitnesses does, after memory is read.
func readRallyScene(world cue.Value, c *Compiled) (*RallyScene, error) {
	v := world.LookupPath(cue.ParsePath("rally_scene"))
	if !v.Exists() {
		return nil, nil
	}
	var s RallyScene
	if err := decodeStrict(v, "world.rally_scene", &s); err != nil {
		return nil, err
	}
	if c.Rally == nil {
		return nil, fmt.Errorf("world.rally_scene: the scene stands on world.rally (the formation), the world has none")
	}
	env, err := rallyEnvOf(c.Rally.LevelID, *c)
	if err != nil {
		return nil, fmt.Errorf("world.rally_scene: %w", err)
	}
	if err := s.check(c, env); err != nil {
		return nil, fmt.Errorf("world.rally_scene: %w", err)
	}
	if err := s.work(c, env); err != nil {
		return nil, fmt.Errorf("world.rally_scene: %w", err)
	}
	return &s, nil
}

func (s *RallyScene) check(c *Compiled, env rallyEnv) error {
	r := c.Rally
	var life struct {
		Actors []struct {
			ID string `json:"id"`
		} `json:"actors"`
	}
	if err := json.Unmarshal(c.Life, &life); err != nil {
		return err
	}
	actors := map[string]bool{}
	for _, a := range life.Actors {
		actors[a.ID] = true
	}
	if c.Memory == nil || c.Conversations[s.Conversation] == nil || !c.Conversations[s.Conversation].Event {
		return fmt.Errorf("conversation %q must be an event conversation of world.conversations", s.Conversation)
	}
	if c.Conversations[s.Conversation].StageLevel != r.LevelID {
		return fmt.Errorf("conversation %s stages on %s, the rally's level is %s", s.Conversation, c.Conversations[s.Conversation].StageLevel, r.LevelID)
	}
	if _, ok := c.Memory.Quests[s.Quest]; !ok {
		return fmt.Errorf("quest %q is not in world.memory.quests", s.Quest)
	}
	// the hero's cell is the formation's rule, floor(metres / cell)
	hx, hy := r.centre(r.Hero.Across, r.Hero.Deep)
	if cx, cy := int(math.Floor(hx/env.CellM+1e-9)), int(math.Floor(hy/env.CellM+1e-9)); cx != s.HeroCell.X || cy != s.HeroCell.Y {
		return fmt.Errorf("hero_cell %d,%d is not the cell of the hero's place (%.2f, %.2f m = cell %d,%d)", s.HeroCell.X, s.HeroCell.Y, hx, hy, cx, cy)
	}
	if err := s.checkBeat("arrival", s.Arrival); err != nil {
		return err
	}
	for id := range s.Portraits {
		if !rallyWord.MatchString(id) {
			return fmt.Errorf("portrait id %q", id)
		}
	}
	for id, cam := range s.Cameras {
		if !rallyCamWord.MatchString(id) || cam.Shot == "" || (cam.View != "ortho" && cam.View != "participant" && cam.View != "cine") || cam.About == "" {
			return fmt.Errorf("camera %q: id rally.cam.*, a shot, a view of ortho|participant|cine and what it is about", id)
		}
	}
	w := s.Witness
	if w.Ranks.SideM <= 0 || w.Ranks.SightM < w.Ranks.SideM || w.Ranks.FovDeg <= 0 || w.Ranks.FovDeg > 360 {
		return fmt.Errorf("witness.ranks: side_m > 0, sight_m >= side_m, fov_deg within 0..360")
	}
	if w.Post.RangeM <= 0 || w.Post.HeadM <= 0 || w.Post.HeadM > 2 {
		return fmt.Errorf("witness.post: range_m and head_m (0..2 m)")
	}
	if c.TurretWatch == nil || len(c.TurretWatch.Posts) == 0 {
		return fmt.Errorf("witness.post: the world has no turret post")
	}
	// the witnesses are the guards of the post that sees (derived from the Life schedules in turret_watch): each must be a person of the life
	for _, p := range c.TurretWatch.Posts {
		for _, g := range p.Guards {
			if !actors[g] {
				return fmt.Errorf("witness.post: guard %s of post %s is not a person of the life", g, p.ID)
			}
		}
	}
	// the cast: each on a different, real place of a person (not the hero's, not the empty lane), each a person of the life
	slots := r.Slots()
	s.castSlots = map[string]int{}
	taken := map[int]string{}
	for i, cast := range s.Cast {
		at := fmt.Sprintf("cast[%d] %s", i, cast.Person)
		if !actors[cast.Person] || !rallyWord.MatchString(cast.Role) || cast.Why == "" {
			return fmt.Errorf("%s: a person of the life, a role word and why", at)
		}
		if _, dup := s.castSlots[cast.Person]; dup {
			return fmt.Errorf("%s: stands twice", at)
		}
		var across, deep int
		switch {
		case cast.Place.Rel != nil && cast.Place.At == nil:
			across, deep = r.Hero.Across+cast.Place.Rel.Across, r.Hero.Deep+cast.Place.Rel.Deep
		case cast.Place.At != nil && cast.Place.Rel == nil:
			across, deep = cast.Place.At.Across, cast.Place.At.Deep
		default:
			return fmt.Errorf("%s: the place is rel or at, one of them", at)
		}
		if across < 0 || across >= r.Formation.Across || deep < 0 || deep >= r.Formation.Deep {
			return fmt.Errorf("%s: place %d,%d is outside the formation (%d across, %d deep)", at, across, deep, r.Formation.Across, r.Formation.Deep)
		}
		idx := deep*r.Formation.Across + across
		if slots[idx].Hero || slots[idx].Empty {
			return fmt.Errorf("%s: place %d,%d is the hero's own or the empty lane behind him", at, across, deep)
		}
		if other, ok := taken[idx]; ok {
			return fmt.Errorf("%s: place %d,%d is already %s's", at, across, deep, other)
		}
		taken[idx] = cast.Person
		s.castSlots[cast.Person] = idx
	}
	return nil
}

func (s *RallyScene) checkBeat(where string, b ConvBeat) error {
	if !rallyBeatRanks[b.Ranks] {
		return fmt.Errorf("%s: ranks %q is not silent, shout, wave, step_in, visors or leave", where, b.Ranks)
	}
	if _, ok := s.Portraits[b.Portrait]; !ok {
		return fmt.Errorf("%s: portrait %q is not in world.rally_scene.portraits", where, b.Portrait)
	}
	if _, ok := s.Cameras[b.Camera]; !ok {
		return fmt.Errorf("%s: camera %q is not in world.rally_scene.cameras", where, b.Camera)
	}
	if b.Hud != "" && b.Hud != "full" {
		return fmt.Errorf("%s: hud %q is full or absent", where, b.Hud)
	}
	return nil
}

// work gives the two witness rules their people: ranks (who of the cast sees the hero's hands) and post (the guards, when a turret sees the hero's head).
func (s *RallyScene) work(c *Compiled, env rallyEnv) error {
	r := c.Rally
	hx, hy := r.centre(r.Hero.Across, r.Hero.Deep)
	fx, fy := r.Formation.Facing.X, r.Formation.Facing.Y
	if n := math.Hypot(fx, fy); n > 0 {
		fx, fy = fx/n, fy/n
	}
	w := s.Witness
	var ranks []string
	for _, cast := range s.Cast {
		idx := s.castSlots[cast.Person]
		px, py := r.centre(idx%r.Formation.Across, idx/r.Formation.Across)
		d := math.Hypot(hx-px, hy-py)
		seen := d <= w.Ranks.SideM+1e-9
		if !seen && d <= w.Ranks.SightM+1e-9 {
			// the angle between where the formation faces and the direction to the hero; inside half the field of view is seen
			cos := ((hx-px)*fx + (hy-py)*fy) / d
			seen = math.Acos(math.Max(-1, math.Min(1, cos)))*180/math.Pi <= w.Ranks.FovDeg/2+1e-9
		}
		if seen {
			ranks = append(ranks, cast.Person)
		}
	}
	sort.Strings(ranks)
	if len(ranks) == 0 {
		return fmt.Errorf("nobody of the cast sees the hero's place: the ranks rule gives no witness")
	}
	rule := c.TurretWatch.Rule
	floorMM := float64(r.FloorMM)
	var post []string
	for _, p := range c.TurretWatch.Posts {
		if len(p.PivotM) != 3 {
			continue
		}
		dx, dy := hx-p.PivotM[0], hy-p.PivotM[1]
		flat := math.Hypot(dx, dy)
		if flat > w.Post.RangeM || flat == 0 {
			continue
		}
		pan := math.Mod(math.Atan2(dy, dx)*180/math.Pi-p.FacingDeg+540, 360) - 180
		tilt := math.Atan2(w.Post.HeadM-p.PivotM[2], flat) * 180 / math.Pi
		if math.Abs(pan) > rule.PanHalfRangeDeg || tilt < rule.TiltMinDeg || tilt > rule.TiltMaxDeg {
			continue
		}
		// the line of sight over the heads: no solid of the level between the pivot and the hero's head (the ends are the post's own foot and the hero)
		clear := true
		steps := int(flat / 0.05)
		for i := 10; i < steps-6 && clear; i++ {
			t := float64(i) / float64(steps)
			x, y, z := p.PivotM[0]+dx*t, p.PivotM[1]+dy*t, floorMM+(p.PivotM[2]+(w.Post.HeadM-p.PivotM[2])*t)*1000
			cx, cy := int(math.Floor(x/env.CellM)), int(math.Floor(y/env.CellM))
			for _, sp := range env.Solids {
				rc := sp.Rect
				if cx >= rc.X && cx < rc.X+rc.W && cy >= rc.Y && cy < rc.Y+rc.H && float64(sp.BottomMM) < z && z < float64(sp.TopMM) {
					clear = false
					break
				}
			}
		}
		if clear {
			// the guards of the post that sees the head, and only those: a guard of a post that is blind here knows nothing
			for _, g := range p.Guards {
				if !slices.Contains(post, g) {
					post = append(post, g)
				}
			}
		}
	}
	sort.Strings(post)
	if len(post) == 0 {
		return fmt.Errorf("no turret of the post sees the hero's place (range %.0f m, the pan and tilt limits, the level's solids): the post rule gives no witness", w.Post.RangeM)
	}
	s.witnesses = map[string][]string{"ranks": ranks, "post": post}
	return nil
}

// ApplyRallyWitnesses adds the people the rule names to the known_by of every fact that carries rally_witness, and checks every beat of the
// scene's conversation. A fact that names a rule when the world has no scene, or an unknown rule, stops the generation.
func ApplyRallyWitnesses(c *Compiled) error {
	if c.Memory == nil {
		return nil
	}
	for _, id := range sortedKeys(c.Memory.Facts) {
		f := c.Memory.Facts[id]
		if f.RallyWitness == "" {
			continue
		}
		if c.RallyScene == nil {
			return fmt.Errorf("world.memory.facts.%s: rally_witness needs world.rally_scene", id)
		}
		people, ok := c.RallyScene.witnesses[f.RallyWitness]
		if !ok {
			return fmt.Errorf("world.memory.facts.%s: rally_witness %q is ranks or post", id, f.RallyWitness)
		}
		known := map[string]bool{}
		for _, p := range f.KnownBy {
			known[p] = true
		}
		for _, p := range people {
			if !known[p] {
				f.KnownBy = append(f.KnownBy, p)
			}
		}
		sort.Strings(f.KnownBy)
	}
	for _, conv := range sortedKeys(c.Conversations) {
		for _, node := range sortedKeys(c.Conversations[conv].Nodes) {
			b := c.Conversations[conv].Nodes[node].Beat
			if b == nil {
				continue
			}
			if c.RallyScene == nil {
				return fmt.Errorf("world.conversations.%s.%s: a beat needs world.rally_scene", conv, node)
			}
			if err := c.RallyScene.checkBeat(fmt.Sprintf("world.conversations.%s.%s.beat", conv, node), *b); err != nil {
				return err
			}
		}
	}
	return nil
}

// overlayRallyScene adds the scene to the client's table of the rally (rally.go clientRally): the cast stands on its places (the place's
// person is the person of the world, not the anonymous one), and the cameras, portraits and the beat of every node of the conversation.
func overlayRallyScene(table map[string]any, c *Compiled) {
	s := c.RallyScene
	if s == nil {
		return
	}
	if rows, ok := table["slots"].([]map[string]any); ok {
		for person, idx := range s.castSlots {
			if idx >= 0 && idx < len(rows) {
				rows[idx]["person"] = person
			}
		}
	}
	portraits := map[string]any{}
	for id, p := range s.Portraits {
		portraits[id] = map[string]any{"about": p.About}
	}
	cameras := map[string]any{}
	for id, cam := range s.Cameras {
		cameras[id] = map[string]any{"shot": cam.Shot, "view": cam.View, "about": cam.About}
	}
	cast := []map[string]any{}
	for _, cc := range s.Cast {
		idx := s.castSlots[cc.Person]
		cast = append(cast, map[string]any{"person": cc.Person, "role": cc.Role, "slot": idx, "across": idx % c.Rally.Formation.Across, "deep": idx / c.Rally.Formation.Across})
	}
	beats := map[string]any{}
	if conv := c.Conversations[s.Conversation]; conv != nil {
		for id, n := range conv.Nodes {
			if n.Beat != nil {
				beats[id] = n.Beat
			}
		}
	}
	witnesses := map[string]any{}
	for rule, people := range s.witnesses {
		witnesses[rule] = people
	}
	table["scene"] = map[string]any{
		"conversation": s.Conversation, "quest": s.Quest, "hero_cell": map[string]any{"x": s.HeroCell.X, "y": s.HeroCell.Y},
		"arrival": s.Arrival, "portraits": portraits, "cameras": cameras, "cast": cast, "beats": beats, "witnesses": witnesses,
	}
}
