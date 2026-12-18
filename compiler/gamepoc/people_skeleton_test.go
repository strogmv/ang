package gamepoc

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
)

func peopleSkeletonFixture() PeopleSkeleton {
	return PeopleSkeleton{
		Root: "Root", Bones: peopleBones(), Twist: []string{"LeftTwistUpperArm", "RightTwistUpperArm"},
		Sockets:       []string{"head_top", "hand_l", "hand_r"},
		Caps:          PeopleSkeletonCaps{HeroNear: 15000, NPCNear: 15000, Mid: 7000, Crowd: 6000},
		Lod:           PeopleSkeletonLod{MidFromM: 7, Near: PeopleLodPieces{Hand: 900, Head: 1600, Hat: 1300}, Mid: PeopleLodPieces{Hand: 250, Head: 700, Hat: 500}},
		TwistFadeDeg:  PeopleTwistFade{From: 120, To: 170},
		ServerSpeedMS: PeopleSkeletonSpeeds{Walk: 1.67, Run: 3.0},
	}
}

func TestPeopleSkeletonProfileHas52Bones(t *testing.T) {
	if n := len(peopleBones()); n != 52 {
		t.Fatalf("the humanoid profile without Root, Jaw and eyes has 52 bones, got %d", n)
	}
	s := peopleSkeletonFixture()
	if err := checkPeopleSkeleton(s); err != nil {
		t.Fatal(err)
	}
}

func TestPeopleSkeletonRejected(t *testing.T) {
	cases := map[string]func(s *PeopleSkeleton){
		"root_renamed":     func(s *PeopleSkeleton) { s.Root = "root" },
		"bone_missing":     func(s *PeopleSkeleton) { s.Bones = s.Bones[1:] },
		"bone_twice":       func(s *PeopleSkeleton) { s.Bones[3] = s.Bones[2] },
		"bone_unknown":     func(s *PeopleSkeleton) { s.Bones[3] = "Tail" },
		"socket_is_a_bone": func(s *PeopleSkeleton) { s.Sockets = append(s.Sockets, "Head") },
		"socket_twice":     func(s *PeopleSkeleton) { s.Sockets = append(s.Sockets, "head_top") },
		"no_sockets":       func(s *PeopleSkeleton) { s.Sockets = nil },
		"cap_tiny":         func(s *PeopleSkeleton) { s.Caps.HeroNear = 500 },
		"npc_below_hero":   func(s *PeopleSkeleton) { s.Caps.NPCNear = 14000 },
		"cap_huge":         func(s *PeopleSkeleton) { s.Caps.HeroNear = 90000 },
		"hero_over_budget": func(s *PeopleSkeleton) { s.Caps.HeroNear = 15001; s.Caps.NPCNear = 15001 },
		"npc_over_budget":  func(s *PeopleSkeleton) { s.Caps.NPCNear = 21000 },
		"mid_over_hero":    func(s *PeopleSkeleton) { s.Caps.Mid = 15001 },
		"crowd_over_mid":   func(s *PeopleSkeleton) { s.Caps.Crowd = 7001 },
		"mid_from_near":    func(s *PeopleSkeleton) { s.Lod.MidFromM = 1 },
		"mid_from_nan":     func(s *PeopleSkeleton) { s.Lod.MidFromM = math.NaN() },
		"hand_tiny":        func(s *PeopleSkeleton) { s.Lod.Near.Hand = 10 },
		"pieces_eat_body":  func(s *PeopleSkeleton) { s.Lod.Near.Head = 9000 },
		"mid_bigger":       func(s *PeopleSkeleton) { s.Lod.Mid.Hat = 2000 },
		"twist_fade_flat":  func(s *PeopleSkeleton) { s.TwistFadeDeg = PeopleTwistFade{From: 170, To: 120} },
		"twist_fade_over":  func(s *PeopleSkeleton) { s.TwistFadeDeg.To = 181 },
		"walk_zero":        func(s *PeopleSkeleton) { s.ServerSpeedMS.Walk = 0 },
		"walk_nan":         func(s *PeopleSkeleton) { s.ServerSpeedMS.Walk = math.NaN() },
		"run_under_walk":   func(s *PeopleSkeleton) { s.ServerSpeedMS.Run = 1 },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			s := peopleSkeletonFixture()
			s.Bones = append([]string(nil), s.Bones...)
			s.Sockets = append([]string(nil), s.Sockets...)
			spoil(&s)
			if err := checkPeopleSkeleton(s); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func peopleTree(t *testing.T, src string) any {
	t.Helper()
	raw, err := cuecontext.New().CompileString(src).LookupPath(cue.ParsePath("combat_look")).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		t.Fatal(err)
	}
	return tree
}

// Every bone another part of the world names must be on the skeleton: the fight's hit points and the body capsules.
func TestPeopleSkeletonChecksBonesNamedElsewhere(t *testing.T) {
	s := peopleSkeletonFixture()
	good := peopleTree(t, `combat_look: {points: [{id: "a", bone: "Head"}], body_solver: capsules: [{id: "c", a: "Hips", b: "Spine"}], mouth: {bone: "Root"}}`)
	if err := checkNamedBones(s, "combat_look", good); err != nil {
		t.Fatalf("known bones refused: %v", err)
	}
	free := peopleTree(t, `combat_look: {anything: {a: "Tail", b: "Tail"}, points: [{id: "p", bone: "Hips"}]}`)
	if err := checkNamedBones(s, "combat_look", free); err != nil {
		t.Fatalf("a and b outside capsules are not bones: %v", err)
	}
	for name, src := range map[string]string{
		"bone_unknown": `combat_look: {points: [{id: "a", bone: "Tail"}]}`,
		"capsule_a":    `combat_look: {body_solver: capsules: [{id: "c", a: "LeftWing", b: "Spine"}]}`,
		"capsule_b":    `combat_look: {body_solver: capsules: [{id: "c", a: "Hips", b: "Jaw"}]}`,
		"nested_bone":  `combat_look: {contact: {points: [{id: "x", bone: "LeftEye", offset: [0, 0, 0]}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			err := checkNamedBones(s, "combat_look", peopleTree(t, src))
			if err == nil || !strings.Contains(err.Error(), "people_skeleton") {
				t.Fatalf("accepted or unnamed: %v", err)
			}
		})
	}
}

func TestPeopleSkeletonRead(t *testing.T) {
	ctx := cuecontext.New()
	if c, err := readPeopleSkeleton(ctx.CompileString(`other: 1`)); err != nil || c != nil {
		t.Fatalf("a world without the block: %+v, %v", c, err)
	}
	bones := `["` + strings.Join(peopleBones(), `","`) + `"]`
	src := `people_skeleton: {root: "Root", bones: ` + bones + `, twist: ["LeftTwistUpperArm"], sockets: ["head_top"], caps: {hero_near: 15000, npc_near: 15000, mid: 7000, crowd: 6000}, lod: {mid_from_m: 7, near: {hand: 900, head: 1600, hat: 1300}, mid: {hand: 250, head: 700, hat: 500}}, twist_fade_deg: {from: 120, to: 170}, server_speed_m_s: {walk: 1.67, run: 3}}
combat_look: {points: [{id: "a", bone: "Head"}]}`
	c, err := readPeopleSkeleton(ctx.CompileString(src))
	if err != nil || c == nil || len(c.Bones) != 52 {
		t.Fatalf("read %+v, %v", c, err)
	}
	view := clientPeopleSkeleton(c)
	if view["root"] != "Root" || len(view["bones"].([]string)) != 52 {
		t.Fatalf("client view %+v", view)
	}
	if view["caps"].(map[string]any)["mid"] != 7000 || view["lod"].(map[string]any)["mid_from_m"] != 7.0 || view["twist_fade_deg"].(map[string]any)["to"] != 170.0 {
		t.Fatalf("client view lacks the step numbers: %+v", view)
	}
	for name, bad := range map[string]string{
		"unknown_field": strings.Replace(src, `twist:`, `looks: true, twist:`, 1),
		"string_cap":    strings.Replace(src, `hero_near: 15000`, `hero_near: "big"`, 1),
		"bone_outside":  strings.Replace(src, `bone: "Head"`, `bone: "Tail"`, 1),
		"cap_bad":       strings.Replace(src, `hero_near: 15000`, `hero_near: 99`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readPeopleSkeleton(ctx.CompileString(bad)); err == nil || !strings.Contains(err.Error(), "people_skeleton") {
				t.Fatalf("accepted or unnamed: %v", err)
			}
		})
	}
}

// peopleExtraFixture is the hand-v2 set: four metacarpals per hand and two forearm twist bones per arm.
func peopleExtraFixture() []PeopleExtraBone {
	var out []PeopleExtraBone
	flex := map[string][2]float64{"Index": {-2, 3}, "Middle": {-2, 4}, "Ring": {-3, 17}, "Little": {-4, 32}}
	for _, side := range []string{"Left", "Right"} {
		for _, f := range []string{"Index", "Middle", "Ring", "Little"} {
			out = append(out, PeopleExtraBone{
				Name: side + f + "Metacarpal", Kind: "metacarpal", Parent: side + "Hand", Carries: []string{side + f + "Proximal"},
				Place: PeopleExtraPlace{From: side + "Hand", To: side + f + "Proximal", Head: 0.3, Tail: 1},
				Why:   "the palm arches here",
				Limits: []PeopleExtraLimit{
					{Axis: "flex", Hard: flex[f], Comfort: [2]float64{0, 1}, Source: "Kapandji 2007"},
					{Axis: "twist", Hard: [2]float64{-1, 6}, Comfort: [2]float64{0, 3}, Source: "Kapandji 2007"},
				},
			})
		}
		for i, n := range []string{"Elbow", "Wrist"} {
			share := float64(i+1) / 3
			out = append(out, PeopleExtraBone{
				Name: side + "LowerArmTwist" + n, Kind: "forearm_twist", Parent: side + "LowerArm",
				Place:  PeopleExtraPlace{From: side + "LowerArm", To: side + "Hand", Head: 0.17 + 0.33*float64(i), Tail: 0.5 + 0.33*float64(i)},
				Why:    "spreads the hand's twist",
				Limits: []PeopleExtraLimit{{Axis: "twist", Hard: [2]float64{-85 * share, 85 * share}, Comfort: [2]float64{-30 * share, 30 * share}, Source: "AAOS 1994"}},
			})
		}
	}
	return out
}

func TestPeopleExtraBonesAccepted(t *testing.T) {
	s := peopleSkeletonFixture()
	s.ExtraBones = peopleExtraFixture()
	if len(s.ExtraBones) != 12 {
		t.Fatalf("hand-v2 adds 8 metacarpals and 4 twist bones, fixture has %d", len(s.ExtraBones))
	}
	if err := checkPeopleSkeleton(s); err != nil {
		t.Fatal(err)
	}
	view := clientPeopleSkeleton(&s)
	if n := len(view["extra_bones"].([]any)); n != 12 {
		t.Fatalf("client view has %d extra bones", n)
	}
	// a body part may name an extra bone (a grip, a capsule)
	if err := checkNamedBones(s, "combat_look", peopleTree(t, `combat_look: {points: [{id: "a", bone: "LeftRingMetacarpal"}]}`)); err != nil {
		t.Fatalf("extra bone refused: %v", err)
	}
}

func TestPeopleExtraBonesRejected(t *testing.T) {
	find := func(s *PeopleSkeleton, name string) *PeopleExtraBone {
		for i := range s.ExtraBones {
			if s.ExtraBones[i].Name == name {
				return &s.ExtraBones[i]
			}
		}
		t.Fatalf("no %s in the fixture", name)
		return nil
	}
	cases := map[string]func(s *PeopleSkeleton){
		"name_is_a_profile_bone": func(s *PeopleSkeleton) { s.ExtraBones[0].Name = "LeftHand" },
		"name_twice":             func(s *PeopleSkeleton) { s.ExtraBones[1].Name = s.ExtraBones[0].Name },
		"name_no_side":           func(s *PeopleSkeleton) { s.ExtraBones[0].Name = "IndexMetacarpal" },
		"name_is_a_socket":       func(s *PeopleSkeleton) { s.ExtraBones[0].Name = "head_top" },
		"no_why":                 func(s *PeopleSkeleton) { s.ExtraBones[0].Why = "" },
		"unknown_kind":           func(s *PeopleSkeleton) { s.ExtraBones[0].Kind = "tail" },
		"parent_unknown":         func(s *PeopleSkeleton) { s.ExtraBones[0].Parent = "LeftPalm" },
		"parent_other_side":      func(s *PeopleSkeleton) { s.ExtraBones[0].Parent = "RightHand" },
		"metacarpal_off_hand":    func(s *PeopleSkeleton) { s.ExtraBones[0].Parent = "LeftLowerArm" },
		"metacarpal_no_finger":   func(s *PeopleSkeleton) { s.ExtraBones[0].Carries = nil },
		"metacarpal_two_fingers": func(s *PeopleSkeleton) { s.ExtraBones[0].Carries = []string{"LeftIndexProximal", "LeftMiddleProximal"} },
		"metacarpal_thumb":       func(s *PeopleSkeleton) { s.ExtraBones[0].Carries = []string{"LeftThumbProximal"} },
		"metacarpal_not_phalanx": func(s *PeopleSkeleton) { s.ExtraBones[0].Carries = []string{"LeftIndexIntermediate"} },
		"carried_twice":          func(s *PeopleSkeleton) { s.ExtraBones[1].Carries = s.ExtraBones[0].Carries },
		"twist_carries":          func(s *PeopleSkeleton) { find(s, "LeftLowerArmTwistWrist").Carries = []string{"LeftHand"} },
		"twist_off_forearm":      func(s *PeopleSkeleton) { find(s, "LeftLowerArmTwistWrist").Parent = "LeftUpperArm" },
		"place_same_bone":        func(s *PeopleSkeleton) { s.ExtraBones[0].Place.To = s.ExtraBones[0].Place.From },
		"place_unknown":          func(s *PeopleSkeleton) { s.ExtraBones[0].Place.To = "LeftKnuckle" },
		"place_head_past_tail":   func(s *PeopleSkeleton) { s.ExtraBones[0].Place.Head = 1 },
		"place_tail_over":        func(s *PeopleSkeleton) { s.ExtraBones[0].Place.Tail = 1.2 },
		"place_nan":              func(s *PeopleSkeleton) { s.ExtraBones[0].Place.Head = math.NaN() },
		"no_limits":              func(s *PeopleSkeleton) { s.ExtraBones[0].Limits = nil },
		"metacarpal_no_flex":     func(s *PeopleSkeleton) { s.ExtraBones[0].Limits = s.ExtraBones[0].Limits[1:] },
		"twist_with_flex":        func(s *PeopleSkeleton) { find(s, "LeftLowerArmTwistWrist").Limits[0].Axis = "flex" },
		"axis_unknown":           func(s *PeopleSkeleton) { s.ExtraBones[0].Limits[0].Axis = "roll" },
		"axis_twice":             func(s *PeopleSkeleton) { s.ExtraBones[0].Limits[1].Axis = "flex" },
		"comfort_outside_hard":   func(s *PeopleSkeleton) { s.ExtraBones[0].Limits[0].Comfort = [2]float64{0, 9} },
		"hard_closed": func(s *PeopleSkeleton) {
			s.ExtraBones[0].Limits[0].Hard = [2]float64{0, 0}
			s.ExtraBones[0].Limits[0].Comfort = [2]float64{0, 0}
		},
		"limit_nan":          func(s *PeopleSkeleton) { s.ExtraBones[0].Limits[0].Hard[1] = math.NaN() },
		"no_source":          func(s *PeopleSkeleton) { s.ExtraBones[0].Limits[0].Source = "" },
		"right_twin_missing": func(s *PeopleSkeleton) { s.ExtraBones = s.ExtraBones[:6] },
		"left_twin_missing":  func(s *PeopleSkeleton) { s.ExtraBones = s.ExtraBones[6:] },
		"twin_other_limit":   func(s *PeopleSkeleton) { find(s, "RightLittleMetacarpal").Limits[0].Hard[1] = 40 },
		"twin_other_place":   func(s *PeopleSkeleton) { find(s, "RightLittleMetacarpal").Place.Head = 0.5 },
		"hand_with_three":    func(s *PeopleSkeleton) { s.ExtraBones = append(s.ExtraBones[:3], s.ExtraBones[4:]...) },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			s := peopleSkeletonFixture()
			s.ExtraBones = peopleExtraFixture()
			for i := range s.ExtraBones {
				s.ExtraBones[i].Limits = append([]PeopleExtraLimit(nil), s.ExtraBones[i].Limits...)
				s.ExtraBones[i].Carries = append([]string(nil), s.ExtraBones[i].Carries...)
			}
			spoil(&s)
			if err := checkPeopleSkeleton(s); err == nil {
				t.Fatal("accepted")
			} else if !strings.Contains(err.Error(), "extra_bones") {
				t.Fatalf("refused for another reason: %v", err)
			}
		})
	}
}
