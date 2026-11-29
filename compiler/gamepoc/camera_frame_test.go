package gamepoc

import (
	"strings"
	"testing"
)

func cameraFrameOK() CameraFrame {
	return CameraFrame{MinM: 7, MaxM: 16, WalkDefaultM: 9, SmallScreen: CameraSmallFrame{MaxHeightPx: 800, WalkDefaultM: 8.5},
		FightDefault: 12, Step: .08, StickDead: .35, StickNotches: 3, GlideS: .12, FightGlideS: .35, SettleM: .005}
}

// The numbers the client relies on: every default inside the wheel's range, a small screen no farther than a full one.
func TestCameraFrameNumbers(t *testing.T) {
	if err := cameraFrameOK().validate(); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		want   string
		change func(*CameraFrame)
	}{
		"range":         {"want 3 <= min < max", func(f *CameraFrame) { f.MinM = 16 }},
		"too far":       {"max_m", func(f *CameraFrame) { f.MaxM = 30 }},
		"walk outside":  {"walk_default_m 6.00 is outside", func(f *CameraFrame) { f.WalkDefaultM = 6 }},
		"fight outside": {"fight_default_m 18.00 is outside", func(f *CameraFrame) { f.FightDefault = 18 }},
		"small outside": {"small_screen.walk_default_m 17.00 is outside", func(f *CameraFrame) { f.SmallScreen.WalkDefaultM = 17 }},
		"small farther": {"farther than the full screen", func(f *CameraFrame) { f.SmallScreen.WalkDefaultM = 10 }},
		"small height":  {"max_height_px", func(f *CameraFrame) { f.SmallScreen.MaxHeightPx = 100 }},
		"stick dead":    {"stick_deadzone", func(f *CameraFrame) { f.StickDead = 0 }},
		"stick rate":    {"stick_notches_per_s", func(f *CameraFrame) { f.StickNotches = 20 }},
		"step":          {"out of range", func(f *CameraFrame) { f.Step = 0 }},
		"glide":         {"out of range", func(f *CameraFrame) { f.GlideS = 3 }},
	} {
		f := cameraFrameOK()
		test.change(&f)
		err := f.validate()
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("%s: want an error with %q, got %v", name, test.want, err)
		}
	}
}
