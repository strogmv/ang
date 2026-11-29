package levelbuilder

import (
	"errors"
	"fmt"
)

// Vertical access (kind "ladder" or "spiral" of a block's vertical link): a service way between two floors for one body on
// foot. The model is a piece kind with a passport (PieceKind.Access), the thresholds are the catalog's access rules; the norm
// checks of the passport itself are the pieces package's, here are the checks of the place it stands in.

func builderIsAccess(kind string) bool { return kind == "ladder" || kind == "spiral" }

// accessFail turns a refusal by a named rule of the pieces package into the builder's failure of the same check name.
func accessFail(l BuilderLayout, v BuilderVertical, err error, at BuilderPoint) error {
	var rule *PieceRuleError
	if errors.As(err, &rule) {
		return builderFail(l, rule.Code, v.ID, "", at, rule.Detail)
	}
	return err
}

// accessLinkNorms is what a link of kind ladder/spiral must satisfy wherever it is written: its model, the passport's norms,
// the two nodes and the width. models are the models of the block variant (or the layout), nodes in any one frame.
func (c BuilderCatalog) accessLinkNorms(models []BuilderModel, v BuilderVertical) (PieceKind, BuilderModel, error) {
	var m BuilderModel
	found := false
	for _, x := range models {
		if x.ID == v.Model {
			m, found = x, true
			break
		}
	}
	if !found || c.Pieces == nil {
		return PieceKind{}, m, &PieceRuleError{ID: v.ID, Code: "access-passport", Detail: "the link names no model of its block"}
	}
	k, ok := c.Pieces.Kind(m.Asset)
	if !ok || k.Access == nil {
		return k, m, &PieceRuleError{ID: v.ID, Code: "access-passport", Detail: "model " + m.Asset + " has no vertical-access passport"}
	}
	a := k.Access
	if a.Kind != v.Kind {
		return k, m, &PieceRuleError{ID: v.ID, Code: "access-kind", Detail: fmt.Sprintf("a %s link on a %s model", v.Kind, a.Kind)}
	}
	if err := a.Check(k.ID, c.Pieces.AccessRules); err != nil {
		return k, m, err
	}
	if len(v.Nodes) != 2 {
		return k, m, &PieceRuleError{ID: v.ID, Code: "access-landing", Detail: "a ladder or spiral link has exactly two nodes: the foot and the top"}
	}
	if got := v.Nodes[1].Z - v.Nodes[0].Z; got != a.Height {
		return k, m, &PieceRuleError{ID: v.ID, Code: "access-height", Detail: fmt.Sprintf("the nodes are %d mm apart, the passport climbs %d mm", got, a.Height)}
	}
	if v.Width < a.Clear {
		return k, m, &PieceRuleError{ID: v.ID, Code: "access-width", Detail: fmt.Sprintf("link width %d mm below the passport's %d mm", v.Width, a.Clear)}
	}
	return k, m, nil
}

// accessPoint is a point of the model's piece frame on the layout; z is measured from the foot floor. The ladder's GLB has its origin at the
// upper floor (its node is lowered by the ladder's height, the foot floor lies Height under At.Z): At.Z is the upper floor's height.
func accessPoint(k PieceKind, m BuilderModel, pt [2]int, z int) BuilderPoint {
	q := builderLocalPoint(k, m.Rotation, pt, 500)
	return BuilderPoint{X: m.At.X + q[0], Y: m.At.Y + q[1], Z: m.At.Z - k.Access.Height + z}
}

// checkAccess runs on a layout: the landings, the guard at the top, the free foot, the free climbing space, the wall behind.
func (c BuilderCatalog) checkAccess(l BuilderLayout) error {
	for _, v := range l.Vertical {
		if !builderIsAccess(v.Kind) {
			continue
		}
		k, m, err := c.accessLinkNorms(l.Models, v)
		if err != nil {
			return accessFail(l, v, err, BuilderPoint{})
		}
		a := k.Access
		foot, top := v.Nodes[0], v.Nodes[1]
		if builderSurfaceAt(l, foot) == "" || builderSurfaceAt(l, top) == "" {
			return builderFail(l, "access-landing", v.ID, "", foot, "both ends must stand on walkable surfaces at the heights of the nodes")
		}
		// the guard at the top: the surface of the upper floor has a rail (or a wall) of at least the rule's height
		for _, s := range l.Surfaces {
			if !s.Walkable || s.Height != top.Z || !s.Rect.Contains(PieceCell{X: top.X / 500, Y: top.Y / 500}) {
				continue
			}
			h := s.BoundaryHeight
			if s.Boundary == "wall" {
				h = max(h, c.WallHeight)
			}
			if h < c.Pieces.AccessRules.GuardMin {
				return builderFail(l, "access-guard", v.ID, s.ID, top, fmt.Sprintf("the upper floor's edge is guarded %d mm (needs %d mm)", h, c.Pieces.AccessRules.GuardMin))
			}
		}
		// the foot: the whole approach is floor at the foot's height and free for a body
		var lo, hi BuilderPoint
		for i, x := range a.Foot[0] {
			for j, y := range a.Foot[1] {
				p := accessPoint(k, m, [2]int{x, y}, 0)
				if i == 0 && j == 0 {
					lo, hi = p, p
				}
				lo.X, lo.Y, hi.X, hi.Y = min(lo.X, p.X), min(lo.Y, p.Y), max(hi.X, p.X), max(hi.Y, p.Y)
			}
		}
		for _, p := range []BuilderPoint{lo, hi, {X: lo.X, Y: hi.Y, Z: lo.Z}, {X: hi.X, Y: lo.Y, Z: lo.Z}, {X: (lo.X + hi.X) / 2, Y: (lo.Y + hi.Y) / 2, Z: lo.Z}} {
			p.Z = foot.Z
			if builderSurfaceAt(l, p) == "" {
				return builderFail(l, "access-foot", v.ID, "", p, "no floor under the ladder's foot approach")
			}
			if !builderBodyFree(l, p, 1, c.BodyHeight, nil) { // the approach is a place to stand: a point, not the disk of a walking body
				return builderFail(l, "access-foot", v.ID, "", p, "the foot approach is obstructed")
			}
		}
		// the climbing space: no solid body in the volume the climber's body takes
		for _, b := range a.Climb {
			p0 := accessPoint(k, m, [2]int{b.Min[0], b.Min[1]}, b.Min[2])
			p1 := accessPoint(k, m, [2]int{b.Max[0], b.Max[1]}, b.Max[2])
			box := BuilderBox{Min: BuilderPoint{min(p0.X, p1.X), min(p0.Y, p1.Y), min(p0.Z, p1.Z)}, Max: BuilderPoint{max(p0.X, p1.X), max(p0.Y, p1.Y), max(p0.Z, p1.Z)}}
			for _, body := range l.Bodies {
				if body.Solid && builderOverlap3(box, body.Box) {
					return builderFail(l, "access-climb", v.ID, body.ID, body.Box.Min, "a solid stands in the climbing space")
				}
			}
		}
		// a ladder hangs on a wall: a solid body stands just behind its wall plane at the foot and at the top
		if a.Kind == "ladder" {
			for _, z := range []int{600, a.Height - 200} {
				p := accessPoint(k, m, [2]int{a.Top[0], 500 - 100}, z) // the wall plane is the footprint's far side (500 mm in the piece frame)
				back := false
				for _, body := range l.Bodies {
					back = back || body.Solid && builderContains3(body.Box, p)
				}
				if !back {
					return builderFail(l, "access-wall", v.ID, "", p, "nothing solid behind the ladder to bolt its brackets to")
				}
			}
		}
	}
	return nil
}
