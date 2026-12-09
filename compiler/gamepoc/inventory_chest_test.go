package gamepoc

import (
	"strings"
	"testing"

	"cuelang.org/go/cue/cuecontext"
	inv "github.com/strogmv/ang/compiler/inventory/runtime"
)

const chestPolicyCUE = `chest: {
	take_ap: 0, put_ap: 0
	open_for: {own: true, unowned: true, foreign: false}
	take_all: {on_misfit: "skip"}
	containers: bag: {
		level: "level.t", at: {X: 3, Y: 4}, name: "ui.chest.bag.name", owner: "char.hero", locked: true, key_item: "item.key"
		capacity: {volume_ml: 5000, stacks: 4}
		contents: [{item: "item.a", qty: 2, condition: 0.5}]
	}
}`

func chestTestModel() inv.Model {
	return inv.Model{Dress: &inv.DressPolicy{}, Stores: map[string]inv.Store{}, Definitions: map[string]inv.Definition{"item.a": {}}}
}

// A chest container becomes a world store with its stock and its key; the chest's rules go into the model.
func TestChestModelCompilesContainers(t *testing.T) {
	m := chestTestModel()
	if err := chestModel(&m, cuecontext.New().CompileString(chestPolicyCUE)); err != nil {
		t.Fatal(err)
	}
	st, ok := m.Stores["level.t/chest/bag"]
	if !ok || st.Kind != "container" || st.Anchor.Level != "level.t" || st.Anchor.At.X != 3 || st.Owner != "char.hero" || !st.Locked {
		t.Fatalf("store: %+v", st)
	}
	if m.Chest == nil || !m.Chest.OwnOpens || !m.Chest.FreeOpens || m.Chest.Containers["level.t/chest/bag"].KeyItem != "item.key" {
		t.Fatalf("policy: %+v", m.Chest)
	}
	if len(m.Sources) != 1 || m.Sources[0].Quantity != 2 || m.Sources[0].Condition != 500000 || m.Sources[0].Location.Store != "level.t/chest/bag" || m.Sources[0].Level != "level.t" {
		t.Fatalf("sources: %+v", m.Sources)
	}
}

// Someone else's container is never offered, a chest without the dress screen has nowhere to open, an unknown item is no stock.
func TestChestModelRefusals(t *testing.T) {
	ctx := cuecontext.New()
	foreign := strings.Replace(chestPolicyCUE, "foreign: false", "foreign: true", 1)
	m := chestTestModel()
	if err := chestModel(&m, ctx.CompileString(foreign)); err == nil || !strings.Contains(err.Error(), "never offered") {
		t.Fatalf("open_for.foreign must be refused, got %v", err)
	}
	m = chestTestModel()
	m.Dress = nil
	if err := chestModel(&m, ctx.CompileString(chestPolicyCUE)); err == nil || !strings.Contains(err.Error(), "dress") {
		t.Fatalf("a chest without the dress screen must be refused, got %v", err)
	}
	m = chestTestModel()
	m.Definitions = map[string]inv.Definition{}
	if err := chestModel(&m, ctx.CompileString(chestPolicyCUE)); err == nil || !strings.Contains(err.Error(), "unknown item") {
		t.Fatalf("an unknown item must be refused, got %v", err)
	}
	m = chestTestModel()
	if err := chestModel(&m, ctx.CompileString(`other: 1`)); err != nil || m.Chest != nil {
		t.Fatalf("a world without chests is not an error: %v %+v", err, m.Chest)
	}
}

// A container's stock exists only in the game of its level: on another level (or none) it is not created.
func TestChestStockIsOfItsLevelOnly(t *testing.T) {
	m := chestTestModel()
	if err := chestModel(&m, cuecontext.New().CompileString(chestPolicyCUE)); err != nil {
		t.Fatal(err)
	}
	m.Version, m.MaxDepth, m.MaxItems = 1, 4, 100
	m.Reservation.MaxTicks, m.Reservation.MaxPerActor, m.Reservation.MaxTotal = 10, 4, 10
	m.Levels = map[string]inv.Cell{"level.t": {X: 10, Y: 10}}
	m.Owners = map[string]bool{"char.hero": true}
	m.Definitions["item.a"] = inv.Definition{ID: "item.a", Name: "a", Carrier: "physical", StackLimit: 10, Mass: 1, Volume: 1}
	for level, want := range map[string]int{"": 0, "level.other": 0, "level.t": 1} {
		m.Level = level
		s, err := inv.New(m, 1)
		if err != nil {
			t.Fatalf("%q: %v", level, err)
		}
		got := 0
		for _, i := range s.Items {
			if i.Location.Store == "level.t/chest/bag" {
				got++
			}
		}
		if got != want {
			t.Fatalf("level %q holds %d stacks in the bag, want %d", level, got, want)
		}
	}
}

const chestBagPolicyCUE = `chest: {
	take_ap: 0, put_ap: 0
	open_for: {own: true, unowned: true, foreign: false}
	take_all: {on_misfit: "skip"}
	bag: {open: true, take: true, put_down: {floor: true, shelf: false}, floor_things_per_cell: 1}
	bags: sack: {
		level: "level.t", at: {X: 2, Y: 3}, item: "item.sack", owner: "char.hero", condition: 0.5
		contents: [{item: "item.a", qty: 2, condition: 1}, {item: "item.a", qty: 1, condition: 0.25}]
	}
}`

func chestBagModel() inv.Model {
	m := chestTestModel()
	m.Definitions["item.sack"] = inv.Definition{ID: "item.sack", Name: "sack", Carrier: "physical", StackLimit: 1, Mass: 100, Volume: 5000, ContainerVolume: 5000}
	m.Version, m.MaxDepth, m.MaxItems = 1, 4, 100
	m.Reservation.MaxTicks, m.Reservation.MaxPerActor, m.Reservation.MaxTotal = 10, 4, 10
	m.Levels = map[string]inv.Cell{"level.t": {X: 10, Y: 10}}
	m.Owners = map[string]bool{"char.hero": true}
	m.Actors = map[string]bool{"char.hero": true}
	m.Definitions["item.a"] = inv.Definition{ID: "item.a", Name: "a", Carrier: "physical", StackLimit: 10, Mass: 1, Volume: 1}
	return m
}

// A bag of a level is one container item lying on the floor with its things inside it; the policy says what may be done with it.
func TestChestModelCompilesBags(t *testing.T) {
	m := chestBagModel()
	if err := chestModel(&m, cuecontext.New().CompileString(chestBagPolicyCUE)); err != nil {
		t.Fatal(err)
	}
	if b := m.Chest.Bag; !b.Open || !b.Take || !b.Floor || b.Shelf || b.FloorThings != 1 {
		t.Fatalf("bag policy: %+v", b)
	}
	m.Level = "level.t"
	s, err := inv.New(m, 1)
	if err != nil {
		t.Fatal(err)
	}
	id := inv.InstanceID("level.t/chest/bag/sack", 0, 0)
	bag, ok := s.Items[id]
	if !ok || bag.Location.Kind != "ground" || bag.Location.At != (inv.Cell{X: 2, Y: 3}) || bag.Owner != "char.hero" || bag.Condition != 500000 {
		t.Fatalf("the bag: %+v", bag)
	}
	if st, ok := s.Stores[inv.ItemStore(id)]; !ok || st.Anchor.Kind != "item" || st.Capacity.Volume != 5000 {
		t.Fatalf("the bag's own store: %+v", st)
	}
	inside := 0
	for _, i := range s.Items {
		if i.Location.Store == inv.ItemStore(id) {
			inside += int(i.Quantity)
		}
	}
	if inside != 3 {
		t.Fatalf("the bag holds %d things, want 3", inside)
	}
	// another level's game holds neither the bag nor its things
	m.Level = "level.other"
	s, err = inv.New(m, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Items[id]; ok || len(s.Items) != 0 {
		t.Fatalf("the bag exists in another level's game: %d items", len(s.Items))
	}
}

// A bag of a level must be a container item; a floor to put a bag on holds at least one thing.
func TestChestModelRefusesBadBags(t *testing.T) {
	ctx := cuecontext.New()
	m := chestBagModel()
	if err := chestModel(&m, ctx.CompileString(strings.Replace(chestBagPolicyCUE, `item: "item.sack"`, `item: "item.a"`, 1))); err == nil || !strings.Contains(err.Error(), "no container item") {
		t.Fatalf("a bag that is not a container must be refused, got %v", err)
	}
	m = chestBagModel()
	if err := chestModel(&m, ctx.CompileString(strings.Replace(chestBagPolicyCUE, `floor_things_per_cell: 1`, `floor_things_per_cell: 0`, 1))); err == nil || !strings.Contains(err.Error(), "floor_things_per_cell") {
		t.Fatalf("a floor for bags with no room must be refused, got %v", err)
	}
	m = chestBagModel()
	if err := chestModel(&m, ctx.CompileString(strings.Replace(chestBagPolicyCUE, `item: "item.a", qty: 2`, `item: "item.zzz", qty: 2`, 1))); err == nil || !strings.Contains(err.Error(), "unknown item") {
		t.Fatalf("an unknown item in a bag must be refused, got %v", err)
	}
}
