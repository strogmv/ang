package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"

	"cuelang.org/go/cue"
)

// CameraFrame is world.camera_frame (camera frame v1, design/camera/crpg-camera-research-2026-11): the height of the game's
// orthographic frame in metres (Camera3D.size; the 35°/37° angles are the level's own and never change here), the wheel's
// range, the player's walk distance, the conversation's and the fight's, and how the camera glides between them. Presentation only: the block goes
// to the client (presentation.json "camera_frame") and never into the server's world (json:"-" on Compiled), so no distance can
// change an outcome. The client (client-godot/camera_zoom.gd) holds no distance of its own.
type CameraFrame struct {
	MinM         float64          `json:"min_m"`
	MaxM         float64          `json:"max_m"`
	WalkDefaultM float64          `json:"walk_default_m"`
	TalkDefaultM float64          `json:"talk_default_m"`
	SmallScreen  CameraSmallFrame `json:"small_screen"`
	FightDefault float64          `json:"fight_default_m"`
	Step         float64          `json:"step"`
	StickDead    float64          `json:"stick_deadzone"`
	StickNotches float64          `json:"stick_notches_per_s"`
	GlideS       float64          `json:"glide_s"`
	FightGlideS  float64          `json:"fight_glide_s"`
	SettleM      float64          `json:"settle_m"`
}

// CameraSmallFrame: a window not higher than MaxHeightPx (the Steam Deck's 800) starts at its own walk distance.
type CameraSmallFrame struct {
	MaxHeightPx  int     `json:"max_height_px"`
	WalkDefaultM float64 `json:"walk_default_m"`
	TalkDefaultM float64 `json:"talk_default_m"`
}

func readCameraFrame(world cue.Value) (*CameraFrame, error) {
	v := world.LookupPath(cue.ParsePath("camera_frame"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.camera_frame: %w", err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var out CameraFrame
	if err := d.Decode(&out); err != nil {
		return nil, fmt.Errorf("world.camera_frame: %w", err)
	}
	if err := out.validate(); err != nil {
		return nil, fmt.Errorf("world.camera_frame: %w", err)
	}
	return &out, nil
}

// validate: the schema's ranges again (the schema is the author's; this is what the client relies on) and the rules between
// the numbers: every default lies inside the wheel's range, a conversation only comes closer than the walk (never farther), the
// small screen is not wider than a full one.
func (f CameraFrame) validate() error {
	if f.MinM < 3 || f.MinM >= f.MaxM || f.MaxM > 24 {
		return fmt.Errorf("min_m %.2f / max_m %.2f: want 3 <= min < max <= 24", f.MinM, f.MaxM)
	}
	in := func(name string, v float64) error {
		if v < f.MinM || v > f.MaxM {
			return fmt.Errorf("%s %.2f is outside the wheel's range %.2f..%.2f", name, v, f.MinM, f.MaxM)
		}
		return nil
	}
	for name, v := range map[string]float64{"walk_default_m": f.WalkDefaultM, "talk_default_m": f.TalkDefaultM, "small_screen.walk_default_m": f.SmallScreen.WalkDefaultM,
		"small_screen.talk_default_m": f.SmallScreen.TalkDefaultM, "fight_default_m": f.FightDefault} {
		if err := in(name, v); err != nil {
			return err
		}
	}
	if f.SmallScreen.MaxHeightPx < 400 || f.SmallScreen.MaxHeightPx > 1080 {
		return fmt.Errorf("small_screen.max_height_px %d: want 400..1080", f.SmallScreen.MaxHeightPx)
	}
	if f.SmallScreen.WalkDefaultM > f.WalkDefaultM {
		return fmt.Errorf("small_screen.walk_default_m %.2f is farther than the full screen's %.2f: a small screen needs people as big or bigger", f.SmallScreen.WalkDefaultM, f.WalkDefaultM)
	}
	if f.TalkDefaultM > f.WalkDefaultM {
		return fmt.Errorf("talk_default_m %.2f is farther than the walk's %.2f: a conversation only brings the camera closer", f.TalkDefaultM, f.WalkDefaultM)
	}
	if f.SmallScreen.TalkDefaultM > f.SmallScreen.WalkDefaultM {
		return fmt.Errorf("small_screen.talk_default_m %.2f is farther than the small screen's walk %.2f: a conversation only brings the camera closer", f.SmallScreen.TalkDefaultM, f.SmallScreen.WalkDefaultM)
	}
	if f.SmallScreen.TalkDefaultM > f.TalkDefaultM {
		return fmt.Errorf("small_screen.talk_default_m %.2f is farther than the full screen's %.2f: a small screen needs people as big or bigger", f.SmallScreen.TalkDefaultM, f.TalkDefaultM)
	}
	if f.StickDead < 0.1 || f.StickDead > 0.8 || f.StickNotches <= 0 || f.StickNotches > 10 {
		return fmt.Errorf("stick_deadzone %.2f (0.1..0.8) or stick_notches_per_s %.2f (0..10] out of range", f.StickDead, f.StickNotches)
	}
	if f.Step <= 0 || f.Step > 0.3 || f.GlideS <= 0 || f.GlideS > 1 || f.FightGlideS <= 0 || f.FightGlideS > 2 || f.SettleM <= 0 || f.SettleM > 0.05 {
		return fmt.Errorf("step, glide_s, fight_glide_s or settle_m out of range")
	}
	return nil
}
