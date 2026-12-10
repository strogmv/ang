package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"

	"cuelang.org/go/cue"
)

// VisorCatalog is world.visor (design/hero/visor-v1/PLAN.md; doc 09 «29.11 Визор шлема — защитные очки», «02.12 HUD — от
// визора каски», «10.12 Визор: клавиша, знак, зал митинга»): the glass of a helmet's visor, raised and lowered by a tap
// of one key, as a hero fact other systems read. Which helmets carry a visor, which states of the chip's link switch the
// layer off, and the reasons the layer can be off, each with a text. The generated server (templates/visor.go.tmpl) keeps
// the glass in the hero's state, answers one function (visorLayer: on or off, and the first reason) and builds
// state.hud.visor from it; nothing else decides whether the layer works.
type VisorCatalog struct {
	// Helmets: the item definitions that carry a visor; each is worn in the head slot.
	Helmets []string `json:"helmets"`
	// OffStates: the states of the chip's link (world.hud.link.states) in which the layer is off, reason "no_link". The
	// bars of a state only draw the HUD (save key: presentation); a rule never reads them, so the states are named here.
	OffStates []string `json:"off_states"`
	// Reasons: why the layer is off, in the order the server asks; the last, "ok", is the layer working.
	Reasons []VisorReason   `json:"reasons"`
	Sources json.RawMessage `json:"sources,omitempty"`
}

type VisorReason struct {
	ID      string `json:"id"`
	TextKey string `json:"text_key"`
}

// visorReasonOrder: the reasons the generated rule knows, in the order it asks them. The catalog lists exactly these.
var visorReasonOrder = []string{"no_helmet", "glass_up", "no_charge", "cut_off", "no_link", "ok"}

// visorAction is the input action that raises and lowers the glass (input_actions.cue): a tap, in the world.
const visorAction = "visor"

func readVisor(world cue.Value) (*VisorCatalog, error) {
	v := world.LookupPath(cue.ParsePath("visor"))
	if !v.Exists() {
		return nil, nil
	}
	raw, err := v.MarshalJSON()
	if err != nil {
		return nil, fmt.Errorf("world.visor: %w", err)
	}
	var c VisorCatalog
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return nil, fmt.Errorf("world.visor: %w", err)
	}
	c.Sources = nil // provenance stays in CUE
	return &c, nil
}

// validateVisor: the visor helmets are real items worn in the head slot (each once), the reasons are exactly the ones the
// rule asks, in its order, each with a text in every locale; the link states that switch the layer off are states of the
// chip's link, each once, and not every state; the tap's input action exists, is read in the world and is not a hold.
func validateVisor(c Compiled) error {
	v := c.Visor
	if v == nil {
		return nil
	}
	if len(v.Helmets) == 0 {
		return fmt.Errorf("world.visor: helmets: at least one helmet with a visor")
	}
	seen := map[string]bool{}
	for i, id := range v.Helmets {
		d, ok := c.Inventory.Definitions[id]
		if !ok || seen[id] {
			return fmt.Errorf("world.visor: helmets.%d: unknown or repeated item %q", i, id)
		}
		seen[id] = true
		if d.EquipSlot != "head" {
			return fmt.Errorf("world.visor: helmets.%d: %s is worn in slot %q, a visor helmet is worn in the head slot", i, id, d.EquipSlot)
		}
	}
	if c.Hud == nil {
		return fmt.Errorf("world.visor: needs world.hud (the layer reads the chip's link)")
	}
	if len(v.OffStates) == 0 {
		return fmt.Errorf("world.visor: off_states: name the link states that switch the layer off")
	}
	off := map[string]bool{}
	for i, id := range v.OffStates {
		if _, ok := c.Hud.Link.States[id]; !ok || off[id] {
			return fmt.Errorf("world.visor: off_states.%d: %q is not a state of world.hud.link, or repeated", i, id)
		}
		off[id] = true
	}
	if len(off) == len(c.Hud.Link.States) {
		return fmt.Errorf("world.visor: off_states: every link state switches the layer off, it would never work")
	}
	if len(v.Reasons) != len(visorReasonOrder) {
		return fmt.Errorf("world.visor: reasons: exactly %v, in this order", visorReasonOrder)
	}
	locales := map[string]bool{}
	texts := map[string]map[string]string{}
	for _, m := range c.Localization.Messages {
		texts[m.Key] = m.Texts
		for locale := range m.Texts {
			locales[locale] = true
		}
	}
	names := make([]string, 0, len(locales))
	for locale := range locales {
		names = append(names, locale)
	}
	sort.Strings(names)
	for i, r := range v.Reasons {
		if r.ID != visorReasonOrder[i] {
			return fmt.Errorf("world.visor: reasons.%d: %q, expected %q (exactly %v, in this order)", i, r.ID, visorReasonOrder[i], visorReasonOrder)
		}
		if r.TextKey == "" {
			return fmt.Errorf("world.visor: reasons.%d (%s): no text key", i, r.ID)
		}
		for _, locale := range names {
			if texts[r.TextKey][locale] == "" {
				return fmt.Errorf("world.visor: reasons.%d (%s): no %s text for %s", i, r.ID, locale, r.TextKey)
			}
		}
	}
	if c.InputActions == nil {
		return fmt.Errorf("world.visor: needs world.input_actions")
	}
	for _, a := range c.InputActions.Actions {
		if a.ID != visorAction {
			continue
		}
		world := false
		for _, ctx := range a.Contexts {
			world = world || ctx == "world"
		}
		if !world || a.Hold {
			return fmt.Errorf("world.input_actions: %s: a tap read in the world context (the visor key is not a hold)", visorAction)
		}
		return nil
	}
	return fmt.Errorf("world.input_actions: no %q action (the key that raises and lowers the glass)", visorAction)
}
