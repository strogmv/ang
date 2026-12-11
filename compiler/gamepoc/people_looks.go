package gamepoc

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"sort"
	"strings"
)

// People looks (character bench to the game, merge lane B: design/characters/bench-to-game-v1/MERGE-PEOPLE-BRIEF.md). Every person in the
// game is one of a few bodies of the character bench on the one skeleton (people_skeleton.go), dressed by a look: the head, the hair tone,
// the cloth tone and the height. Variety comes from looks on bodies, not from a model per person (owner 09.12). This file replaces the
// former looks, population looks, outfit rules and wardrobe of the old shared rig.
//
//   - world.art.people_bodies: the bodies (id = the person pack people/<id>.scn of tools/godot-link/prepare_people.py), their sex, ages,
//     built height and the heads (busts of the bench) each may wear;
//   - world.art.looks: the look of one named person (head, tones, height, carriage, machine);
//   - world.art.people_rules: the look of a crowd kind or of people of the world by a general rule: shares of bodies, heads, tones and
//     heights picked by the hash of the person's id (stable for him on every machine); bands by age (grey hair, worn cloth);
//   - world.art.person_looks (person -> look) and world.art.person_populations (person -> rule and age) say who wears what.
// Presentation only: the server reads none of it, except the biomonitor wearers (biomonitor.go), which a look names with `biomonitor`.

// PeopleBody is one body of the character bench: a pack of the game.
type PeopleBody struct {
	ID  string `json:"id"`
	Sex string `json:"sex"`
	// Ages: the adult ages the body suits (a young face on a young body; a crowd rule takes only the bodies that suit a person's age).
	AgeFrom int64 `json:"age_from"`
	AgeTo   int64 `json:"age_to"`
	// HeightM: the body as the pack was built (tools/rig/figures.json): a look draws it at its own height by a uniform scale.
	HeightM float64 `json:"height_m"`
	// Heads: the heads this body wears (the bench's busts, `own` — the model's own head), each with the ages it suits.
	Heads []PeopleHead `json:"heads"`
	Note  string       `json:"note"`
}

// PeopleHead names a head of the bench (tools/char-bench/head_swap.gd, busts in .local/people-meshy-v1/busts) and the ages it suits.
type PeopleHead struct {
	ID      string `json:"id"`
	AgeFrom int64  `json:"age_from"`
	AgeTo   int64  `json:"age_to"`
}

// PeopleLook: one look. Every field but the body is optional: a missing head is the body's own, a missing tone is the model's.
type PeopleLook struct {
	ID    string `json:"id"`
	Body  string `json:"body"`
	Caste string `json:"caste"`
	// HeightM: the drawn crown-to-sole height in metres (adult: 1.45..2.05). Nil: the body as built.
	HeightM  *float64 `json:"height_m,omitempty"`
	Head     string   `json:"head,omitempty"`
	HairTone string   `json:"hair_tone,omitempty"`
	Cloth    string   `json:"cloth,omitempty"`
	// Headgear: "helmet", the hard hat of the bench (tools/char-bench/helmet.gd) over a bald bust; empty: none.
	Headgear string `json:"headgear,omitempty"`
	// Machine: an android (owner 29.11: it does not breathe and does not sway; it stands motionless).
	Machine bool `json:"machine,omitempty"`
	// Biomonitor: the person carries the armour's biomonitor row (world.biomonitor): the server publishes his readings. Drawn only on a body
	// with the armour, which no bench body has yet.
	Biomonitor bool         `json:"biomonitor,omitempty"`
	Posture    *LookPosture `json:"posture,omitempty"`
	Note       string       `json:"note"`
}

// PeopleRule: how the people of a crowd kind (a visitor kind's `look`) or of the world by a general rule are dressed. Each map is
// {option: share}; the person takes one option by a hash of his id and the option's name.
type PeopleRule struct {
	Caste     string           `json:"caste"`
	Bodies    map[string]int64 `json:"bodies"`
	Heads     map[string]int64 `json:"heads,omitempty"`
	HairTones map[string]int64 `json:"hair_tones"`
	Cloths    map[string]int64 `json:"cloths"`
	// HeightM: the spread of heights as a share of the body's built height: each person between Min and Max (metres by body = the factor
	// times the body's height), picked by his id.
	HeightM *PopulationHeight `json:"height_m,omitempty"`
	// Ages: from an age up (the highest band reached) other hair tones and cloth tones (grey hair, worn cloth).
	Ages    []PeopleRuleAge `json:"ages,omitempty"`
	Posture *LookPosture    `json:"posture,omitempty"`
	// Headgear: every person of the rule wears this ("helmet", see PeopleLook).
	Headgear string `json:"headgear,omitempty"`
	Note     string `json:"note"`
}

type PeopleRuleAge struct {
	FromAge   int64            `json:"from_age"`
	HairTones map[string]int64 `json:"hair_tones,omitempty"`
	Cloths    map[string]int64 `json:"cloths,omitempty"`
}

// PersonPopulation: a person of the world drawn by a rule, with his age from data.
type PersonPopulation struct {
	Population string `json:"population"`
	Age        int64  `json:"age"`
}

const (
	lookMinHeightM = 1.45
	lookMaxHeightM = 2.05
)

var (
	lookID         = regexp.MustCompile(`^look\.[a-z0-9_]+$`)
	lookPlainName  = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	personID       = regexp.MustCompile(`^char\.[a-z0-9_.]+$`)
	hexColour      = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	headName       = regexp.MustCompile(`^(own|[a-z0-9][a-z0-9-]*)$`)
	bodyName       = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	lookCastes     = map[string]bool{"silver": true, "bronze": true, "copper": true, "gold": true}
	ageMin, ageMax = int64(16), int64(90)
)

func sharesOK(where string, m map[string]int64, name func(string) bool, need bool) error {
	if need && len(m) == 0 {
		return fmt.Errorf("%s: name at least one option with a share", where)
	}
	total := int64(0)
	for k, v := range m {
		if !name(k) {
			return fmt.Errorf("%s: unknown option %q", where, k)
		}
		if v < 0 || v > 100 {
			return fmt.Errorf("%s: the share of %s must be within 0..100", where, k)
		}
		total += v
	}
	if need && total == 0 {
		return fmt.Errorf("%s: every share is 0", where)
	}
	return nil
}

func checkHeight(where string, h float64) error {
	if math.IsNaN(h) || h < lookMinHeightM || h > lookMaxHeightM {
		return fmt.Errorf("%s: height_m %g is not an adult's height (%g..%g m)", where, h, lookMinHeightM, lookMaxHeightM)
	}
	return nil
}

// checkPeople validates the bodies, looks, rules and who wears what; visitors may be nil (a world without them).
func checkPeople(a Art, person func(string) bool, visitors *VisitorCatalog, wornBy ...string) error {
	if err := checkPostureAge(a.PostureAge); err != nil {
		return err
	}
	if err := checkBreathing(a.Breathing); err != nil {
		return err
	}
	for id, b := range a.PeopleBodies {
		if !bodyName.MatchString(id) || b.ID != id {
			return fmt.Errorf("art.people_bodies %q: the id must be the pack's name and equal its key", id)
		}
		if b.Sex != "m" && b.Sex != "f" {
			return fmt.Errorf("art.people_bodies %s: sex is m or f", id)
		}
		if b.AgeFrom < ageMin || b.AgeTo > ageMax || b.AgeFrom > b.AgeTo {
			return fmt.Errorf("art.people_bodies %s: ages %d..%d are not within %d..%d", id, b.AgeFrom, b.AgeTo, ageMin, ageMax)
		}
		if err := checkHeight("art.people_bodies "+id, b.HeightM); err != nil {
			return err
		}
		own := false
		seen := map[string]bool{}
		for _, h := range b.Heads {
			if !headName.MatchString(h.ID) || seen[h.ID] {
				return fmt.Errorf("art.people_bodies %s: head %q is not a plain name, or twice", id, h.ID)
			}
			seen[h.ID] = true
			own = own || h.ID == "own"
			if h.AgeFrom < ageMin || h.AgeTo > ageMax || h.AgeFrom > h.AgeTo {
				return fmt.Errorf("art.people_bodies %s: head %s ages %d..%d are not within %d..%d", id, h.ID, h.AgeFrom, h.AgeTo, ageMin, ageMax)
			}
		}
		if !own {
			return fmt.Errorf("art.people_bodies %s: every body has its own head (`own`)", id)
		}
		if b.Note == "" {
			return fmt.Errorf("art.people_bodies %s: say in note why this body is in the game", id)
		}
	}
	headOf := func(body, head string) bool {
		for _, h := range a.PeopleBodies[body].Heads {
			if h.ID == head {
				return true
			}
		}
		return false
	}
	for key, l := range a.Looks {
		if !lookID.MatchString(key) || l.ID != key {
			return fmt.Errorf("art.looks %q: the id must be look.<name> and equal its key", key)
		}
		if _, ok := a.PeopleBodies[l.Body]; !ok {
			return fmt.Errorf("art.looks %s: unknown body %q", key, l.Body)
		}
		if !lookCastes[l.Caste] {
			return fmt.Errorf("art.looks %s: unknown caste %q", key, l.Caste)
		}
		if l.HeightM != nil {
			if err := checkHeight("art.looks "+key, *l.HeightM); err != nil {
				return err
			}
		}
		if l.Headgear != "" && l.Headgear != "helmet" {
			return fmt.Errorf("art.looks %s: unknown headgear %q (helmet or none)", key, l.Headgear)
		}
		if l.Head != "" && !headOf(l.Body, l.Head) {
			return fmt.Errorf("art.looks %s: body %s does not wear the head %q", key, l.Body, l.Head)
		}
		for what, c := range map[string]string{"hair_tone": l.HairTone, "cloth": l.Cloth} {
			if c != "" && !hexColour.MatchString(c) {
				return fmt.Errorf("art.looks %s: %s %q is not #RRGGBB", key, what, c)
			}
		}
		if l.Posture != nil {
			if err := checkPostureGroups("art.looks "+key, *l.Posture); err != nil {
				return err
			}
		}
		if l.Note == "" {
			return fmt.Errorf("art.looks %s: say in note who this look is", key)
		}
	}
	for id, look := range a.PersonLooks {
		if !personID.MatchString(id) || !person(id) {
			return fmt.Errorf("art.person_looks %s: no such person in world.persons", id)
		}
		if _, ok := a.Looks[look]; !ok {
			return fmt.Errorf("art.person_looks %s: unknown look %q", id, look)
		}
	}
	worn := map[string]bool{}
	if visitors != nil {
		for _, k := range visitors.Kinds {
			worn[k.Look] = true
		}
	}
	for _, name := range wornBy { // rules worn by people that are not persons of the world's registry (the rally's formation, rally.go)
		worn[name] = true
	}
	for id, pp := range a.PersonPopulations {
		if !personID.MatchString(id) || !person(id) {
			return fmt.Errorf("art.person_populations %s: no such person in world.persons", id)
		}
		if _, ok := a.PersonLooks[id]; ok {
			return fmt.Errorf("art.person_populations %s: the person also has a look of his own in art.person_looks", id)
		}
		if _, ok := a.PeopleRules[pp.Population]; !ok {
			return fmt.Errorf("art.person_populations %s: unknown people rule %q", id, pp.Population)
		}
		if pp.Age < ageMin || pp.Age > ageMax {
			return fmt.Errorf("art.person_populations %s: age %d is not within %d..%d", id, pp.Age, ageMin, ageMax)
		}
		worn[pp.Population] = true
	}
	for name, r := range a.PeopleRules {
		if !lookPlainName.MatchString(name) {
			return fmt.Errorf("art.people_rules %q: a rule is a plain name (the look of a visitor kind)", name)
		}
		if !worn[name] {
			return fmt.Errorf("art.people_rules %s: no kind of world.visitors wears this rule and no person of art.person_populations or of world.rally", name)
		}
		if !lookCastes[r.Caste] {
			return fmt.Errorf("art.people_rules %s: unknown caste %q", name, r.Caste)
		}
		if r.Headgear != "" && r.Headgear != "helmet" {
			return fmt.Errorf("art.people_rules %s: unknown headgear %q (helmet or none)", name, r.Headgear)
		}
		where := "art.people_rules " + name
		if err := sharesOK(where+" bodies", r.Bodies, func(b string) bool { _, ok := a.PeopleBodies[b]; return ok }, true); err != nil {
			return err
		}
		if err := sharesOK(where+" hair_tones", r.HairTones, hexColour.MatchString, true); err != nil {
			return err
		}
		if err := sharesOK(where+" cloths", r.Cloths, hexColour.MatchString, true); err != nil {
			return err
		}
		heads := func(h string) bool {
			for b := range r.Bodies {
				if !headOf(b, h) {
					return false
				}
			}
			return true
		}
		if err := sharesOK(where+" heads", r.Heads, heads, false); err != nil {
			return fmt.Errorf("%w (every body of the rule must wear the head)", err)
		}
		if h := r.HeightM; h != nil {
			if math.IsNaN(h.Min) || math.IsNaN(h.Max) || h.Min < 0.9 || h.Max > 1.1 || h.Min > h.Max {
				return fmt.Errorf("%s: height_m is the factor of the body's built height, min..max within 0.9..1.1 with min <= max", where)
			}
		}
		last := int64(-1)
		for _, band := range r.Ages {
			if band.FromAge < ageMin || band.FromAge > ageMax || band.FromAge <= last {
				return fmt.Errorf("%s: ages must ascend within %d..%d", where, ageMin, ageMax)
			}
			last = band.FromAge
			if len(band.HairTones) == 0 && len(band.Cloths) == 0 {
				return fmt.Errorf("%s: the band from %d changes nothing", where, band.FromAge)
			}
			if err := sharesOK(where+" ages hair_tones", band.HairTones, hexColour.MatchString, false); err != nil {
				return err
			}
			if err := sharesOK(where+" ages cloths", band.Cloths, hexColour.MatchString, false); err != nil {
				return err
			}
		}
		if r.Posture != nil {
			if err := checkPostureGroups(where, *r.Posture); err != nil {
				return err
			}
		}
		if r.Note == "" {
			return fmt.Errorf("%s: say in note who these people are", where)
		}
	}
	return nil
}

func sortedShares(m map[string]int64) []map[string]any {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, map[string]any{"id": k, "share": m[k]})
	}
	return out
}

// clientPeople is the Godot projection: bodies, looks, rules (sorted by id; the shares sorted by option name, so the client's pick by
// hash of an id is the same on every machine) and who wears what.
func clientPeople(a Art) map[string]any {
	ids := make([]string, 0, len(a.PeopleBodies))
	for id := range a.PeopleBodies {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	bodies := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		b := a.PeopleBodies[id]
		bodies = append(bodies, map[string]any{"id": id, "sex": b.Sex, "age_from": b.AgeFrom, "age_to": b.AgeTo, "height_m": b.HeightM,
			"pack": "res://actors-assets/people/" + id + ".scn", "gait": "res://actors-assets/people/" + id + "-gait.json", "heads": b.Heads})
	}
	ids = ids[:0]
	for id := range a.Looks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	looks := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		l := a.Looks[id]
		row := map[string]any{"id": id, "body": l.Body, "caste": l.Caste}
		if l.HeightM != nil {
			row["height_m"] = *l.HeightM
		}
		if l.Head != "" {
			row["head"] = l.Head
		}
		if l.HairTone != "" {
			row["hair_tone"] = l.HairTone
		}
		if l.Cloth != "" {
			row["cloth"] = l.Cloth
		}
		if l.Headgear != "" {
			row["headgear"] = l.Headgear
		}
		if l.Machine {
			row["machine"] = true
		}
		if l.Biomonitor {
			row["biomonitor"] = true
		}
		if l.Posture != nil {
			row["posture"] = l.Posture
		}
		looks = append(looks, row)
	}
	ids = ids[:0]
	for id := range a.PeopleRules {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rules := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		r := a.PeopleRules[id]
		row := map[string]any{"id": id, "caste": r.Caste, "bodies": sortedShares(r.Bodies), "hair_tones": sortedShares(r.HairTones), "cloths": sortedShares(r.Cloths)}
		if len(r.Heads) > 0 {
			row["heads"] = sortedShares(r.Heads)
		}
		if r.Headgear != "" {
			row["headgear"] = r.Headgear
		}
		if r.HeightM != nil {
			row["height_m"] = map[string]float64{"min": r.HeightM.Min, "max": r.HeightM.Max}
		}
		if len(r.Ages) > 0 {
			bands := make([]map[string]any, 0, len(r.Ages))
			for _, band := range r.Ages {
				b := map[string]any{"from_age": band.FromAge}
				if len(band.HairTones) > 0 {
					b["hair_tones"] = sortedShares(band.HairTones)
				}
				if len(band.Cloths) > 0 {
					b["cloths"] = sortedShares(band.Cloths)
				}
				bands = append(bands, b)
			}
			row["ages"] = bands
		}
		if r.Posture != nil {
			row["posture"] = r.Posture
		}
		rules = append(rules, row)
	}
	return map[string]any{"bodies": bodies, "looks": looks, "rules": rules}
}

func clientPersonLooks(a Art) []map[string]any {
	ids := make([]string, 0, len(a.PersonLooks))
	for id := range a.PersonLooks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		out = append(out, map[string]any{"id": id, "look": a.PersonLooks[id]})
	}
	return out
}

// clientPersonPopulations: one row per person (sorted by id): his rule and age.
func clientPersonPopulations(a Art) []map[string]any {
	ids := make([]string, 0, len(a.PersonPopulations))
	for id := range a.PersonPopulations {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		pp := a.PersonPopulations[id]
		out = append(out, map[string]any{"id": id, "population": pp.Population, "age": pp.Age})
	}
	return out
}

// PopulationHeight is a range (a factor of a body's built height in a rule).
type PopulationHeight struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

var lookSHA = regexp.MustCompile(`^[0-9a-f]{64}$`)

func lookPath(p, suffix string) bool {
	clean := path.Clean(p)
	return p != "" && clean == p && !path.IsAbs(p) && !strings.Contains(p, "\\") && strings.HasPrefix(p, "art-source/") &&
		!strings.HasPrefix(clean, "../") && !strings.Contains(clean, "/../") && strings.HasSuffix(p, suffix)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
