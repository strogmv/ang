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
