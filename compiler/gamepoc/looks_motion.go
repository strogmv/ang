package gamepoc

import (
	"fmt"
	"math"
)

// The look's carriage over the shared clips (owner 15.11: «походка следует телу», doc 09 10.11) and the chest's breath of every person.
// Only the view: the server never sees it; the client draws it every frame. Posture: spine, neck and head pitch offsets after the clips,
// per clip group (walk: walk and run; stand: idle and the stances), degrees forward (negative: more upright); world.art.posture_age adds
// a stoop by the wearer's age. (The swing of an apron's panels went with the old rig and the clothing system, merge lane B.)

// LookPosture: pitch offsets of the spine, neck and head per clip group (degrees forward; negative: more upright).
type LookPosture struct {
	Walk  map[string]float64 `json:"walk,omitempty"`
	Stand map[string]float64 `json:"stand,omitempty"`
}

// Breathing: the chest's rise and fall over any idle or stance of any look (owner 29.11: «робот не дышит»; the stance clips' own breath
// is about one degree, invisible at the game's frame). Only the view: the client lays an offset on the spine, the shoulders, the neck and
// the head after the clips, the same for every look, so a look made later breathes by itself (world.art.breathing). Degrees are the
// extension on the inhale (a chest bone leans back; a negative neck or head angle is the counter-pitch that keeps the gaze level).
type Breathing struct {
	RatePerMin      float64 `json:"rate_per_min"`
	InhaleShare     float64 `json:"inhale_share"`
	UpperChestDeg   float64 `json:"upper_chest_deg"`
	ChestDeg        float64 `json:"chest_deg"`
	ShoulderLiftDeg float64 `json:"shoulder_lift_deg"`
	NeckDeg         float64 `json:"neck_deg"`
	HeadDeg         float64 `json:"head_deg"`
}

var (
	breathRate     = [2]float64{6, 30}
	breathInhale   = [2]float64{0.25, 0.6}
	breathChestMax = 8.0
	breathNeckMax  = 6.0
)

// checkBreathing: a resting adult's rate, an inhale shorter than the exhale, the angles small (a heave is not a breath).
func checkBreathing(b *Breathing) error {
	if b == nil {
		return nil
	}
	if !within(b.RatePerMin, breathRate) || !within(b.InhaleShare, breathInhale) {
		return fmt.Errorf("art.breathing: rate %g..%g a minute, inhale share %g..%g of the cycle", breathRate[0], breathRate[1], breathInhale[0], breathInhale[1])
	}
	for name, v := range map[string]float64{"upper_chest_deg": b.UpperChestDeg, "chest_deg": b.ChestDeg, "shoulder_lift_deg": b.ShoulderLiftDeg} {
		if !within(v, [2]float64{0, breathChestMax}) {
			return fmt.Errorf("art.breathing: %s %g is beyond 0..%g degrees", name, v, breathChestMax)
		}
	}
	for name, v := range map[string]float64{"neck_deg": b.NeckDeg, "head_deg": b.HeadDeg} {
		if !within(v, [2]float64{-breathNeckMax, breathNeckMax}) {
			return fmt.Errorf("art.breathing: %s %g is beyond +-%g degrees", name, v, breathNeckMax)
		}
	}
	return nil
}

// LookPostureAge: what a wearer of this age or older adds to his look's posture (world.art.posture_age; the highest band
// reached counts).
type LookPostureAge struct {
	FromAge int64 `json:"from_age"`
	LookPosture
}

var (
	// The bones a posture may pitch (Godot's humanoid names of the one skeleton: the trunk, the neck and the head).
	lookPostureBones  = map[string]bool{"Spine": true, "Chest": true, "UpperChest": true, "Neck": true, "Head": true}
	lookPostureMaxDeg = 30.0
)

func within(x float64, r [2]float64) bool { return !math.IsNaN(x) && x >= r[0] && x <= r[1] }

func checkPostureGroups(where string, p LookPosture) error {
	for group, m := range map[string]map[string]float64{"walk": p.Walk, "stand": p.Stand} {
		for bone, deg := range m {
			if !lookPostureBones[bone] {
				return fmt.Errorf("%s: posture %s: %q is not a trunk, neck or head bone (Spine, Chest, UpperChest, Neck, Head)", where, group, bone)
			}
			if math.IsNaN(deg) || math.Abs(deg) > lookPostureMaxDeg {
				return fmt.Errorf("%s: posture %s %s: %g degrees is beyond %g", where, group, bone, deg, lookPostureMaxDeg)
			}
		}
	}
	return nil
}

// checkPostureAge: bands from an adult age up, ascending, each with valid offsets.
func checkPostureAge(bands []LookPostureAge) error {
	last := int64(-1)
	for i, b := range bands {
		if b.FromAge < 16 || b.FromAge > 100 || b.FromAge <= last {
			return fmt.Errorf("art.posture_age[%d]: from_age %d must be 16..100 and above the band before", i, b.FromAge)
		}
		last = b.FromAge
		if err := checkPostureGroups(fmt.Sprintf("art.posture_age[%d]", i), b.LookPosture); err != nil {
			return err
		}
	}
	return nil
}
