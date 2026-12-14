package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"cuelang.org/go/cue"
)

// PlaceLight is world.place_light (place light v1, 13.12): a painted room cannot light what moves, so a level that lists itself here gets, for the drawn hero, the light of its
// own scene baked offline on a 0.5 m grid (the level's `grid` file: an even ambient, a warm lobe, a cold lobe and a return from below at three heights above the receiver) —
// his own albedo times that light, tinted by the place — and a contact shadow under each planted foot on the floor, tread or landing it stands on. The same client code serves
// every level (client-godot/place_light.gd); a level takes it by data alone: its row and its grid file. The numbers are the game's, a row may only set its gain and its glow.
// Presentation only. The client reads generated/presentation.json place_light.
type PlaceLight struct {
	Light   PlaceLightNumbers   `json:"light"`
	Contact PlaceContactNumbers `json:"contact"`
	Levels  []PlaceLightLevel   `json:"levels"`
}

// PlaceLightNumbers: Gain — the actors' exposure against the bake's (a white card in the key reads 7 there); WarmSat, ColdSat — how much of the warm and of the cold light's colour the person
// keeps (1: the scene's own, 0: grey; his own colours must read under it); AmbientK — the ambient part against the lobes (lower: a clearer key-to-fill); BlendS — the time
// constant of the blend while he walks; Adapt — the exposure follows the local light a little; SkinCap — soft ceiling of the light (linear luminance) on the face and on the hands.
type PlaceLightNumbers struct {
	Gain     float64      `json:"gain"`
	WarmSat  float64      `json:"warm_sat"`
	ColdSat  float64      `json:"cold_sat"`
	AmbientK float64      `json:"ambient_k"`
	BlendS   float64      `json:"blend_s"`
	Adapt    bool         `json:"adapt"`
	SkinCap  PlaceSkinCap `json:"skin_cap"`
	// RimStrength, RimMax, RimSat, RimEdge — the edge light on head and shoulders from a lamp behind the person (the lobe's luminance times the strength, at most RimMax, the colour kept
	// RimSat times, over the band of 1 - n.v from RimEdge[0] to RimEdge[1]); FloorBounce — the floor's own light back on the legs (its albedo times the up-card light).
	RimStrength float64    `json:"rim_strength"`
	RimMax      float64    `json:"rim_max"`
	RimSat      float64    `json:"rim_sat"`
	RimEdge     [2]float64 `json:"rim_edge"`
	FloorBounce float64    `json:"floor_bounce"`
}

type PlaceSkinCap struct {
	Face  float64 `json:"face"`
	Hands float64 `json:"hands"`
}

// PlaceContactNumbers: the patch under a planted foot (half sizes along and across the sole, soft edge, strength), the lift at which it is full and at which it is gone, and the
// one broad weak shadow away from the strongest source (strength range by the key's share, half width).
type PlaceContactNumbers struct {
	PatchHalfM       [2]float64 `json:"patch_half_m"`
	SoftM            float64    `json:"soft_m"`
	PatchStrength    float64    `json:"patch_strength"`
	LiftFullM        float64    `json:"lift_full_m"`
	LiftNoneM        float64    `json:"lift_none_m"`
	BroadStrengthMin float64    `json:"broad_strength_min"`
	BroadStrengthMax float64    `json:"broad_strength_max"`
	BroadHalfM       float64    `json:"broad_half_m"`
	// CastHeightM — the body the cast shadow is thrown from; CastLenM — the clamp of its length (min, max).
	CastHeightM float64    `json:"cast_height_m"`
	CastLenM    [2]float64 `json:"cast_len_m"`
}

// PlaceLightLevel: one level, with the reason. Grid — the level's baked light file (res://...); Gain — this level's own exposure; GlowOff — the environment's bloom is off in
// this level (its plate carries its own halo, a second one would double every lamp).
type PlaceLightLevel struct {
	LevelID string   `json:"level_id"`
	Why     string   `json:"why"`
	Grid    string   `json:"grid"`
	Gain    *float64 `json:"gain,omitempty"`
	GlowOff bool     `json:"glow_off"`
	// Carrier — the level's own geometry that its painted plate is matched against (hub_corner.gd), when the level has one.
	Carrier *PlaceCarrier `json:"carrier,omitempty"`
}

// PlaceCarrier: the carrier glb (res://...glb, Y up from Blender), where it stands (level x = PlanX - plan X, level y = plan Y, so a half turn of the plan), the region of
// the level (world x and z, m) in which the level's own grey boxes give way to it, and the level's lamps for what moves when no baked light is on (plan X, Y, Z, colour, energy, range).
type PlaceCarrier struct {
	GLB    string      `json:"glb"`
	PlanX  float64     `json:"plan_x"`
	Region PlaceRegion `json:"region"`
	Lamps  []PlaceLamp `json:"lamps,omitempty"`
}

type PlaceRegion struct {
	X [2]float64 `json:"x"`
	Z [2]float64 `json:"z"`
}

type PlaceLamp struct {
	Plan   [3]float64 `json:"plan"`
	Color  [3]float64 `json:"color"`
	Energy float64    `json:"energy"`
	RangeM float64    `json:"range_m"`
}

func readPlaceLight(world cue.Value) (*PlaceLight, error) {
	v := world.LookupPath(cue.ParsePath("place_light"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.place_light: %w", err)
	}
	var out PlaceLight
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("world.place_light: %w", err)
	}
	if err := checkPlaceLight(out); err != nil {
		return nil, fmt.Errorf("world.place_light: %w", err)
	}
	return &out, nil
}

func checkPlaceLight(c PlaceLight) error {
	finite := func(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
	l, k := c.Light, c.Contact
	switch {
	case !finite(l.Gain) || l.Gain <= 0 || l.Gain > 4:
		return fmt.Errorf("light.gain %v: above 0 and at most 4", l.Gain)
	case !finite(l.WarmSat) || l.WarmSat < 0 || l.WarmSat > 1 || !finite(l.ColdSat) || l.ColdSat < 0 || l.ColdSat > 1:
		return fmt.Errorf("light.warm_sat %v, cold_sat %v: 0..1 (the share of the light's colour the person keeps)", l.WarmSat, l.ColdSat)
	case !finite(l.AmbientK) || l.AmbientK < 0 || l.AmbientK > 1.5:
		return fmt.Errorf("light.ambient_k %v: 0..1.5", l.AmbientK)
	case !finite(l.BlendS) || l.BlendS <= 0 || l.BlendS > 0.5:
		return fmt.Errorf("light.blend_s %v: above 0 (0 would pop) and at most 0.5 s", l.BlendS)
	case !finite(l.SkinCap.Face) || l.SkinCap.Face <= 0 || !finite(l.SkinCap.Hands) || l.SkinCap.Hands <= 0 || l.SkinCap.Hands > l.SkinCap.Face:
		return fmt.Errorf("light.skin_cap face %v, hands %v: above 0, hands not above the face (hands never go to lamp white)", l.SkinCap.Face, l.SkinCap.Hands)
	case !finite(k.PatchHalfM[0]) || !finite(k.PatchHalfM[1]) || k.PatchHalfM[0] < 0.03 || k.PatchHalfM[0] > 0.2 || k.PatchHalfM[1] < 0.05 || k.PatchHalfM[1] > 0.4:
		return fmt.Errorf("contact.patch_half_m %v: across 0.03..0.2 m, along 0.05..0.4 m", k.PatchHalfM)
	case !finite(k.SoftM) || k.SoftM < 0.01 || k.SoftM > 0.15:
		return fmt.Errorf("contact.soft_m %v: 0.01..0.15 m", k.SoftM)
	case !finite(k.PatchStrength) || k.PatchStrength <= 0 || k.PatchStrength > 0.9:
		return fmt.Errorf("contact.patch_strength %v: above 0, at most 0.9 (a patch is not a hole)", k.PatchStrength)
	case !finite(k.LiftFullM) || k.LiftFullM < 0 || k.LiftNoneM <= k.LiftFullM || k.LiftNoneM > 0.3:
		return fmt.Errorf("contact.lift_full_m %v, lift_none_m %v: 0 <= full < none <= 0.3 m", k.LiftFullM, k.LiftNoneM)
	case !finite(k.BroadStrengthMin) || k.BroadStrengthMin < 0 || k.BroadStrengthMax < k.BroadStrengthMin || k.BroadStrengthMax > 0.9:
		return fmt.Errorf("contact.broad_strength_min %v, max %v: 0 <= min <= max <= 0.9", k.BroadStrengthMin, k.BroadStrengthMax)
	case !finite(k.BroadHalfM) || k.BroadHalfM < 0.05 || k.BroadHalfM > 0.6:
		return fmt.Errorf("contact.broad_half_m %v: 0.05..0.6 m", k.BroadHalfM)
	case !finite(k.CastHeightM) || k.CastHeightM < 1 || k.CastHeightM > 2.5:
		return fmt.Errorf("contact.cast_height_m %v: 1..2.5 m", k.CastHeightM)
	case !finite(k.CastLenM[0]) || !finite(k.CastLenM[1]) || k.CastLenM[0] < 0.2 || k.CastLenM[0] > 3 || k.CastLenM[1] < k.CastLenM[0] || k.CastLenM[1] > 4:
		return fmt.Errorf("contact.cast_len_m %v: 0.2 <= min <= max <= 4 m, min at most 3", k.CastLenM)
	case !finite(l.RimStrength) || l.RimStrength < 0 || l.RimStrength > 2 || !finite(l.RimMax) || l.RimMax < 0 || l.RimMax > 4:
		return fmt.Errorf("light.rim_strength %v, rim_max %v: strength 0..2, max 0..4 (an edge light is not a lamp)", l.RimStrength, l.RimMax)
	case !finite(l.RimSat) || l.RimSat < 1 || l.RimSat > 3:
		return fmt.Errorf("light.rim_sat %v: 1..3", l.RimSat)
	case !finite(l.RimEdge[0]) || !finite(l.RimEdge[1]) || l.RimEdge[0] < 0 || l.RimEdge[0] >= l.RimEdge[1] || l.RimEdge[1] > 1:
		return fmt.Errorf("light.rim_edge %v: 0 <= from < to <= 1", l.RimEdge)
	case !finite(l.FloorBounce) || l.FloorBounce < 0 || l.FloorBounce > 1:
		return fmt.Errorf("light.floor_bounce %v: 0..1 (the floor's albedo)", l.FloorBounce)
	}
	seen := map[string]bool{}
	for _, row := range c.Levels {
		switch {
		case !strings.HasPrefix(row.LevelID, "level."):
			return fmt.Errorf("levels: %q is not a level id", row.LevelID)
		case seen[row.LevelID]:
			return fmt.Errorf("levels: %s is listed twice", row.LevelID)
		case strings.TrimSpace(row.Why) == "":
			return fmt.Errorf("levels: %s has no reason", row.LevelID)
		case !strings.HasPrefix(row.Grid, "res://") || !strings.HasSuffix(row.Grid, ".json"):
			return fmt.Errorf("levels: %s grid %q: a res://...json file", row.LevelID, row.Grid)
		case row.Gain != nil && (!finite(*row.Gain) || *row.Gain <= 0 || *row.Gain > 4):
			return fmt.Errorf("levels: %s gain %v: above 0 and at most 4", row.LevelID, *row.Gain)
		}
		if row.Carrier != nil {
			if err := checkPlaceCarrier(row.LevelID, *row.Carrier, finite); err != nil {
				return err
			}
		}
		seen[row.LevelID] = true
	}
	return nil
}

func checkPlaceCarrier(level string, c PlaceCarrier, finite func(float64) bool) error {
	r := c.Region
	switch {
	case !strings.HasPrefix(c.GLB, "res://") || !strings.HasSuffix(c.GLB, ".glb"):
		return fmt.Errorf("levels: %s carrier.glb %q: a res://...glb file", level, c.GLB)
	case !finite(c.PlanX) || c.PlanX <= 0 || c.PlanX > 500:
		return fmt.Errorf("levels: %s carrier.plan_x %v: above 0 and at most 500 m", level, c.PlanX)
	case !finite(r.X[0]) || !finite(r.X[1]) || !finite(r.Z[0]) || !finite(r.Z[1]) || r.X[0] >= r.X[1] || r.Z[0] >= r.Z[1]:
		return fmt.Errorf("levels: %s carrier.region %v: x and z each [from, to] with from below to", level, r)
	}
	for i, l := range c.Lamps {
		ok := finite(l.Energy) && l.Energy > 0 && l.Energy <= 20 && finite(l.RangeM) && l.RangeM > 0 && l.RangeM <= 60
		for _, v := range l.Plan {
			ok = ok && finite(v)
		}
		for _, v := range l.Color {
			ok = ok && finite(v) && v >= 0 && v <= 1
		}
		if !ok {
			return fmt.Errorf("levels: %s carrier.lamps[%d] %+v: finite plan point, colour 0..1, energy 0..20, range 0..60 m", level, i, l)
		}
	}
	return nil
}

// clientPlaceLight: the numbers as the client reads them.
func clientPlaceLight(c *PlaceLight) map[string]any {
	levels := make([]map[string]any, 0, len(c.Levels))
	for _, row := range c.Levels {
		out := map[string]any{"level_id": row.LevelID, "grid": row.Grid, "glow_off": row.GlowOff}
		if row.Gain != nil {
			out["gain"] = *row.Gain
		}
		if row.Carrier != nil {
			lamps := make([]map[string]any, 0, len(row.Carrier.Lamps))
			for _, l := range row.Carrier.Lamps {
				lamps = append(lamps, map[string]any{"plan": l.Plan, "color": l.Color, "energy": l.Energy, "range_m": l.RangeM})
			}
			out["carrier"] = map[string]any{"glb": row.Carrier.GLB, "plan_x": row.Carrier.PlanX,
				"region": map[string]any{"x": row.Carrier.Region.X, "z": row.Carrier.Region.Z}, "lamps": lamps}
		}
		levels = append(levels, out)
	}
	return map[string]any{
		"light": map[string]any{"gain": c.Light.Gain, "warm_sat": c.Light.WarmSat, "cold_sat": c.Light.ColdSat, "ambient_k": c.Light.AmbientK, "blend_s": c.Light.BlendS,
			"adapt": c.Light.Adapt, "skin_cap": map[string]any{"face": c.Light.SkinCap.Face, "hands": c.Light.SkinCap.Hands},
			"rim_strength": c.Light.RimStrength, "rim_max": c.Light.RimMax, "rim_sat": c.Light.RimSat, "rim_edge": c.Light.RimEdge, "floor_bounce": c.Light.FloorBounce},
		"contact": map[string]any{"patch_half_m": c.Contact.PatchHalfM, "soft_m": c.Contact.SoftM, "patch_strength": c.Contact.PatchStrength, "lift_full_m": c.Contact.LiftFullM,
			"lift_none_m": c.Contact.LiftNoneM, "broad_strength_min": c.Contact.BroadStrengthMin, "broad_strength_max": c.Contact.BroadStrengthMax, "broad_half_m": c.Contact.BroadHalfM,
			"cast_height_m": c.Contact.CastHeightM, "cast_len_m": c.Contact.CastLenM},
		"levels": levels,
	}
}
