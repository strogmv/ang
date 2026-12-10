package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"

	"cuelang.org/go/cue"
)

// PeopleSkeleton is world.people_skeleton (character bench to the game, step 1: design/characters/bench-to-game-v1/PLAN.md): the one
// skeleton of every person in the game. The base is Meshy's auto-rig (the Mixamo template) with its bones named as Godot's humanoid
// profile; the packer adds Root (the parent of Hips, no weights) and folds the file's extra bones (finger, toe and head tips) into
// their parents. This list is the contract: the packer checks every pack against it (bones, sockets, triangle caps), and ANG checks that
// every bone another part of the world names (the fight's hit points, grips and body capsules) is on the skeleton, so a name that no
// body has stops generation instead of failing silently in the client. Presentation only: the server does not read it.
type PeopleSkeleton struct {
	// Root: the bone the packer adds as the parent of Hips (the game pins its X/Z, hero_gait.gd).
	Root string `json:"root"`
	// Bones: the humanoid bones every body has (Godot's profile names), no other bone is in a pack.
	Bones []string `json:"bones"`
	// Twist: names of the shoulder twist helper (a SkeletonModifier3D of the bench, not a bone).
	Twist []string `json:"twist"`
	// Sockets: the body sockets (Marker3D on a bone) every pack carries.
	Sockets []string `json:"sockets"`
	// Caps: triangle ceilings of what one person draws at once (body, head, hands, hair or hard hat): the hero and named people (near), the near people far from the
	// frame's centre (mid), the crowd (far; the body alone).
	Caps PeopleSkeletonCaps `json:"caps"`
	// Lod: how the packer cuts the pieces of the near and mid steps, and the distance from which the client draws the mid step.
	Lod PeopleSkeletonLod `json:"lod"`
	// TwistFadeDeg: the shoulder twist helper fades out between these two lifts of the arm from rest (degrees; twist_helper.gd).
	TwistFadeDeg PeopleTwistFade `json:"twist_fade_deg"`
	// ServerSpeedMS: the hero's walk and run the pack's clips are checked against (life.cue hero_body: 1.67 m/s, run x1.8).
	ServerSpeedMS PeopleSkeletonSpeeds `json:"server_speed_m_s"`
}

type PeopleSkeletonCaps struct {
	HeroNear int `json:"hero_near"`
	// NPCNear: the near people with a swapped head, hair and hard hat (the body without a head, a bust, hair or a hard hat, the hands).
	NPCNear int `json:"npc_near"`
	// Mid: the same person drawn from lod.mid_from_m away from the frame's centre.
	Mid   int `json:"mid"`
	Crowd int `json:"crowd"`
}

// PeopleSkeletonLod: triangles of the pieces other than the body in each step (the body gets the rest of the cap), and where the mid step starts.
type PeopleSkeletonLod struct {
	MidFromM float64         `json:"mid_from_m"`
	Near     PeopleLodPieces `json:"near"`
	Mid      PeopleLodPieces `json:"mid"`
}

// PeopleLodPieces: one hand, one head and what sits on it (the hairstyle or the hard hat, one of the two on a person), in triangles.
type PeopleLodPieces struct {
	Hand int `json:"hand"`
	Head int `json:"head"`
	Hat  int `json:"hat"`
}

type PeopleTwistFade struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// peopleLargeAssetTriangles is the owner's budget for a large asset (CLAUDE.md, «Ассеты»: small up to 1.5 k triangles, medium up to 5 k, large up to 15 k): a person on the near
// step is a large asset, so no cap of the near step may go above it (the test pass of the people merge, finding 6, found 22 k a person).
const peopleLargeAssetTriangles = 15000

type PeopleSkeletonSpeeds struct {
	Walk float64 `json:"walk"`
	Run  float64 `json:"run"`
}

// peopleBones are Godot's SkeletonProfileHumanoid bones without Root, Jaw and the eyes: 52 of them.
func peopleBones() []string {
	out := []string{"Hips", "Spine", "Chest", "UpperChest", "Neck", "Head"}
	for _, side := range []string{"Left", "Right"} {
		for _, b := range []string{"Shoulder", "UpperArm", "LowerArm", "Hand"} {
			out = append(out, side+b)
		}
		for _, f := range []string{"Thumb", "Index", "Middle", "Ring", "Little"} {
			joints := []string{"Proximal", "Intermediate", "Distal"}
			if f == "Thumb" {
				joints = []string{"Metacarpal", "Proximal", "Distal"}
			}
			for _, j := range joints {
				out = append(out, side+f+j)
			}
		}
		for _, b := range []string{"UpperLeg", "LowerLeg", "Foot", "Toes"} {
			out = append(out, side+b)
		}
	}
	return out
}

func readPeopleSkeleton(world cue.Value) (*PeopleSkeleton, error) {
	v := world.LookupPath(cue.ParsePath("people_skeleton"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.people_skeleton: %w", err)
	}
	var out PeopleSkeleton
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("world.people_skeleton: %w", err)
	}
	if err := checkPeopleSkeleton(out); err != nil {
		return nil, fmt.Errorf("world.people_skeleton: %w", err)
	}
	// Every bone the rest of the world names: the fight's hit points, grips and body capsules.
	for _, part := range []string{"combat_look"} {
		pv := world.LookupPath(cue.ParsePath(part))
		if !pv.Exists() {
			continue
		}
		pr, err := pv.MarshalJSON()
		if err != nil {
			return nil, fmt.Errorf("world.%s: %w", part, err)
		}
		var tree any
		if err := json.Unmarshal(pr, &tree); err != nil {
			return nil, fmt.Errorf("world.%s: %w", part, err)
		}
		if err := checkNamedBones(out, part, tree); err != nil {
			return nil, err
		}
	}
	return &out, nil
}

func checkPeopleSkeleton(s PeopleSkeleton) error {
	finite := func(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
	want := peopleBones()
	if s.Root != "Root" {
		return fmt.Errorf("root %q: the game pins the bone Root (hero_gait.gd, market_actor.gd)", s.Root)
	}
	if len(s.Bones) != len(want) {
		return fmt.Errorf("bones: %d names, the humanoid profile without Root, Jaw and eyes has %d", len(s.Bones), len(want))
	}
	have := map[string]bool{}
	for _, b := range s.Bones {
		if have[b] {
			return fmt.Errorf("bones: %q twice", b)
		}
		have[b] = true
	}
	for _, b := range want {
		if !have[b] {
			return fmt.Errorf("bones: %q of the humanoid profile is missing", b)
		}
	}
	for _, list := range []struct {
		name  string
		items []string
	}{{"twist", s.Twist}, {"sockets", s.Sockets}} {
		seen := map[string]bool{}
		for _, n := range list.items {
			if n == "" || seen[n] || have[n] || n == s.Root {
				return fmt.Errorf("%s: %q is empty, repeated or a bone's name", list.name, n)
			}
			seen[n] = true
		}
	}
	if len(s.Sockets) == 0 {
		return fmt.Errorf("sockets: none (a thing asks the body for a socket by name)")
	}
	if s.Caps.HeroNear < 1000 || s.Caps.HeroNear > peopleLargeAssetTriangles || s.Caps.NPCNear < s.Caps.HeroNear || s.Caps.NPCNear > peopleLargeAssetTriangles ||
		s.Caps.Mid < 500 || s.Caps.Mid > s.Caps.HeroNear || s.Caps.Crowd < 500 || s.Caps.Crowd > s.Caps.Mid {
		return fmt.Errorf("caps %+v: hero_near 1000..%d (the owner's large-asset budget), npc_near from hero_near to %d, mid 500..hero_near and crowd 500..mid", s.Caps, peopleLargeAssetTriangles, peopleLargeAssetTriangles)
	}
	if !finite(s.Lod.MidFromM) || s.Lod.MidFromM < 2 || s.Lod.MidFromM > 30 {
		return fmt.Errorf("lod.mid_from_m %v: 2..30 m from the frame's centre", s.Lod.MidFromM)
	}
	for _, step := range []struct {
		name string
		p    PeopleLodPieces
		cap  int
	}{{"near", s.Lod.Near, s.Caps.NPCNear}, {"mid", s.Lod.Mid, s.Caps.Mid}} {
		if step.p.Hand < 50 || step.p.Head < 200 || step.p.Hat < 100 {
			return fmt.Errorf("lod.%s %+v: a hand needs 50 triangles, a head 200, a hard hat 100 at the least", step.name, step.p)
		}
		// the body must keep at least half of the step's cap: two hands, a head and the larger of the hard hat take the rest
		if rest := step.cap - 2*step.p.Hand - step.p.Head - step.p.Hat; rest < step.cap/2 {
			return fmt.Errorf("lod.%s %+v: two hands, a head and a hard hat leave %d of the cap %d for the body (at least half is needed)", step.name, step.p, rest, step.cap)
		}
	}
	if s.Lod.Mid.Hand > s.Lod.Near.Hand || s.Lod.Mid.Head > s.Lod.Near.Head || s.Lod.Mid.Hat > s.Lod.Near.Hat {
		return fmt.Errorf("lod: the mid step %+v has more of a piece than the near step %+v", s.Lod.Mid, s.Lod.Near)
	}
	if !finite(s.TwistFadeDeg.From) || !finite(s.TwistFadeDeg.To) || s.TwistFadeDeg.From <= 0 || s.TwistFadeDeg.To <= s.TwistFadeDeg.From || s.TwistFadeDeg.To > 180 {
		return fmt.Errorf("twist_fade_deg %+v: 0 < from < to <= 180 degrees", s.TwistFadeDeg)
	}
	if !finite(s.ServerSpeedMS.Walk) || s.ServerSpeedMS.Walk <= 0 || s.ServerSpeedMS.Walk > 3 || !finite(s.ServerSpeedMS.Run) || s.ServerSpeedMS.Run <= s.ServerSpeedMS.Walk || s.ServerSpeedMS.Run > 8 {
		return fmt.Errorf("server_speed_m_s %+v: walk 0..3 m/s and run above walk, up to 8 m/s", s.ServerSpeedMS)
	}
	return nil
}

// checkNamedBones walks a part of the world: a field "bone" is a bone name; in an array "capsules" the fields "a" and "b" are.
func checkNamedBones(s PeopleSkeleton, part string, tree any) error {
	known := map[string]bool{s.Root: true}
	for _, b := range s.Bones {
		known[b] = true
	}
	var bad []string
	var walk func(path string, node any, inCapsules bool)
	walk = func(path string, node any, inCapsules bool) {
		switch n := node.(type) {
		case map[string]any:
			keys := make([]string, 0, len(n))
			for k := range n {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				child := n[k]
				if str, ok := child.(string); ok && (k == "bone" || (inCapsules && (k == "a" || k == "b"))) {
					if !known[str] {
						bad = append(bad, fmt.Sprintf("%s.%s = %q", path, k, str))
					}
					continue
				}
				walk(path+"."+k, child, k == "capsules")
			}
		case []any:
			for i, c := range n {
				walk(fmt.Sprintf("%s[%d]", path, i), c, inCapsules)
			}
		}
	}
	walk("world."+part, tree, false)
	if len(bad) > 0 {
		sort.Strings(bad)
		return fmt.Errorf("world.people_skeleton: bones named outside the skeleton (the 52 profile names and Root): %v", bad)
	}
	return nil
}

// clientPeopleSkeleton: the contract as the packer and the client read it (generated/presentation.json people_skeleton).
func clientPeopleSkeleton(s *PeopleSkeleton) map[string]any {
	return map[string]any{
		"root": s.Root, "bones": s.Bones, "twist": s.Twist, "sockets": s.Sockets,
		"caps": map[string]any{"hero_near": s.Caps.HeroNear, "npc_near": s.Caps.NPCNear, "mid": s.Caps.Mid, "crowd": s.Caps.Crowd},
		"lod": map[string]any{"mid_from_m": s.Lod.MidFromM,
			"near": map[string]any{"hand": s.Lod.Near.Hand, "head": s.Lod.Near.Head, "hat": s.Lod.Near.Hat},
			"mid":  map[string]any{"hand": s.Lod.Mid.Hand, "head": s.Lod.Mid.Head, "hat": s.Lod.Mid.Hat}},
		"twist_fade_deg":   map[string]any{"from": s.TwistFadeDeg.From, "to": s.TwistFadeDeg.To},
		"server_speed_m_s": map[string]any{"walk": s.ServerSpeedMS.Walk, "run": s.ServerSpeedMS.Run},
	}
}
