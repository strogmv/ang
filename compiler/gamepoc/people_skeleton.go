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
	// Caps: triangle ceilings of a pack (body plus hands): the hero and named people (near), the crowd (far).
	Caps PeopleSkeletonCaps `json:"caps"`
	// ServerSpeedMS: the hero's walk and run the pack's clips are checked against (life.cue hero_body: 1.67 m/s, run x1.8).
	ServerSpeedMS PeopleSkeletonSpeeds `json:"server_speed_m_s"`
}

type PeopleSkeletonCaps struct {
	HeroNear int `json:"hero_near"`
	// NPCNear: the near people with a swapped head, hair and hard hat (the body without a head, a bust, hair or a hard hat, the hands).
	NPCNear int `json:"npc_near"`
	Crowd   int `json:"crowd"`
}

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
	if s.Caps.HeroNear < 1000 || s.Caps.HeroNear > 40000 || s.Caps.NPCNear < s.Caps.HeroNear || s.Caps.NPCNear > 40000 || s.Caps.Crowd < 500 || s.Caps.Crowd > 20000 || s.Caps.Crowd > s.Caps.HeroNear {
		return fmt.Errorf("caps %+v: hero_near 1000..40000, npc_near from hero_near to 40000, crowd 500..20000 and not above hero_near", s.Caps)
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
		"caps":             map[string]any{"hero_near": s.Caps.HeroNear, "npc_near": s.Caps.NPCNear, "crowd": s.Caps.Crowd},
		"server_speed_m_s": map[string]any{"walk": s.ServerSpeedMS.Walk, "run": s.ServerSpeedMS.Run},
	}
}
