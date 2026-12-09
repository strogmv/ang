package gamepoc

import (
	"encoding/json"
	"math"
	"testing"

	"cuelang.org/go/cue/cuecontext"
)

func peopleMotionFixture() PeopleMotion {
	return PeopleMotion{MotionTickS: 0.1, WalkMS: 1.67, RunMS: 3.0, HeightRefM: 1.75, HeightExp: 0.5,
		Profiles: map[string]PeopleMotionProfile{"young_man": {WalkMS: 1.25}, "old_man": {WalkMS: 0.885}}}
}

func TestPeopleMotionAcceptedAndProjected(t *testing.T) {
	m := peopleMotionFixture()
	if err := checkPeopleMotion(m); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(clientPeopleMotion(&m))
	want := `{"height_exp":0.5,"height_ref_m":1.75,"motion_tick_s":0.1,"profiles":{"old_man":{"walk_m_s":0.885},"young_man":{"walk_m_s":1.25}},"run_m_s":3,"walk_m_s":1.67}`
	if string(raw) != want {
		t.Fatalf("client people motion:\n got %s\nwant %s", raw, want)
	}
}

func TestPeopleMotionRejected(t *testing.T) {
	cases := map[string]func(m *PeopleMotion){
		"tick_zero":       func(m *PeopleMotion) { m.MotionTickS = 0 },
		"tick_long":       func(m *PeopleMotion) { m.MotionTickS = 2 },
		"walk_zero":       func(m *PeopleMotion) { m.WalkMS = 0 },
		"walk_fast":       func(m *PeopleMotion) { m.WalkMS = 3.5 },
		"walk_nan":        func(m *PeopleMotion) { m.WalkMS = math.NaN() },
		"run_slower":      func(m *PeopleMotion) { m.RunMS = 1 },
		"run_inf":         func(m *PeopleMotion) { m.RunMS = math.Inf(1) },
		"height_small":    func(m *PeopleMotion) { m.HeightRefM = 0.5 },
		"exp_negative":    func(m *PeopleMotion) { m.HeightExp = -0.1 },
		"exp_big":         func(m *PeopleMotion) { m.HeightExp = 1.5 },
		"no_profiles":     func(m *PeopleMotion) { m.Profiles = nil },
		"profile_zero":    func(m *PeopleMotion) { m.Profiles["young_man"] = PeopleMotionProfile{} },
		"profile_faster":  func(m *PeopleMotion) { m.Profiles["young_man"] = PeopleMotionProfile{WalkMS: 2} },
		"profile_unnamed": func(m *PeopleMotion) { m.Profiles[" "] = PeopleMotionProfile{WalkMS: 1} },
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			m := peopleMotionFixture()
			spoil(&m)
			if err := checkPeopleMotion(m); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestPeopleMotionRead(t *testing.T) {
	ctx := cuecontext.New()
	good := ctx.CompileString(`people_motion: {motion_tick_s: 0.1, walk_m_s: 1.67, run_m_s: 3.0, height_ref_m: 1.75, height_exp: 0.5, profiles: {young_man: {walk_m_s: 1.25}, old_man: {walk_m_s: 0.885}}}`)
	m, err := readPeopleMotion(good)
	if err != nil || m == nil || m.WalkMS != 1.67 || len(m.Profiles) != 2 {
		t.Fatalf("read %+v, %v", m, err)
	}
	if m, err := readPeopleMotion(ctx.CompileString(`other: 1`)); err != nil || m != nil {
		t.Fatalf("a world without the block: %+v, %v", m, err)
	}
	for name, src := range map[string]string{
		"unknown_field": `people_motion: {motion_tick_s: 0.1, walk_m_s: 1.67, run_m_s: 3.0, height_ref_m: 1.75, height_exp: 0.5, profiles: {a: {walk_m_s: 1}}, looks: true}`,
		"string_walk":   `people_motion: {motion_tick_s: 0.1, walk_m_s: "fast", run_m_s: 3.0, height_ref_m: 1.75, height_exp: 0.5, profiles: {a: {walk_m_s: 1}}}`,
		"bad_profile":   `people_motion: {motion_tick_s: 0.1, walk_m_s: 1.67, run_m_s: 3.0, height_ref_m: 1.75, height_exp: 0.5, profiles: {a: {walk_m_s: 9}}}`,
	} {
		if m, err := readPeopleMotion(ctx.CompileString(src)); err == nil {
			t.Fatalf("%s accepted: %+v", name, m)
		}
	}
}
