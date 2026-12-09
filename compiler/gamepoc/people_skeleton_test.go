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
		Caps:          PeopleSkeletonCaps{HeroNear: 18000, NPCNear: 22000, Crowd: 6000},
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
		"npc_below_hero":   func(s *PeopleSkeleton) { s.Caps.NPCNear = 17000 },
		"cap_huge":         func(s *PeopleSkeleton) { s.Caps.HeroNear = 90000 },
		"crowd_over_hero":  func(s *PeopleSkeleton) { s.Caps.Crowd = 19000; s.Caps.HeroNear = 18000 },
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
	src := `people_skeleton: {root: "Root", bones: ` + bones + `, twist: ["LeftTwistUpperArm"], sockets: ["head_top"], caps: {hero_near: 18000, npc_near: 22000, crowd: 6000}, server_speed_m_s: {walk: 1.67, run: 3}}
combat_look: {points: [{id: "a", bone: "Head"}]}`
	c, err := readPeopleSkeleton(ctx.CompileString(src))
	if err != nil || c == nil || len(c.Bones) != 52 {
		t.Fatalf("read %+v, %v", c, err)
	}
	view := clientPeopleSkeleton(c)
	if view["root"] != "Root" || len(view["bones"].([]string)) != 52 {
		t.Fatalf("client view %+v", view)
	}
	for name, bad := range map[string]string{
		"unknown_field": strings.Replace(src, `twist:`, `looks: true, twist:`, 1),
		"string_cap":    strings.Replace(src, `hero_near: 18000`, `hero_near: "big"`, 1),
		"bone_outside":  strings.Replace(src, `bone: "Head"`, `bone: "Tail"`, 1),
		"cap_bad":       strings.Replace(src, `hero_near: 18000`, `hero_near: 99`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readPeopleSkeleton(ctx.CompileString(bad)); err == nil || !strings.Contains(err.Error(), "people_skeleton") {
				t.Fatalf("accepted or unnamed: %v", err)
			}
		})
	}
}
