package gamepoc

import (
	"math"
	"strings"
	"testing"
)

func placeLightFixture() PlaceLight {
	g := 1.1
	return PlaceLight{
		Light:   PlaceLightNumbers{Gain: 0.95, WarmSat: 0.6, ColdSat: 0.85, AmbientK: 0.6, BlendS: 0.07, Adapt: true, SkinCap: PlaceSkinCap{Face: 0.9, Hands: 0.55}, RimStrength: 0.35, RimMax: 1.4, RimSat: 1.3, RimEdge: [2]float64{0.45, 0.9}, FloorBounce: 0.18},
		Contact: PlaceContactNumbers{PatchHalfM: [2]float64{0.075, 0.165}, SoftM: 0.045, PatchStrength: 0.62, LiftFullM: 0.015, LiftNoneM: 0.12, BroadStrengthMin: 0.5, BroadStrengthMax: 0.8, BroadHalfM: 0.24, CastHeightM: 1.75, CastLenM: [2]float64{0.9, 2.8}},
		Levels:  []PlaceLightLevel{{LevelID: "level.a", Why: "a", Grid: "res://a/light.json", GlowOff: true, Carrier: &PlaceCarrier{GLB: "res://a/carrier.glb", PlanX: 58.5, Region: PlaceRegion{X: [2]float64{-0.1, 31.5}, Z: [2]float64{-31, 0.5}}, Lamps: []PlaceLamp{{Plan: [3]float64{46, 11.9, 4.2}, Color: [3]float64{1, 0.54, 0.25}, Energy: 3, RangeM: 7}}}}, {LevelID: "level.b", Why: "b", Grid: "res://b/light.json", Gain: &g}},
	}
}

func TestPlaceLightAcceptedAndProjected(t *testing.T) {
	c := placeLightFixture()
	if err := checkPlaceLight(c); err != nil {
		t.Fatal(err)
	}
	view := clientPlaceLight(&c)
	levels := view["levels"].([]map[string]any)
	if len(levels) != 2 || levels[0]["grid"] != "res://a/light.json" || levels[0]["glow_off"] != true || levels[1]["gain"] != 1.1 {
		t.Fatalf("levels: %v", levels)
	}
	carrier, ok := levels[0]["carrier"].(map[string]any)
	if !ok || carrier["glb"] != "res://a/carrier.glb" || carrier["plan_x"] != 58.5 || len(carrier["lamps"].([]map[string]any)) != 1 {
		t.Fatalf("carrier: %v", levels[0])
	}
	if _, has := levels[1]["carrier"]; has {
		t.Fatalf("a level without a carrier must not carry one: %v", levels[1])
	}
	if _, has := levels[0]["gain"]; has {
		t.Fatalf("a level without its own gain must not carry one: %v", levels[0])
	}
}

func TestPlaceLightRejected(t *testing.T) {
	bad := math.NaN()
	cases := map[string]func(c *PlaceLight){
		"gain_zero":       func(c *PlaceLight) { c.Light.Gain = 0 },
		"gain_nan":        func(c *PlaceLight) { c.Light.Gain = bad },
		"sat_over":        func(c *PlaceLight) { c.Light.WarmSat = 1.2 },
		"blend_zero":      func(c *PlaceLight) { c.Light.BlendS = 0 },
		"hands_over_face": func(c *PlaceLight) { c.Light.SkinCap.Hands = 1.0 },
		"patch_small":     func(c *PlaceLight) { c.Contact.PatchHalfM[0] = 0.01 },
		"patch_hole":      func(c *PlaceLight) { c.Contact.PatchStrength = 1 },
		"lift_order":      func(c *PlaceLight) { c.Contact.LiftNoneM = c.Contact.LiftFullM },
		"broad_order":     func(c *PlaceLight) { c.Contact.BroadStrengthMax = 0.1 },
		"cast_height":     func(c *PlaceLight) { c.Contact.CastHeightM = 0.5 },
		"cast_len_order":  func(c *PlaceLight) { c.Contact.CastLenM = [2]float64{2, 1} },
		"rim_over":        func(c *PlaceLight) { c.Light.RimStrength = 2.5 },
		"rim_sat_low":     func(c *PlaceLight) { c.Light.RimSat = 0.5 },
		"rim_edge_order":  func(c *PlaceLight) { c.Light.RimEdge = [2]float64{0.9, 0.45} },
		"bounce_over":     func(c *PlaceLight) { c.Light.FloorBounce = 2 },
		"level_not_level": func(c *PlaceLight) { c.Levels[0].LevelID = "hall" },
		"level_twice":     func(c *PlaceLight) { c.Levels[1].LevelID = "level.a" },
		"level_no_reason": func(c *PlaceLight) { c.Levels[0].Why = " " },
		"grid_not_res":    func(c *PlaceLight) { c.Levels[0].Grid = "/tmp/light.json" },
		"grid_not_json":   func(c *PlaceLight) { c.Levels[0].Grid = "res://a/light.png" },
		"carrier_glb":     func(c *PlaceLight) { c.Levels[0].Carrier.GLB = "/tmp/c.glb" },
		"carrier_planx":   func(c *PlaceLight) { c.Levels[0].Carrier.PlanX = 0 },
		"region_order":    func(c *PlaceLight) { c.Levels[0].Carrier.Region.X = [2]float64{5, 1} },
		"region_nan":      func(c *PlaceLight) { c.Levels[0].Carrier.Region.Z[0] = bad },
		"lamp_colour":     func(c *PlaceLight) { c.Levels[0].Carrier.Lamps[0].Color[1] = 1.5 },
		"lamp_energy":     func(c *PlaceLight) { c.Levels[0].Carrier.Lamps[0].Energy = 0 },
		"lamp_range":      func(c *PlaceLight) { c.Levels[0].Carrier.Lamps[0].RangeM = 100 },
		"level_gain_over": func(c *PlaceLight) { v := 9.0; c.Levels[0].Gain = &v },
	}
	for name, mutate := range cases {
		c := placeLightFixture()
		mutate(&c)
		if err := checkPlaceLight(c); err == nil || strings.TrimSpace(err.Error()) == "" {
			t.Errorf("%s: accepted %+v", name, c)
		}
	}
}
