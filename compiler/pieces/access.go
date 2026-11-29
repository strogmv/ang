package pieces

import (
	"fmt"
	"slices"
)

// Vertical access (ladders and spiral stairs) as the level kernel sees it: every number a rule needs sits in the kind's own
// passport (PieceKind.Access, written next to the model), every threshold in the catalog's PieceAccessRules (CUE), and the
// code below is the one implementation: the pieces catalog (a kind's norms, a placed ladder's guard, foot and climb space) and
// the level builder (a vertical link of kind ladder/spiral) call the same functions.

// PieceAccessRules are the thresholds (millimetres) every passport is measured against; each has its source in the CUE.
type PieceAccessRules struct {
	PitchMin       int `json:"pitch_min_mm"`        // rung pitch, uniform: 29 CFR 1910.23(b)(1)-(2)
	PitchMax       int `json:"pitch_max_mm"`        //
	ClearMin       int `json:"clear_min_mm"`        // ladder width in the clear: 1910.23(b)(4)
	SpiralClearMin int `json:"spiral_clear_min_mm"` // spiral stair walkway width: 1910.25(d)(1)
	SpiralRiserMax int `json:"spiral_riser_max_mm"` // 1910.25(d)(2), the brief's 180-220
	CageFrom       int `json:"cage_from_mm"`        // a ladder this high or higher has the hoop cage
	RestEvery      int `json:"rest_every_mm"`       // no run without a rest platform longer than this
	GuardMin       int `json:"guard_min_mm"`        // guard rail at the top exit and on a spiral's landing
	RailGap        int `json:"rail_gap_mm"`         // the upper floor's rail must end this close to the stringer return
	// Where the climber's body hangs: its centre line stands this far from the wall plane (the rungs' axis at toe_mm from the wall, the body in
	// front of it): inside the first cell of the ladder, ClimbLineMin..ClimbLineMax (millimetres).
	ToeMin       int `json:"toe_min_mm"` // the rungs' axis from the wall, at least (1910.23(d)(2): 7 in = 178 mm)
	ClimbLineMin int `json:"climb_line_min_mm"`
	ClimbLineMax int `json:"climb_line_max_mm"`
	// What a climb costs in action points: getting on, the gate at the top, and per metre of rise (a ladder; a spiral stair is a
	// walk up, cheaper). Decision 28.11: 1 + 1 + 2 per metre, so a 3 m ladder is 8 AP, more than a 6 AP turn.
	ClimbEntryAP     int `json:"climb_entry_ap"`
	ClimbGateAP      int `json:"climb_gate_ap"`
	LadderAPPerMetre int `json:"ladder_ap_per_m"`
	SpiralAPPerMetre int `json:"spiral_ap_per_m"`
}

type PieceBox struct {
	Min [3]int `json:"min"`
	Max [3]int `json:"max"`
}

// PieceAccess is the passport of a vertical-access model. The frame of every point is the piece frame (the model's own
// origin, the corner of the footprint rotated 0), plan millimetres x east, y south; z is measured from the upper floor
// (the one the piece stands on, z = 0), so the foot floor lies at -Height.
type PieceAccess struct {
	Kind   string `json:"kind"` // "ladder" | "spiral"
	Caged  bool   `json:"caged"`
	Height int    `json:"height_mm"`        // upper floor above the foot floor
	Rungs  int    `json:"rungs,omitempty"`  // ladder: steps between the two floors; the pitch is Height / Rungs
	Risers int    `json:"risers,omitempty"` // spiral
	Riser  int    `json:"riser_mm,omitempty"`
	Clear  int    `json:"clear_width_mm"`
	Guard  int    `json:"guard_mm"` // the rail at the top: ladder stringer return, spiral handrail
	Gate   int    `json:"gate_mm"`  // self-closing gate at the top, 0 = none
	// ClimbLine (ladder): the climber's centre line from the wall plane; the level's ladder connector carries it (rung_offset_mm)
	ClimbLine int `json:"climb_line_mm,omitempty"`
	// RungAxis (ladder): the rungs\' axis from the wall plane (the passport\'s climb_axis); the climber\'s hands are on it
	RungAxis int        `json:"rung_axis_mm,omitempty"`
	Rest     []int      `json:"rest_z_mm,omitempty"` // heights above the foot floor of the rest platforms
	Outward  string     `json:"outward"`             // the side the climber stands on, piece frame ("south")
	Foot     [2][2]int  `json:"foot_mm"`             // approach at the bottom: [[xmin,xmax],[ymin,ymax]]
	Top      [2]int     `json:"top_mm"`              // the exit at the top, plan point
	Joints   [][2]int   `json:"joints_mm"`           // the upper floor's rail must end on these points (the stringer returns)
	Climb    []PieceBox `json:"climb_mm"`            // the climber's body volumes; z from the foot floor, like the model
}

// PieceGuard marks a kind as a guard rail along a floor edge: the rail's height, the side it stands on (piece frame) and how
// far its rail runs past the footprint at the start (local x = 0) and at the end (local x = width) of the run.
type PieceGuard struct {
	Height  int    `json:"height_mm"`
	Outward string `json:"outward"`
	Start   int    `json:"start_mm"`
	End     int    `json:"end_mm"`
}

var pieceSides = []string{"north", "east", "south", "west"}

// PieceTurnSide turns a side clockwise on the plan (y down) by the placement's rotation: 90 turns north to east.
func PieceTurnSide(side string, rotation int) string {
	i := slices.Index(pieceSides, side)
	if i < 0 {
		return ""
	}
	return pieceSides[(i+rotation/90)%4]
}

// PieceLocalPoint is a footprint-frame point of a piece after its rotation, relative to the rotated footprint's corner
// (the same transform PieceRotateRect applies to a rectangle).
func PieceLocalPoint(k PieceKind, rotation int, p [2]int, grid int) [2]int {
	w, h := k.Footprint.W*grid, k.Footprint.H*grid
	switch rotation {
	case 90:
		return [2]int{h - p[1], p[0]}
	case 180:
		return [2]int{w - p[0], h - p[1]}
	case 270:
		return [2]int{p[1], w - p[0]}
	}
	return p
}

// PieceRuleError is a refusal by one named rule; the level builder reports Code as the failed check.
type PieceRuleError struct{ ID, Code, Detail string }

func (e *PieceRuleError) Error() string {
	return fmt.Sprintf("pieces %s: %s: %s", e.ID, e.Code, e.Detail)
}

// Check is the kind-level norm check of a passport: one rule, one code, one reason.
func (a PieceAccess) Check(id string, r PieceAccessRules) error {
	fail := func(code, format string, args ...any) error {
		return &PieceRuleError{ID: id, Code: code, Detail: fmt.Sprintf(format, args...)}
	}
	if a.Kind != "ladder" && a.Kind != "spiral" {
		return fail("access-kind", "unknown vertical access kind %q", a.Kind)
	}
	if a.Height < 1 || a.Clear < 1 || a.Guard < 1 {
		return fail("access-passport", "height, clear width and guard height are required")
	}
	if r.PitchMin < 1 || r.PitchMax < r.PitchMin || r.ClearMin < 1 || r.CageFrom < 1 || r.RestEvery < 1 || r.GuardMin < 1 || r.LadderAPPerMetre < 1 || r.SpiralAPPerMetre < 1 || r.ClimbEntryAP < 0 || r.ClimbGateAP < 0 {
		return fail("access-rules", "access rules are not set")
	}
	if a.Guard < r.GuardMin {
		return fail("access-guard", "guard %d mm below the %d mm minimum", a.Guard, r.GuardMin)
	}
	if a.Gate < 1 {
		return fail("access-gate", "the top exit has no self-closing gate")
	}
	if a.Kind == "ladder" && (a.RungAxis < r.ToeMin || r.ToeMin < 1) {
		return fail("access-toe", "the rungs' axis is %d mm from the wall, at least %d mm", a.RungAxis, r.ToeMin)
	}
	if a.Kind == "ladder" && (a.ClimbLine < r.ClimbLineMin || a.ClimbLine > r.ClimbLineMax || r.ClimbLineMin < 1) {
		return fail("access-climb-line", "the climber's line %d mm from the wall is outside %d-%d mm", a.ClimbLine, r.ClimbLineMin, r.ClimbLineMax)
	}
	if a.Kind == "spiral" {
		if a.Risers < 1 || a.Riser < 1 || a.Rest != nil || a.Caged {
			return fail("access-passport", "a spiral has risers and no cage or rest platform")
		}
		if got := a.Risers * a.Riser; got < a.Height-a.Risers || got > a.Height+a.Risers {
			return fail("spiral-rise", "%d risers of %d mm do not make %d mm", a.Risers, a.Riser, a.Height)
		}
		if a.Riser > r.SpiralRiserMax {
			return fail("spiral-riser", "riser %d mm above the %d mm maximum", a.Riser, r.SpiralRiserMax)
		}
		if a.Clear < r.SpiralClearMin {
			return fail("spiral-clear", "walkway %d mm below the %d mm minimum", a.Clear, r.SpiralClearMin)
		}
		return nil
	}
	if a.Rungs < 1 {
		return fail("access-passport", "rungs are required")
	}
	if pitch := float64(a.Height) / float64(a.Rungs); pitch < float64(r.PitchMin) || pitch > float64(r.PitchMax) {
		return fail("ladder-pitch", "rung pitch %.1f mm outside %d-%d", pitch, r.PitchMin, r.PitchMax)
	}
	if a.Clear < r.ClearMin {
		return fail("ladder-width", "clear width %d mm below the %d mm minimum", a.Clear, r.ClearMin)
	}
	if a.Height >= r.CageFrom && !a.Caged {
		return fail("ladder-cage", "%d mm high and no cage (from %d mm)", a.Height, r.CageFrom)
	}
	stops := append([]int{0}, a.Rest...)
	slices.Sort(stops)
	stops = append(stops, a.Height)
	for i := 1; i < len(stops); i++ {
		if stops[i] <= stops[i-1] || stops[i] > a.Height {
			return fail("ladder-rest", "rest platforms out of order")
		}
		if run := stops[i] - stops[i-1]; run > r.RestEvery {
			return fail("ladder-rest", "%d mm run without a rest platform (up to %d mm)", run, r.RestEvery)
		}
	}
	return nil
}

// accessPlan is a piece-frame point on the level plan, in millimetres.
func accessPlan(k PieceKind, p PiecePlaced, grid int, pt [2]int) [2]int {
	q := PieceLocalPoint(k, p.Rotation, pt, grid)
	return [2]int{p.At.X*grid + q[0], p.At.Y*grid + q[1]}
}

// CheckPlaced is the placement check of one ladder on its level: the guard along the upper floor next to the opening, the
// landing below the foot, the free climbing space. floor says where the upper floor is; guard gives the highest blocking
// volume top of a cell and the placed guard kind of it; lowers are the placed pieces of layer "lower".
type PieceLower struct {
	ID    string
	Rect  PieceRect // absolute cells
	Level int
	Rail  int
}
type PieceGuardCell struct {
	Top  int
	Kind PieceKind
	P    PiecePlaced
}

func (c PieceCatalog) CheckPlaced(k PieceKind, p PiecePlaced, floor map[PieceCell]bool, guard map[PieceCell]PieceGuardCell, solid map[PieceCell]bool, lowers []PieceLower) error {
	a := k.Access
	if a == nil || a.Kind != "ladder" {
		return nil
	}
	g := c.Grid
	r := c.AccessRules
	fail := func(code, format string, args ...any) error {
		return &PieceRuleError{ID: p.ID, Code: code, Detail: fmt.Sprintf(format, args...)}
	}
	out := PieceTurnSide(a.Outward, p.Rotation)
	if out == "" {
		return fail("access-passport", "outward side %q", a.Outward)
	}
	// the rotated footprint cells and the cells next to it
	rect := PieceRotateRect(k.Footprint, k, p.Rotation)
	rect.X, rect.Y = p.At.X, p.At.Y
	step := map[string]PieceCell{"north": {X: 0, Y: -1}, "east": {X: 1, Y: 0}, "south": {X: 0, Y: 1}, "west": {X: -1, Y: 0}}
	next := func(at PieceCell, side string) PieceCell {
		return PieceCell{X: at.X + step[side].X, Y: at.Y + step[side].Y}
	}
	// the drop side must be a drop: floor beyond the opening would make the ladder a decoration
	for y := rect.Y; y < rect.Y+rect.H; y++ {
		for x := rect.X; x < rect.X+rect.W; x++ {
			if floor[next(PieceCell{X: x, Y: y}, out)] && !rect.Contains(next(PieceCell{X: x, Y: y}, out)) {
				return fail("access-edge", "floor beyond the ladder's drop side at %d,%d: nothing to climb down", x, y)
			}
		}
	}
	// the guard rail along the floor edge on both sides of the opening, ending on the stringer returns
	for i, side := range []string{turnSide(out, 3), turnSide(out, 1)} {
		var cells []PieceCell
		for y := rect.Y; y < rect.Y+rect.H; y++ {
			for x := rect.X; x < rect.X+rect.W; x++ {
				at := PieceCell{X: x, Y: y}
				n := next(at, side)
				if !rect.Contains(n) {
					cells = append(cells, n)
				}
			}
		}
		for _, n := range cells {
			if !floor[n] {
				continue // the floor ends here: its own edge is the level's boundary, not this ladder's gap
			}
			gc, ok := guard[n]
			if !ok || gc.Top < r.GuardMin || gc.Kind.Guard == nil {
				return fail("access-guard", "no %d mm guard rail on the floor edge next to the opening (cell %d,%d)", r.GuardMin, n.X, n.Y)
			}
			if PieceTurnSide(gc.Kind.Guard.Outward, gc.P.Rotation) != out {
				return fail("access-guard", "the guard at %d,%d stands on the wrong side of the edge", n.X, n.Y)
			}
			// which end of the rail piece faces the ladder
			toward := turnSide(side, 2)
			var reach int
			run := PieceTurnSide("east", gc.P.Rotation) // where the local +x of the rail points
			switch toward {
			case run:
				reach = gc.Kind.Guard.End
			case turnSide(run, 2):
				reach = gc.Kind.Guard.Start
			default:
				return fail("access-guard", "the guard at %d,%d does not run along the edge", n.X, n.Y)
			}
			// distance from the rail's end to the nearest joint along the edge's axis
			boundary := 0 // plan mm of the cell side that faces the ladder
			axisX := side == "east" || side == "west"
			if axisX {
				boundary = n.X * g
				if toward == "east" {
					boundary += g
				}
			} else {
				boundary = n.Y * g
				if toward == "south" {
					boundary += g
				}
			}
			endAt := boundary
			if toward == "east" || toward == "south" {
				endAt += reach
			} else {
				endAt -= reach
			}
			best := -1
			for _, j := range a.Joints {
				q := accessPlan(k, p, g, j)
				v := q[1]
				if axisX {
					v = q[0]
				}
				if d := abs(v - endAt); best < 0 || d < best {
					best = d
				}
			}
			if best < 0 || best > r.RailGap {
				return fail("access-rail-gap", "the rail ends %d mm from the stringer return (up to %d mm)", best, r.RailGap)
			}
			_ = i
		}
	}
	// the landing: the approach box at the foot lies inside one lower floor whose level is the foot floor, guarded
	lo := [2]int{1 << 30, 1 << 30}
	hi := [2]int{-1 << 30, -1 << 30}
	for _, x := range a.Foot[0] {
		for _, y := range a.Foot[1] {
			q := accessPlan(k, p, g, [2]int{x, y})
			for d := range 2 {
				lo[d], hi[d] = min(lo[d], q[d]), max(hi[d], q[d])
			}
		}
	}
	landed := false
	for _, l := range lowers {
		if l.Rail == 0 {
			continue // a channel bed or a beam below the base floor: nobody stands on it, it is no landing
		}
		if lo[0] >= l.Rect.X*g && hi[0] <= (l.Rect.X+l.Rect.W)*g && lo[1] >= l.Rect.Y*g && hi[1] <= (l.Rect.Y+l.Rect.H)*g {
			if l.Level != -a.Height {
				return fail("access-foot", "the landing %s is at %d mm, the ladder's foot floor at %d mm", l.ID, l.Level, -a.Height)
			}
			if l.Rail < r.GuardMin {
				return fail("access-foot", "the landing %s has a %d mm rail (needs %d mm)", l.ID, l.Rail, r.GuardMin)
			}
			landed = true
		}
	}
	if !landed {
		return fail("access-foot", "no landing under the ladder's foot")
	}
	// the climbing space is free of every blocking volume on the floors it passes
	for _, b := range a.Climb {
		var bl, bh [2]int
		first := true
		for _, x := range []int{b.Min[0], b.Max[0]} {
			for _, y := range []int{b.Min[1], b.Max[1]} {
				q := accessPlan(k, p, g, [2]int{x, y})
				for d := range 2 {
					if first {
						bl[d], bh[d] = q[d], q[d]
					} else {
						bl[d], bh[d] = min(bl[d], q[d]), max(bh[d], q[d])
					}
				}
				first = false
			}
		}
		for y := bl[1] / g; y*g < bh[1]; y++ {
			for x := bl[0] / g; x*g < bh[0]; x++ {
				at := PieceCell{X: x, Y: y}
				if solid[at] && !rect.Contains(at) {
					return fail("access-climb", "another piece stands in the climbing space at %d,%d", x, y)
				}
			}
		}
	}
	return nil
}

func turnSide(side string, quarters int) string {
	i := slices.Index(pieceSides, side)
	return pieceSides[(i+quarters)%4]
}
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// validateAccessKind holds the kind-level rules of the vertical-access fields of one kind.
func (c PieceCatalog) validateAccessKind(k PieceKind) error {
	if k.Layer == "lower" {
		// a landing has a rail (a body may stand on it, PieceAccess.Foot is checked against it); a channel bed, a beam or a wall
		// below the base floor has none (Rail 0): nobody stands there, so it can never be a landing
		// volumes of a lower piece stand on ITS OWN floor (0 = the level of the piece), not on the base floor: the guard of a landing
		// that blocks its edge cells for the body; they never enter the base floor's obstacles
		if k.LevelMM >= 0 || k.Rail < 0 || k.Access != nil || k.Guard != nil {
			return fmt.Errorf("pieces %s: a lower piece needs a level below the base floor", k.ID)
		}
		for _, v := range k.Volumes {
			if v.Bottom != 0 || !v.Blocks || v.Top > max(k.Rail, 1) {
				return fmt.Errorf("pieces %s: a lower piece's volume is a blocker on its own floor, up to its rail (%d mm)", k.ID, k.Rail)
			}
		}
	} else if k.LevelMM != 0 || k.Rail != 0 {
		return fmt.Errorf("pieces %s: level and rail belong to the lower layer", k.ID)
	}
	if k.WallSide != "" && (k.Layer != "lower" || k.Rail < 1 || PieceTurnSide(k.WallSide, 0) == "") || k.WallBottom != 0 && (k.Layer != "structure" || k.WallBottom >= 0) {
		return fmt.Errorf("pieces %s: a landing (lower, with a rail) has a wall side; a retaining wall (structure) goes down below the base floor", k.ID)
	}
	if k.Guard != nil {
		if k.Layer != "structure" || k.Guard.Height < c.AccessRules.GuardMin || k.Guard.Start < -500 || k.Guard.End < -500 || PieceTurnSide(k.Guard.Outward, 0) == "" {
			return fmt.Errorf("pieces %s: guard rail: structure layer, height from %d mm, outward side", k.ID, c.AccessRules.GuardMin)
		}
		top := 0
		for _, v := range k.Volumes {
			if v.Blocks {
				top = max(top, v.Top)
			}
		}
		if top < k.Guard.Height {
			return fmt.Errorf("pieces %s: guard rail %d mm but the blocking volume stops at %d mm", k.ID, k.Guard.Height, top)
		}
	}
	if k.Access != nil {
		if k.Layer != "structure" || PieceTurnSide(k.Access.Outward, 0) == "" {
			return fmt.Errorf("pieces %s: vertical access stands in the structure layer with an outward side", k.ID)
		}
		return k.Access.Check(k.ID, c.AccessRules)
	}
	return nil
}

// checkAccessPlaced runs the placement checks of every placed ladder against what the level placed around it.
func (c PieceCatalog) checkAccessPlaced(l PieceLayout, floor, solid map[PieceCell]bool, lowers []PieceLower) error {
	guard := map[PieceCell]PieceGuardCell{}
	for _, p := range l.Pieces {
		k, _ := c.Kind(p.Kind)
		if k.Guard == nil {
			continue
		}
		for _, v := range k.Volumes {
			if !v.Blocks {
				continue
			}
			r := PieceRotateRect(v.Rect, k, p.Rotation)
			for y := r.Y; y < r.Y+r.H; y++ {
				for x := r.X; x < r.X+r.W; x++ {
					at := PieceCell{X: p.At.X + x, Y: p.At.Y + y}
					if old, ok := guard[at]; !ok || v.Top > old.Top {
						guard[at] = PieceGuardCell{Top: v.Top, Kind: k, P: p}
					}
				}
			}
		}
	}
	for _, p := range l.Pieces {
		k, _ := c.Kind(p.Kind)
		if err := c.CheckPlaced(k, p, floor, guard, solid, lowers); err != nil {
			return err
		}
	}
	return nil
}

// ClimbCost is the action points one climb takes, up or down: getting on, the rise at the kind's rate (rounded up to a
// whole point per started metre) and the gate at the top.
func (a PieceAccess) ClimbCost(r PieceAccessRules) int {
	rate := r.LadderAPPerMetre
	if a.Kind == "spiral" {
		rate = r.SpiralAPPerMetre
	}
	metres := (a.Height + 999) / 1000
	return r.ClimbEntryAP + metres*rate + r.ClimbGateAP
}

// PieceClimber is what the rules need to know of the one who wants to climb.
type PieceClimber struct {
	InCombat    bool // a ladder is no place for a fight: nobody attacks, parries or dodges on it
	PushesCart  bool // carts and stretchers go by the lifting deck or the freight lift
	LoadInHands bool // both hands are on the rungs: no two-handed load, no weapon drawn
	APLeft      int
}

// CheckClimb says whether the climber may start this climb now; the code is the reason (the same names the tests and the
// client's refusal texts use).
func (a PieceAccess) CheckClimb(c PieceClimber, r PieceAccessRules) error {
	fail := func(code, detail string) error { return &PieceRuleError{ID: a.Kind, Code: code, Detail: detail} }
	switch {
	case c.InCombat:
		return fail("climb-combat", "no climbing in a fight")
	case c.PushesCart:
		return fail("climb-cart", "a cart does not go up a ladder")
	case c.LoadInHands:
		return fail("climb-hands", "both hands are on the rungs: put the load down or put the weapon away")
	}
	if cost := a.ClimbCost(r); c.APLeft < cost {
		return fail("climb-ap", fmt.Sprintf("the climb takes %d action points, %d left", cost, c.APLeft))
	}
	return nil
}
