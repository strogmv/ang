package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"cuelang.org/go/cue"
)

// PeopleMotion is world.people_motion (bench-to-game-v1, merge lane A): how fast people walk, in one place. The hero's walk and run (derived in CUE from
// the same inputs the server's life model reads: the hub cell, life.move_ticks and hero_body.run_factor, so they cannot drift from the server's pace) and the
// walk of the gait profiles of the character bench (young_man, old_man, woman_heavy: m/s for a body of HeightRefM, times (height / HeightRefM)^HeightExp for
// another). Presentation only: the client's gait (hero_gait.gd) and the pack tools read these numbers from generated/presentation.json people_motion.
type PeopleMotion struct {
	MotionTickS float64                        `json:"motion_tick_s"`
	WalkMS      float64                        `json:"walk_m_s"`
	RunMS       float64                        `json:"run_m_s"`
	HeightRefM  float64                        `json:"height_ref_m"`
	HeightExp   float64                        `json:"height_exp"`
	Profiles    map[string]PeopleMotionProfile `json:"profiles"`
}

// PeopleMotionProfile is the walk of one gait profile of the bench (tools/char-bench/gait_table.json speed_mps).
type PeopleMotionProfile struct {
	WalkMS float64 `json:"walk_m_s"`
}

func readPeopleMotion(world cue.Value) (*PeopleMotion, error) {
	v := world.LookupPath(cue.ParsePath("people_motion"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.people_motion: %w", err)
	}
	var out PeopleMotion
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("world.people_motion: %w", err)
	}
	if err := checkPeopleMotion(out); err != nil {
		return nil, fmt.Errorf("world.people_motion: %w", err)
	}
	return &out, nil
}

func checkPeopleMotion(m PeopleMotion) error {
	finite := func(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
	switch {
	case !finite(m.MotionTickS) || m.MotionTickS <= 0 || m.MotionTickS > 1:
		return fmt.Errorf("motion_tick_s %v: more than 0 and at most 1 s", m.MotionTickS)
	case !finite(m.WalkMS) || m.WalkMS <= 0 || m.WalkMS > 3:
		return fmt.Errorf("walk_m_s %v: more than 0 and at most 3 m/s", m.WalkMS)
	case !finite(m.RunMS) || m.RunMS < m.WalkMS || m.RunMS > 8:
		return fmt.Errorf("run_m_s %v: from the walk %v to 8 m/s (a run is not slower than a walk)", m.RunMS, m.WalkMS)
	case !finite(m.HeightRefM) || m.HeightRefM < 1 || m.HeightRefM > 2.5:
		return fmt.Errorf("height_ref_m %v: 1..2.5 m", m.HeightRefM)
	case !finite(m.HeightExp) || m.HeightExp < 0 || m.HeightExp > 1:
		return fmt.Errorf("height_exp %v: 0..1 (0 the same pace for every height, 1 in proportion)", m.HeightExp)
	case len(m.Profiles) == 0:
		return fmt.Errorf("profiles: none (the bench's gait profiles are the walk of every person who is not the hero)")
	}
	for name, p := range m.Profiles {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("profiles: an empty name")
		}
		if !finite(p.WalkMS) || p.WalkMS <= 0 || p.WalkMS > m.WalkMS {
			return fmt.Errorf("profiles.%s.walk_m_s %v: more than 0 and not above the hero's walk %v m/s", name, p.WalkMS, m.WalkMS)
		}
	}
	return nil
}

// clientPeopleMotion: the numbers as the client and the packer read them.
func clientPeopleMotion(m *PeopleMotion) map[string]any {
	profiles := map[string]any{}
	for name, p := range m.Profiles {
		profiles[name] = map[string]any{"walk_m_s": p.WalkMS}
	}
	return map[string]any{"motion_tick_s": m.MotionTickS, "walk_m_s": m.WalkMS, "run_m_s": m.RunMS, "height_ref_m": m.HeightRefM, "height_exp": m.HeightExp, "profiles": profiles}
}
