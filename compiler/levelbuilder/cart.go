package levelbuilder

import (
	"fmt"
	"slices"
	"strings"
)

// The cart check (a cart of CartWidth plus a clearance on each side must be able to go from the entry to the exit, with
// every door open): a route is planned on the navigation without stairs (a cart does not climb them), then the cart's
// footprint is swept along it every 100 mm, with a lateral shift of up to 300 mm allowed between steps, against the
// server's solid volumes and the actual triangles the picture draws, and with real floor under it (the same machinery as
// the floor check). A lane a person fits through but a cart does not is refused.

const (
	builderCartClearance = 100 // mm on each side of the cart
	builderCartStep      = 100 // mm between sweep positions
	builderCartShiftMax  = 8   // lateral shifts of 100 mm each way (the route is planned on cells; the cart may stand off it)
)

func (c BuilderCatalog) checkCart(l BuilderLayout, g builderGeometry) error {
	entry, ok := builderUse(l, "entry")
	exit, ok2 := builderUse(l, "exit")
	if !ok || !ok2 {
		return nil
	}
	// the cart goes to the exit block's door (its connector with the hall): the silver pad behind it is for people
	goalAt := exit.Approach
	for _, p := range l.Ports {
		if p.Kind != "cable" && p.Kind != "pipe" && strings.HasPrefix(p.ID, exit.Block+".") {
			goalAt = p.At
			break
		}
	}
	half := (c.CartWidth + 2*builderCartClearance) / 2
	// the route is planned on the ordinary navigation (cells of 500 mm); the sweep below is what proves the real width
	n := c.navigation(l, nil)
	deny := map[int]bool{}
	for _, v := range l.Vertical {
		if v.Kind != "stair" && !builderIsAccess(v.Kind) { // a cart takes neither a stair nor a ladder
			continue
		}
		for _, p := range v.Nodes {
			for _, d := range []BuilderPoint{{}, {X: 250}, {X: -250}, {Y: 250}, {Y: -250}} {
				if i, ok := n.nearest(builderAdd(p, d)); ok {
					deny[i] = true
				}
			}
		}
	}
	from, ok1 := n.nearest(entry.Approach)
	to, ok3 := n.nearest(goalAt)
	if !ok1 || !ok3 || deny[from] || deny[to] {
		return builderFail(l, "cart-route", entry.ID, exit.ID, exit.Approach, "the entry or the exit has no floor a cart can use")
	}
	// the route keeps to the middle of the lanes: a cell next to an obstacle (fewer than four open neighbours) costs more
	cost := func(from, to int) int {
		return builderDistance(n.Points[from], n.Points[to]) + 1500*(4-min(4, len(n.Neighbors[to])))
	}
	best := make([]int, len(n.Points))
	parent := make([]int, len(n.Points))
	for i := range best {
		best[i], parent[i] = -1, -1
	}
	best[from] = 0
	open := []int{from}
	for len(open) > 0 {
		pick := 0
		for i, p := range open {
			if best[p] < best[open[pick]] {
				pick = i
			}
		}
		at := open[pick]
		open = append(open[:pick], open[pick+1:]...)
		for _, nb := range n.Neighbors[at] {
			if deny[nb] {
				continue
			}
			if w := best[at] + cost(at, nb); best[nb] < 0 || w < best[nb] {
				if best[nb] < 0 {
					open = append(open, nb)
				}
				best[nb], parent[nb] = w, at
				if !slices.Contains(open, nb) {
					open = append(open, nb)
				}
			}
		}
	}
	if best[to] < 0 {
		// name the places the cart still reaches
		far, farAt := -1, BuilderPoint{}
		reached := map[string]bool{}
		for i, v := range best {
			if v > far {
				far, farAt = v, n.Points[i]
			}
			if v >= 0 {
				reached[strings.SplitN(builderSurfaceAt(l, n.Points[i]), ".", 2)[0]] = true
			}
		}
		return builderFail(l, "cart-route", entry.ID, exit.ID, farAt, fmt.Sprintf("no route from the entry to the exit without stairs: a cart cannot go (reached blocks %v)", builderSortedKeys(reached)))
	}
	route := []int{to}
	for at := to; at != from; at = parent[at] {
		route = append(route, parent[at])
	}
	for i, j := 0, len(route)-1; i < j; i, j = i+1, j-1 {
		route[i], route[j] = route[j], route[i]
	}
	// The cart's positions are a lattice of 100 mm over the corridor within 800 mm of the planned cell route (plus the lift's
	// two heights): a position is free when the footprint (cart + clearance) touches no solid volume and no drawn triangle
	// and has real floor under it; the cart is swept from one free position to the next (100 mm steps, any direction),
	// so it may stand off the planned line, turn and pass the lane's real width.
	type spot struct{ x, y, level int }
	level := func(z int) int { return (z + 25) / 50 }
	var corridor []BuilderPoint
	seen := map[spot]bool{}
	addPoint := func(p BuilderPoint) {
		for dy := -8; dy <= 8; dy++ {
			for dx := -8; dx <= 8; dx++ {
				q := BuilderPoint{(p.X/100+dx)*100 + 50, (p.Y/100+dy)*100 + 50, p.Z}
				k := spot{q.X, q.Y, level(q.Z)}
				if !seen[k] {
					seen[k] = true
					corridor = append(corridor, q)
				}
			}
		}
	}
	for i := 0; i < len(route); i++ {
		a := n.Points[route[i]]
		if i == len(route)-1 {
			addPoint(a)
			break
		}
		b := n.Points[route[i+1]]
		steps := max(1, max(builderAbs(b.X-a.X), builderAbs(b.Y-a.Y))/builderCartStep)
		for s := 0; s <= steps; s++ {
			addPoint(BuilderPoint{a.X + (b.X-a.X)*s/steps, a.Y + (b.Y-a.Y)*s/steps, a.Z + (b.Z-a.Z)*s/steps})
		}
	}
	solids := make([]BuilderBox, 0, len(l.Bodies))
	for _, b := range l.Bodies {
		if b.Solid && b.State == "" && b.Kind != "floor" && b.Kind != "foundation" { // a barrier's closed body is not there: doors are open
			solids = append(solids, b.Box)
		}
	}
	why := ""
	leaf := map[string]bool{} // a door's or gate's leaf is drawn but open when the cart comes
	for _, b := range l.Bodies {
		if b.State != "" {
			leaf[b.ID] = true
		}
	}
	clear := func(p BuilderPoint) bool {
		foot := BuilderBox{Min: BuilderPoint{p.X - half, p.Y - half, p.Z + builderCoreBottom}, Max: BuilderPoint{p.X + half, p.Y + half, p.Z + 1500}}
		for _, s := range solids {
			if builderOverlap3(foot, s) {
				why = fmt.Sprintf("solid %v..%v", s.Min, s.Max)
				return false
			}
		}
		// the actual triangles of the picture: rails, posts, crates, walls drawn by the models
		lo, hi := builderFloorDiv(foot.Min.X, 500), builderFloorDiv(foot.Max.X, 500)
		for y := builderFloorDiv(foot.Min.Y, 500); y <= builderFloorDiv(foot.Max.Y, 500); y++ {
			for x := lo; x <= hi; x++ {
				for _, i := range g.Cells[[2]int{x, y}] {
					t := g.Tri[i]
					if t.Opaque && !leaf[t.ID] && !strings.Contains(t.ID, "gate/") && builderTriangleBox(t.P, foot) { // a ready gate: its open state is the kit's own (leaves rise; its pillars are still checked as solid volumes)
						why = "triangle " + t.ID
						return false
					}
				}
			}
		}
		// real floor under the footprint (centre and corners), at the cart's height
		for _, o := range []BuilderPoint{{}, {X: half - 50, Y: half - 50}, {X: -(half - 50), Y: half - 50}, {X: half - 50, Y: -(half - 50)}, {X: -(half - 50), Y: -(half - 50)}} {
			q := BuilderPoint{p.X + o.X, p.Y + o.Y, p.Z}
			if _, _, yes := g.floor(q, 150); !yes && !builderGratingSupport(g, q, 60) {
				why = fmt.Sprintf("no floor at %v", q)
				return false
			}
		}
		return true
	}
	free := map[spot]bool{}
	where := map[spot]BuilderPoint{}
	for _, q := range corridor {
		k := spot{q.X, q.Y, level(q.Z)}
		where[k] = q
		if clear(q) {
			free[k] = true
		}
	}
	nearestFree := func(p BuilderPoint) (spot, bool) {
		best, bd := spot{}, 1<<30
		for k := range free {
			q := where[k]
			if d := builderAbs(q.X-p.X) + builderAbs(q.Y-p.Y) + 4*builderAbs(q.Z-p.Z); d < bd {
				best, bd = k, d
			}
		}
		return best, bd < 1200
	}
	start, okStart := nearestFree(entry.Approach)
	goal, okGoal := nearestFree(goalAt)
	if !okStart || !okGoal {
		return builderFail(l, "cart-route", entry.ID, exit.ID, entry.Approach, "a cart does not fit at the entry or the exit: no free position for its footprint there")
	}
	reached := map[spot]bool{start: true}
	queue := []spot{start}
	for head := 0; head < len(queue); head++ {
		at := queue[head]
		for _, step := range []spot{{100, 0, 0}, {-100, 0, 0}, {0, 100, 0}, {0, -100, 0}} {
			for _, dz := range []int{0, -1, 1} {
				to := spot{at.x + step.x, at.y + step.y, at.level + dz}
				if free[to] && !reached[to] {
					reached[to] = true
					queue = append(queue, to)
				}
			}
		}
		// a lift carries the cart between two heights at the same place
		for k := range free {
			if k.x == at.x && k.y == at.y && k != at && !reached[k] && builderAbs(k.level-at.level) > 3 {
				reached[k] = true
				queue = append(queue, k)
			}
		}
	}
	if !reached[goal] {
		far, farAt := -1, BuilderPoint{}
		for k := range reached {
			if d := builderAbs(where[k].X-entry.Approach.X) + builderAbs(where[k].Y-entry.Approach.Y); d > far {
				far, farAt = d, where[k]
			}
		}
		var around []string
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 3; dx++ {
				q := BuilderPoint{(farAt.X/100+dx*4)*100 + 50, (farAt.Y/100+dy*4)*100 + 50, farAt.Z}
				if !clear(q) {
					around = append(around, fmt.Sprintf("%d,%d:%s", q.X, q.Y, why))
				}
			}
		}
		return builderFail(l, "cart-route", entry.ID, exit.ID, farAt, fmt.Sprintf("%v ", around)+"a cart of the place's width (with clearance) does not pass: the free positions of its footprint along the route do not connect the entry to the exit (the farthest it gets is here)")
	}
	return nil
}

// CartLane is the width the carts' lanes are kept free to: the cart and its clearance on each side.
func (c BuilderCatalog) CartLane() int { return c.CartWidth + 2*builderCartClearance }
