package levelbuilder

import (
	"fmt"
	"slices"
	"strings"
)

// The system vending machines (torgomat v2) as a block placed by a crowd rule (owner 28.11): wherever many people are
// expected the system has machines, one per so many people, placed after the routes, landings and reserves are fixed
// ("path first, filling second") and never on them. Three mountings, each with its own connector and checks:
//   free     — stands free, access from two sides; power by a visible floor channel that reaches under it
//   wall     — against a wall, one-sided; a visible run along the wall; opens forward; service and queue in front
//   built_in — recessed in a wall block that declares a cavity and a service access; power and data through the hidden cavity
// Every run starts at the block's power input box and reaches the machine piece by piece through real geometry: a conduit on a
// wall face (below the cutaway's stub: the camera may cut any wall near the hero, so neither the box nor a conduit ever
// stands over a cut wall), a flush floor channel, or a hidden piece inside solid wall or the declared cavity. Nothing of it
// ends in the air.

var builderVendFacing = map[int][2]int{0: {1, 0}, 90: {0, 1}, 180: {-1, 0}, 270: {0, -1}}

func builderVendBox(a BuilderPoint, face int, depth, width, from, to, z0, z1 int) BuilderBox {
	f := builderVendFacing[face]
	l := [2]int{-f[1], f[0]}
	p0 := BuilderPoint{a.X + f[0]*from - l[0]*width/2, a.Y + f[1]*from - l[1]*width/2, z0}
	p1 := BuilderPoint{a.X + f[0]*to + l[0]*width/2, a.Y + f[1]*to + l[1]*width/2, z1}
	return BuilderBox{Min: BuilderPoint{min(p0.X, p1.X), min(p0.Y, p1.Y), z0}, Max: BuilderPoint{max(p0.X, p1.X), max(p0.Y, p1.Y), z1}}
}

func builderPeopleMachines(people, perMachine int) int {
	if people <= 0 || perMachine <= 0 {
		return 0
	}
	return (people + perMachine - 1) / perMachine
}

// builderVendLandings are the door, stair and platform landings of the level: no machine and no queue stands on one.
func builderVendLandings(l BuilderLayout) []BuilderBox {
	var out []BuilderBox
	for _, p := range l.Ports {
		if p.Kind == "cable" || p.Kind == "pipe" {
			continue
		}
		half := p.Width / 2
		out = append(out, BuilderBox{Min: BuilderPoint{p.At.X - half - 500, p.At.Y - half - 500, p.At.Z}, Max: BuilderPoint{p.At.X + half + 500, p.At.Y + half + 500, p.At.Z + 2400}})
	}
	return out
}

func (c BuilderCatalog) placeVending(l *BuilderLayout, blocks []builderVendBlock, reserved *[]BuilderBox, seed uint64) error {
	rule := c.Vending
	if rule == nil {
		return nil
	}
	rng := builderStream(seed, "vending")
	walk := map[[3]int]bool{}
	for _, w := range l.Walk {
		walk[[3]int{w.At.X / 500, w.At.Y / 500, w.At.Z}] = true
	}
	landings := builderVendLandings(*l)
	for _, blk := range blocks {
		need := builderPeopleMachines(blk.v.People, rule.PeoplePerMachine)
		if need == 0 {
			continue
		}
		// candidates by mode, in a stable order, then shuffled by the vending stream
		byMode := map[string][]BuilderMount{}
		for _, m := range blk.v.Mounts {
			byMode[m.Mode] = append(byMode[m.Mode], m)
		}
		modes := builderSortedKeys(byMode)
		for _, m := range modes {
			builderShuffle(&rng, byMode[m])
		}
		used := map[string]bool{}
		for i := 0; i < need; i++ {
			placed := false
			var refused []string
			// the modes take turns, so a place that wants several machines shows the different mountings its walls allow
			order := slices.Clone(modes)
			if len(order) > 0 {
				r := i % len(order)
				order = append(order[r:], order[:r]...)
			}
			for _, mode := range order {
				for _, m := range byMode[mode] {
					if used[m.ID] {
						continue
					}
					vend, why := c.tryMount(*l, blk, m, i, *reserved, landings, walk)
					if why != "" {
						refused = append(refused, m.ID+": "+why)
						continue
					}
					used[m.ID] = true
					c.commitVend(l, blk, vend, reserved)
					placed = true
					break
				}
				if placed {
					break
				}
			}
			if !placed {
				return builderFail(*l, "vending", blk.p.ID, "crowd rule", blk.p.At, fmt.Sprintf("%d machines needed for %d people, only %d have a clear mount (%s)", need, blk.v.People, i, strings.Join(refused, "; ")))
			}
		}
	}
	return nil
}

type builderVendBlock struct {
	p BuilderPlacement
	v BuilderVariant
}

func (c BuilderCatalog) tryMount(l BuilderLayout, blk builderVendBlock, m BuilderMount, i int, reserved, landings []BuilderBox, walk map[[3]int]bool) (BuilderVend, string) {
	rule := c.Vending
	at := builderAdd(blk.p.At, builderRot(m.At, blk.p.Rotation))
	face := (m.Facing + blk.p.Rotation) % 360
	box := builderVendBox(at, face, rule.Depth, rule.Width, 0, rule.Depth, at.Z, at.Z+rule.Height)
	queue := builderVendBox(at, face, rule.Depth, rule.Width, rule.Depth, rule.Depth+rule.QueueDepth, at.Z, at.Z+1900)
	v := BuilderVend{ID: fmt.Sprintf("%s.vend.%d", blk.p.ID, i), Block: blk.p.ID, Mount: m.ID, Box: box, Queue: queue, Facing: face, Power: blk.p.ID + "." + m.Power,
		Load: rule.Load, Mode: m.Mode, At: at, Source: blk.p.ID + "." + m.Source, Cavity: "", Access: "", People: blk.v.People}
	for n, piece := range m.Route {
		v.Route = append(v.Route, BuilderRunPiece{ID: fmt.Sprintf("%s.run.%d", v.ID, n), Kind: piece.Kind, Box: builderTransformBox(piece.Box, blk.p.At, blk.p.Rotation)})
	}
	if m.Wall != "" {
		v.Wall = blk.p.ID + "." + m.Wall
	}
	if m.Cavity != "" {
		v.Cavity = blk.p.ID + "." + m.Cavity
	}
	if m.Access != "" {
		v.Access = blk.p.ID + "." + m.Access
	}
	f := builderVendFacing[face]
	lat := [2]int{-f[1], f[0]}
	switch m.Mode {
	case "free", "wall":
		if m.Mode == "free" {
			v.Service = BuilderPoint{at.X - f[0]*250, at.Y - f[1]*250, at.Z}
		} else {
			side := rule.Width/2 + 250
			v.Service = BuilderPoint{at.X + f[0]*(rule.Depth+250) + lat[0]*side, at.Y + f[1]*(rule.Depth+250) + lat[1]*side, at.Z}
		}
	}
	// the machine and its queue stand on walkable floor of their own height
	for _, b := range []BuilderBox{box, queue} {
		for y := b.Min.Y / 500; y < (b.Max.Y+499)/500; y++ {
			for x := b.Min.X / 500; x < (b.Max.X+499)/500; x++ {
				if !walk[[3]int{x, y, at.Z}] && !(m.Mode == "built_in" && b == box) {
					return v, "off walkable floor"
				}
			}
		}
	}
	// nothing solid on the machine's queue, none on its sides (free: both sides and the back), no route, landing or reserve
	solidClear := func(b BuilderBox, allowed ...string) bool {
		for _, body := range l.Bodies {
			if !body.Solid || slices.Contains(allowed, body.ID) {
				continue
			}
			if builderOverlap3(b, body.Box) {
				return false
			}
		}
		return true
	}
	allowed := []string{v.Wall}
	if !solidClear(queue) {
		return v, "queue blocked by a solid"
	}
	if m.Mode == "built_in" {
		// the cavity is the wall block's own void; the machine sits in it, so the wall pieces around it are not in the way
		allowed = nil
	} else if !solidClear(box, allowed...) {
		return v, "machine blocked by a solid"
	}
	for _, r := range append(slices.Clone(reserved), landings...) {
		if builderOverlap3(box, r) || builderOverlap3(queue, r) {
			return v, "on a route / landing / reserve"
		}
	}
	if m.Mode == "free" {
		for _, side := range []int{1, -1} {
			zone := builderVendBox(builderAdd(at, BuilderPoint{X: lat[0] * side * (rule.Width/2 + rule.ServiceWidth/2), Y: lat[1] * side * (rule.Width/2 + rule.ServiceWidth/2)}), face, rule.Depth, rule.ServiceWidth, 0, rule.Depth, at.Z, at.Z+rule.Height)
			if !solidClear(zone) {
				return v, "side not clear"
			}
		}
		back := builderVendBox(at, face, rule.Depth, rule.Width, -rule.ServiceWidth, 0, at.Z, at.Z+rule.Height)
		if !solidClear(back) {
			return v, "back not clear"
		}
	}
	if m.Mode != "built_in" {
		sv := BuilderBox{Min: BuilderPoint{v.Service.X - 250, v.Service.Y - 250, at.Z}, Max: BuilderPoint{v.Service.X + 250, v.Service.Y + 250, at.Z + 1900}}
		if !walk[[3]int{v.Service.X / 500, v.Service.Y / 500, at.Z}] || !solidClear(sv) || builderOverlap3(sv, queue) {
			return v, "service approach not clear"
		}
		for _, r := range reserved {
			if builderOverlap3(sv, r) {
				return v, "service approach on a route or reserve"
			}
		}
	}
	return v, ""
}

func (c BuilderCatalog) commitVend(l *BuilderLayout, blk builderVendBlock, v BuilderVend, reserved *[]BuilderBox) {
	var mount BuilderMount
	for _, m := range blk.v.Mounts {
		if m.ID == v.Mount {
			mount = m
		}
	}
	l.Bodies = append(l.Bodies, BuilderBody{ID: v.ID, Block: blk.p.ID, Kind: "vending", Box: v.Box, Solid: true, Support: v.Wall, Material: "steel"})
	// the real torgomat v2 module (one module of its block, ready kit element), its front toward the facing: the model's
	// front looks along plan +Y at rotation 0, so a machine facing f is turned by f - 90
	if _, ok := c.Asset("ready.torgomat"); ok {
		at := v.At
		if mount.Mode != "free" {
			// the module's back plate stands 30 mm off the wall: its face never lies in the wall's plane
			at = builderAdd(at, BuilderPoint{[4]int{30, 0, -30, 0}[(v.Facing/90)%4], [4]int{0, 30, 0, -30}[(v.Facing/90)%4], 0})
		}
		l.Models = append(l.Models, BuilderModel{ID: v.ID + ".model", Block: blk.p.ID, Asset: "ready.torgomat", At: at, Rotation: (v.Facing + 270) % 360, Support: builderSurfaceAt(*l, v.At)})
	}
	l.Reserves = append(l.Reserves, BuilderBody{ID: v.ID + ".queue", Block: blk.p.ID, Kind: "queue", Box: v.Queue})
	for _, piece := range v.Route {
		l.Bodies = append(l.Bodies, BuilderBody{ID: piece.ID, Block: blk.p.ID, Kind: builderRunBodyKind(piece.Kind), Box: piece.Box, Solid: false, Material: "steel"})
	}
	if v.Mode != "built_in" {
		// the service door is in the cabinet's side at working height; the approach is the floor beside it
		f := builderVendFacing[v.Facing]
		face := BuilderPoint{(v.Box.Min.X + v.Box.Max.X) / 2, (v.Box.Min.Y + v.Box.Max.Y) / 2, v.Box.Min.Z + 1200}
		if v.Mode == "free" {
			face = BuilderPoint{face.X - f[0]*(c.Vending.Depth/2+80), face.Y - f[1]*(c.Vending.Depth/2+80), face.Z} // the back, a hand's breadth off the plate
		} else {
			face = BuilderPoint{face.X + f[0]*(c.Vending.Depth/2+80), face.Y + f[1]*(c.Vending.Depth/2+80), face.Z} // the front, a hand's breadth off the glass
		}
		l.Uses = append(l.Uses, BuilderUse{ID: v.ID + ".service", Block: blk.p.ID, Role: "vending_service", At: face, Approach: v.Service, NameKey: "ui.builder.vending_service"})
	}
	for i := range l.Ports {
		if l.Ports[i].ID == v.Power {
			l.Ports[i].Load += v.Load
		}
	}
	l.Vending = append(l.Vending, v)
	*reserved = append(*reserved, v.Box, v.Queue)
}

// checkVending is the check of every placed machine on the real geometry: the crowd rule's count, the wall or structure it
// is fixed to, free queue space, a service approach, power by the declared run, the route and the landings kept clear, the
// front toward the walk flow, and per mounting its own rule.
func (c BuilderCatalog) checkVending(l BuilderLayout, n builderNav, reach []int) error {
	rule := c.Vending
	if rule == nil {
		if len(l.Vending) > 0 {
			return builderFail(l, "vending", l.Level, "", BuilderPoint{}, "machines without a crowd rule")
		}
		return nil
	}
	bodies := map[string]BuilderBody{}
	for _, b := range l.Bodies {
		bodies[b.ID] = b
	}
	uses := map[string]BuilderUse{}
	for _, u := range l.Uses {
		uses[u.ID] = u
	}
	// 1. the count follows the people of each place
	for _, blk := range l.Blocks {
		k, _ := c.Kind(blk.Kind)
		v, _ := k.Variant(blk.Variant)
		if want, got := builderPeopleMachines(v.People, rule.PeoplePerMachine), builderCountVend(l, blk.ID); got < want {
			return builderFail(l, "vending", blk.ID, "crowd rule", blk.At, fmt.Sprintf("%d machines for %d people, %d placed", want, v.People, got))
		}
	}
	// the routes and landings the machines must keep free, without the machines' own reservations
	own := BuilderLayout{Surfaces: l.Surfaces, Vertical: l.Vertical}
	for _, u := range l.Uses {
		if !strings.Contains(u.ID, ".vend.") {
			own.Uses = append(own.Uses, u)
		}
	}
	for _, r := range l.Reserves {
		if r.Kind != "queue" {
			own.Reserves = append(own.Reserves, r)
		}
	}
	routes := builderReservations(own, c.CartLane())
	landings := builderVendLandings(l)
	for _, v := range l.Vending {
		body, ok := bodies[v.ID]
		if !ok || !body.Solid || body.Box != v.Box {
			return builderFail(l, "vending", v.ID, "", v.Box.Min, "the machine has no matching solid body")
		}
		for _, r := range append(slices.Clone(routes), landings...) {
			if builderOverlap3(v.Box, r) || builderOverlap3(v.Queue, r) {
				return builderFail(l, "vending-route", v.ID, "route or landing", v.Box.Min, "the machine or its queue stands on a route or a door landing")
			}
		}
		// free queue space in front: nothing solid, walkable and reachable
		for _, b := range l.Bodies {
			if b.Solid && b.ID != v.ID && builderOverlap3(v.Queue, b.Box) {
				return builderFail(l, "vending-queue", v.ID, b.ID, v.Queue.Min, "the queue space in front is not free")
			}
		}
		qi, ok := n.nearest(BuilderPoint{(v.Queue.Min.X + v.Queue.Max.X) / 2, (v.Queue.Min.Y + v.Queue.Max.Y) / 2, v.Box.Min.Z})
		if !ok || reach[qi] < 0 {
			return builderFail(l, "vending-queue", v.ID, "reach", v.Queue.Min, "the queue space cannot be reached")
		}
		// power: the block's port exists, and the run goes from the block's input box to the machine without a break
		port, ok := builderPort(l, v.Power)
		if !ok || port.Kind != "cable" {
			return builderFail(l, "vending-power", v.ID, v.Power, v.Box.Min, "no power connector for the machine")
		}
		if len(v.Route) == 0 {
			return builderFail(l, "vending-power", v.ID, v.Source, v.Box.Min, "no power run")
		}
		// fixed: to the wall or structure behind it (the run is followed after the mounting is known)
		touches := func(a, b BuilderBox, tol int) bool {
			return a.Min.X <= b.Max.X+tol && b.Min.X <= a.Max.X+tol && a.Min.Y <= b.Max.Y+tol && b.Min.Y <= a.Max.Y+tol && a.Min.Z <= b.Max.Z+tol && b.Min.Z <= a.Max.Z+tol
		}
		switch v.Mode {
		case "free":
			// two-sided access: clear sides and back, a visible run, service from the back
			if v.Wall != "" {
				return builderFail(l, "vending-mount", v.ID, v.Wall, v.Box.Min, "a free-standing machine is not fixed to a wall")
			}
			if last := v.Route[len(v.Route)-1]; last.Kind != "floor_channel" {
				return builderFail(l, "vending-power", v.ID, last.ID, v.Box.Min, "a free-standing machine is fed by a visible floor channel that reaches under it")
			}
			if !c.vendAccessReachable(l, n, reach, v) {
				return builderFail(l, "vending-service", v.ID, "service", v.Service, "no service approach behind the machine")
			}
			if !c.vendSidesClear(l, v) {
				return builderFail(l, "vending-clearance", v.ID, "", v.Box.Min, "a side or the back of a free-standing machine is not clear")
			}
		case "wall":
			wall, ok := bodies[v.Wall]
			if !ok || !wall.Solid || !touches(wall.Box, v.Box, 50) || wall.Box.Max.Z < v.Box.Max.Z {
				return builderFail(l, "vending-mount", v.ID, v.Wall, v.Box.Min, "the machine is not fixed to a solid wall behind it")
			}
			if last := v.Route[len(v.Route)-1]; last.Kind != "wall_run" {
				return builderFail(l, "vending-power", v.ID, last.ID, v.Box.Min, "a wall machine is fed by a visible run along the wall")
			}
			if !c.vendAccessReachable(l, n, reach, v) {
				return builderFail(l, "vending-service", v.ID, "service", v.Service, "no service approach in front")
			}
		case "built_in":
			cav, ok := bodies[v.Cavity]
			wall, ok2 := bodies[v.Wall]
			if !ok || cav.Kind != "cavity" || !ok2 || !wall.Solid || !touches(wall.Box, v.Box, 50) {
				return builderFail(l, "vending-mount", v.ID, v.Cavity, v.Box.Min, "built in only where the wall block declares a cavity in solid wall")
			}
			// the machine sits in the declared cavity: inside it sideways and in height, its back at the cavity back, at most
			// 300 mm proud of the cavity's open face
			f := builderVendFacing[v.Facing]
			t := func(p BuilderPoint) int { return p.X*f[0] + p.Y*f[1] }
			lat := func(p BuilderPoint) int { return -p.X*f[1] + p.Y*f[0] }
			tMax := func(b BuilderBox) int { return max(t(b.Min), t(b.Max)) }
			tMin := func(b BuilderBox) int { return min(t(b.Min), t(b.Max)) }
			lMax := func(b BuilderBox) int {
				return max(lat(b.Min), lat(BuilderPoint{b.Max.X, b.Min.Y, 0}), lat(BuilderPoint{b.Min.X, b.Max.Y, 0}), lat(b.Max))
			}
			lMin := func(b BuilderBox) int {
				return min(lat(b.Min), lat(BuilderPoint{b.Max.X, b.Min.Y, 0}), lat(BuilderPoint{b.Min.X, b.Max.Y, 0}), lat(b.Max))
			}
			if tMax(v.Box)-tMax(cav.Box) > 300 || tMin(v.Box) < tMin(cav.Box)-50 || lMin(v.Box) < lMin(cav.Box)-50 || lMax(v.Box) > lMax(cav.Box)+50 || cav.Box.Max.Z < v.Box.Max.Z {
				return builderFail(l, "vending-mount", v.ID, v.Cavity, v.Box.Min, "the machine does not sit inside the declared cavity")
			}
			if last := v.Route[len(v.Route)-1]; last.Kind != "hidden" || !builderOverlap3(last.Box, cav.Box) {
				return builderFail(l, "vending-power", v.ID, last.ID, v.Box.Min, "power and data reach a built-in machine through the hidden cavity")
			}
			// service access: a removable panel of the wall block, or a use behind it, reachable from the walking floor
			if panel, isBody := bodies[v.Access]; isBody && panel.Kind == "service_panel" {
				u, found := uses[v.Access+".use"]
				i, near := n.nearest(u.Approach)
				if !found || !near || reach[i] < 0 || !touches(panel.Box, cav.Box, 50) {
					return builderFail(l, "vending-service", v.ID, v.Access, v.Box.Min, "the service panel is not reachable or not on the cavity")
				}
			} else if u, isUse := uses[v.Access]; isUse && u.Role == "service_back" {
				i, near := n.nearest(u.Approach)
				if !near || reach[i] < 0 {
					return builderFail(l, "vending-service", v.ID, v.Access, v.Box.Min, "the corridor behind is not reachable")
				}
			} else {
				return builderFail(l, "vending-service", v.ID, v.Access, v.Box.Min, "a built-in machine needs a declared service access (panel or corridor)")
			}
			// the wall's opening fits the machine: no taller than it, and across its width only the machine and the
			// service panel (no empty frame above it, no slot beside it)
			if cav.Box.Max.Z > v.Box.Max.Z+20 {
				return builderFail(l, "vending-mount", v.ID, v.Cavity, v.Box.Min, fmt.Sprintf("the wall opening is %d mm taller than the machine: an empty frame above it", cav.Box.Max.Z-v.Box.Max.Z))
			}
			closed := []BuilderBox{v.Box}
			if panel, isBody := bodies[v.Access]; isBody && panel.Kind == "service_panel" {
				if panel.Box.Max.Z < cav.Box.Max.Z-20 {
					return builderFail(l, "vending-mount", v.ID, v.Access, panel.Box.Min, "the service panel does not reach the top of the wall opening")
				}
				closed = append(closed, panel.Box)
			}
			if !builderPlanWithin(BuilderBox{Min: BuilderPoint{lMin(cav.Box), 0, 0}, Max: BuilderPoint{lMax(cav.Box), 1, 0}}, builderLateral(closed, lat, 20)) {
				return builderFail(l, "vending-mount", v.ID, v.Cavity, v.Box.Min, "the wall opening is wider than the machine and its service panel: an open slot beside it")
			}
		default:
			return builderFail(l, "vending-mount", v.ID, v.Mode, v.Box.Min, "unknown mounting")
		}
		if err := c.checkVendRun(l, bodies, v); err != nil {
			return err
		}
		// the front looks toward the walk flow: toward the middle of the surface it stands on
		for _, s := range l.Surfaces {
			if !s.Walkable || s.Height != v.Box.Min.Z || !s.Rect.Contains(PieceCell{X: v.Box.Min.X / 500, Y: v.Box.Min.Y / 500}) {
				continue
			}
			mx, my := (s.Rect.X+s.Rect.W/2)*500, (s.Rect.Y+s.Rect.H/2)*500
			f := builderVendFacing[v.Facing]
			cx, cy := (v.Box.Min.X+v.Box.Max.X)/2, (v.Box.Min.Y+v.Box.Max.Y)/2
			if (mx-cx)*f[0]+(my-cy)*f[1] <= 0 {
				return builderFail(l, "vending-flow", v.ID, s.ID, v.Box.Min, "the front looks away from the walk flow")
			}
			break
		}
	}
	return nil
}

func builderCountVend(l BuilderLayout, block string) int {
	n := 0
	for _, v := range l.Vending {
		if v.Block == block {
			n++
		}
	}
	return n
}

func (c BuilderCatalog) vendAccessReachable(l BuilderLayout, n builderNav, reach []int, v BuilderVend) bool {
	u, ok := builderUseByID(l, v.ID+".service")
	if !ok {
		return false
	}
	i, near := n.nearest(u.Approach)
	return near && reach[i] >= 0
}

func (c BuilderCatalog) vendSidesClear(l BuilderLayout, v BuilderVend) bool {
	rule := c.Vending
	f := builderVendFacing[v.Facing]
	lat := [2]int{-f[1], f[0]}
	cx, cy := (v.Box.Min.X+v.Box.Max.X)/2, (v.Box.Min.Y+v.Box.Max.Y)/2
	at := BuilderPoint{cx - f[0]*rule.Depth/2, cy - f[1]*rule.Depth/2, v.Box.Min.Z}
	for _, side := range []int{1, -1} {
		off := rule.Width/2 + rule.ServiceWidth/2
		zone := builderVendBox(BuilderPoint{at.X + lat[0]*side*off, at.Y + lat[1]*side*off, at.Z}, v.Facing, rule.Depth, rule.ServiceWidth, 0, rule.Depth, at.Z, at.Z+rule.Height)
		for _, b := range l.Bodies {
			if b.Solid && builderOverlap3(zone, b.Box) {
				return false
			}
		}
	}
	return true
}

func builderUseByID(l BuilderLayout, id string) (BuilderUse, bool) {
	for _, u := range l.Uses {
		if u.ID == id {
			return u, true
		}
	}
	return BuilderUse{}, false
}

// builderRunBodyKind is the kind of body that draws a run piece: a conduit is drawn, a hidden piece is not.
func builderRunBodyKind(kind string) string {
	if kind == "hidden" {
		return "cavity_run"
	}
	return "conduit"
}

// builderLateral turns boxes into their extents across a machine's front (lat), grown by tol, as plan boxes of height 1.
func builderLateral(boxes []BuilderBox, lat func(BuilderPoint) int, tol int) []BuilderBox {
	var out []BuilderBox
	for _, b := range boxes {
		a, z := lat(b.Min), lat(BuilderPoint{b.Max.X, b.Min.Y, 0})
		c, d := lat(BuilderPoint{b.Min.X, b.Max.Y, 0}), lat(b.Max)
		lo, hi := min(a, z, c, d), max(a, z, c, d)
		out = append(out, BuilderBox{Min: BuilderPoint{lo - tol, 0, 0}, Max: BuilderPoint{hi + tol, 1, 0}})
	}
	return out
}

// checkVendRun: the machine's power run starts at the block's input box and reaches the machine piece by piece through real
// geometry, each piece touching the next; a wall run lies on a wall face along its whole length (and, on a wall the camera
// cuts away, below the cut's stub), a floor channel lies flush on the walkable floor, a hidden piece lies inside solid wall
// or the declared cavity. The pieces are drawn (or hidden) exactly as declared.
func (c BuilderCatalog) checkVendRun(l BuilderLayout, bodies map[string]BuilderBody, v BuilderVend) error {
	src, ok := bodies[v.Source]
	if !ok || src.Kind != "power_input" || !src.Solid {
		return builderFail(l, "vending-power", v.ID, v.Source, v.Box.Min, "the run has no declared source: the block's power input box")
	}
	if src.Box.Max.Z > v.Box.Min.Z+c.CutawayStub {
		return builderFail(l, "vending-power", v.ID, v.Source, src.Box.Min, "the input box rises above the stub the camera cuts its wall to: it would stand over the cut wall")
	}
	if len(v.Route) == 0 {
		return builderFail(l, "vending-power", v.ID, v.Source, v.Box.Min, "no power run")
	}
	gap := func(a, b BuilderBox) int {
		d := 0
		for _, p := range [][2]int{{a.Min.X - b.Max.X, b.Min.X - a.Max.X}, {a.Min.Y - b.Max.Y, b.Min.Y - a.Max.Y}, {a.Min.Z - b.Max.Z, b.Min.Z - a.Max.Z}} {
			d = max(d, p[0], p[1])
		}
		return d
	}
	var walls, inside []BuilderBox
	for _, b := range l.Bodies {
		if b.Solid && (b.Kind == "wall" || b.Kind == "service_panel") {
			walls = append(walls, b.Box)
		}
	}
	inside = append(inside, walls...)
	if cav, ok := bodies[v.Cavity]; ok && cav.Kind == "cavity" {
		inside = append(inside, cav.Box)
	}
	prev, prevID, tol := src.Box, v.Source, 50
	for _, p := range v.Route {
		b, drawn := bodies[p.ID]
		if !drawn || b.Box != p.Box || b.Kind != builderRunBodyKind(p.Kind) {
			return builderFail(l, "vending-power", v.ID, p.ID, p.Box.Min, "a run piece is not drawn as declared")
		}
		if d := gap(prev, p.Box); d > tol {
			return builderFail(l, "vending-power", prevID, p.ID, p.Box.Min, fmt.Sprintf("the run breaks: %d mm between two of its pieces", d))
		}
		switch p.Kind {
		case "wall_run":
			if err := c.checkWallRun(l, walls, v, p); err != nil {
				return err
			}
		case "floor_channel":
			var floor []BuilderBox
			for _, s := range l.Surfaces {
				if s.Walkable && s.Height == p.Box.Min.Z {
					floor = append(floor, BuilderBox{Min: BuilderPoint{s.Rect.X * 500, s.Rect.Y * 500, 0}, Max: BuilderPoint{(s.Rect.X + s.Rect.W) * 500, (s.Rect.Y + s.Rect.H) * 500, 0}})
				}
			}
			if len(floor) == 0 || p.Box.Max.Z-p.Box.Min.Z > 25 || !builderPlanWithin(p.Box, floor) {
				return builderFail(l, "vending-power", v.ID, p.ID, p.Box.Min, "a floor channel lies flush (at most 25 mm) on the walkable floor along its whole length")
			}
		case "hidden":
			if !builderBoxWithin3(p.Box, inside) {
				return builderFail(l, "vending-power", v.ID, p.ID, p.Box.Min, "a hidden piece of the run lies outside solid wall and the declared cavity")
			}
		default:
			return builderFail(l, "vending-power", v.ID, p.ID, p.Box.Min, "unknown run piece "+p.Kind)
		}
		prev, prevID, tol = p.Box, p.ID, 1
	}
	if d := gap(prev, v.Box); d > 50 {
		return builderFail(l, "vending-power", prevID, v.ID, prev.Min, fmt.Sprintf("the run ends %d mm short of the machine", d))
	}
	return nil
}

// checkWallRun: a conduit lies on a wall face along its whole length: the walls it lies against (within 10 mm across the
// wall) cover its whole extent along the wall and in height. Every wall near the hero is cut by the camera to the stub above
// his floor (a long north or west wall too, when its far end reaches toward the camera), so a conduit stays below the stub
// over the machine's floor, or it would hang in the air above the cut wall. A riser square in plan is tried on either axis.
func (c BuilderCatalog) checkWallRun(l BuilderLayout, walls []BuilderBox, v BuilderVend, p BuilderRunPiece) error {
	get := func(q BuilderPoint, axis int) int { return [3]int{q.X, q.Y, q.Z}[axis] }
	on := false
	for thin := 0; thin < 2 && !on; thin++ { // the axis across the wall
		var cover []BuilderBox
		along := 1 - thin
		for _, w := range walls {
			grown := w
			if thin == 0 {
				grown.Min.X, grown.Max.X = w.Min.X-10, w.Max.X+10
			} else {
				grown.Min.Y, grown.Max.Y = w.Min.Y-10, w.Max.Y+10
			}
			if builderOverlap3(grown, p.Box) {
				// the wall's (along, z) face as a plan box
				cover = append(cover, BuilderBox{Min: BuilderPoint{get(w.Min, along), w.Min.Z, 0}, Max: BuilderPoint{get(w.Max, along), w.Max.Z, 0}})
			}
		}
		face := BuilderBox{Min: BuilderPoint{get(p.Box.Min, along), p.Box.Min.Z, 0}, Max: BuilderPoint{get(p.Box.Max, along), p.Box.Max.Z, 0}}
		on = len(cover) > 0 && builderPlanWithin(face, cover)
	}
	if !on {
		return builderFail(l, "vending-power", v.ID, p.ID, p.Box.Min, "a wall run leaves its wall: part of it hangs in the air")
	}
	if top := v.Box.Min.Z + c.CutawayStub; p.Box.Max.Z > top {
		return builderFail(l, "vending-power", v.ID, p.ID, p.Box.Min, fmt.Sprintf("a wall run rises to %d mm, above the %d mm the camera cuts the walls to: it would hang over the cut wall", p.Box.Max.Z-v.Box.Min.Z, c.CutawayStub))
	}
	return nil
}

// builderBoxWithin3: the box lies within the union of the boxes (each grown by 1 mm), tested on the grid of all their sides.
func builderBoxWithin3(a BuilderBox, boxes []BuilderBox) bool {
	lo, hi := [3]int{a.Min.X, a.Min.Y, a.Min.Z}, [3]int{a.Max.X, a.Max.Y, a.Max.Z}
	var cuts [3][]int
	for i := range cuts {
		cuts[i] = []int{lo[i], hi[i]}
		for _, b := range boxes {
			for _, v := range []int{[3]int{b.Min.X, b.Min.Y, b.Min.Z}[i] - 1, [3]int{b.Max.X, b.Max.Y, b.Max.Z}[i] + 1} {
				if v > lo[i] && v < hi[i] {
					cuts[i] = append(cuts[i], v)
				}
			}
		}
		slices.Sort(cuts[i])
		cuts[i] = slices.Compact(cuts[i])
	}
	for i := 1; i < len(cuts[0]); i++ {
		for j := 1; j < len(cuts[1]); j++ {
			for k := 1; k < len(cuts[2]); k++ {
				x2, y2, z2 := cuts[0][i-1]+cuts[0][i], cuts[1][j-1]+cuts[1][j], cuts[2][k-1]+cuts[2][k]
				covered := false
				for _, b := range boxes {
					covered = covered || 2*(b.Min.X-1) <= x2 && x2 <= 2*(b.Max.X+1) && 2*(b.Min.Y-1) <= y2 && y2 <= 2*(b.Max.Y+1) && 2*(b.Min.Z-1) <= z2 && z2 <= 2*(b.Max.Z+1)
				}
				if !covered {
					return false
				}
			}
		}
	}
	return true
}
