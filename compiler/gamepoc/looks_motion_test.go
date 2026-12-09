package gamepoc

import "testing"

func TestBreathingAcceptedAndRejected(t *testing.T) {
	good := func() *Breathing {
		return &Breathing{RatePerMin: 15, InhaleShare: 0.4, UpperChestDeg: 3, ChestDeg: 1.5, ShoulderLiftDeg: 2, NeckDeg: -1, HeadDeg: -0.5}
	}
	if err := checkBreathing(good()); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(b *Breathing){
		"rate too fast":      func(b *Breathing) { b.RatePerMin = 60 },
		"rate zero":          func(b *Breathing) { b.RatePerMin = 0 },
		"inhale too long":    func(b *Breathing) { b.InhaleShare = 0.9 },
		"chest heave":        func(b *Breathing) { b.UpperChestDeg = 20 },
		"negative shoulders": func(b *Breathing) { b.ShoulderLiftDeg = -1 },
		"head beyond":        func(b *Breathing) { b.HeadDeg = 9 },
	}
	for name, mutate := range bad {
		t.Run(name, func(t *testing.T) {
			b := good()
			mutate(b)
			if err := checkBreathing(b); err == nil {
				t.Fatalf("%s: accepted", name)
			}
		})
	}
}

func TestPostureRejected(t *testing.T) {
	ok := []LookPostureAge{{FromAge: 55, LookPosture: LookPosture{Walk: map[string]float64{"UpperChest": 6}}},
		{FromAge: 70, LookPosture: LookPosture{Walk: map[string]float64{"UpperChest": 10, "Neck": 6}}}}
	if err := checkPostureAge(ok); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(b []LookPostureAge){
		"age band not ascending": func(b []LookPostureAge) { b[1].FromAge = 50 },
		"age band a child":       func(b []LookPostureAge) { b[0].FromAge = 10 },
		"age band bone unknown":  func(b []LookPostureAge) { b[0].Walk = map[string]float64{"Hips": 5} },
		"posture beyond 30 deg":  func(b []LookPostureAge) { b[0].Stand = map[string]float64{"Head": -45} },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			b := []LookPostureAge{{FromAge: 55, LookPosture: LookPosture{Walk: map[string]float64{"UpperChest": 6}}},
				{FromAge: 70, LookPosture: LookPosture{Walk: map[string]float64{"UpperChest": 10, "Neck": 6}}}}
			mutate(b)
			if err := checkPostureAge(b); err == nil {
				t.Fatalf("%s: accepted", name)
			}
		})
	}
}
