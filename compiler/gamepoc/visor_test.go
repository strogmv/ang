package gamepoc

import (
	"os"
	"regexp"
	"strings"
	"testing"

	inv "github.com/strogmv/ang/compiler/inventory/runtime"
)

func visorCompiled() Compiled {
	c := chipHudCompiled()
	c.Inventory.Definitions["item.helmet"] = inv.Definition{EquipSlot: "head"}
	c.Visor = &VisorCatalog{Helmets: []string{"item.helmet"}, OffStates: []string{"weak"}}
	for _, id := range visorReasonOrder {
		c.Visor.Reasons = append(c.Visor.Reasons, VisorReason{ID: id, TextKey: "ui.hud.visor." + id})
		c.Localization.Messages = append(c.Localization.Messages,
			LocalizationMessage{Key: "ui.hud.visor." + id, Texts: map[string]string{"ru": "а", "en": "a"}})
	}
	c.InputActions = &InputActions{Actions: []InputAction{{ID: visorAction, Group: "world", Contexts: []string{"world"}, Keys: []string{"V"}}}}
	return c
}

// The visor's block: visor helmets only in the head slot, every reason with a text in every locale and in the rule's
// order, the link bars the layer needs within the chip's link, and the tap's input action in the world.
func TestVisorValidates(t *testing.T) {
	if err := validateVisor(visorCompiled()); err != nil {
		t.Fatal(err)
	}
	if err := validateVisor(Compiled{}); err != nil {
		t.Fatalf("a world with no visor: %v", err)
	}
	for name, change := range map[string]func(*Compiled){
		"no helmets":       func(c *Compiled) { c.Visor.Helmets = nil },
		"unknown helmet":   func(c *Compiled) { c.Visor.Helmets = []string{"item.none"} },
		"helmet twice":     func(c *Compiled) { c.Visor.Helmets = []string{"item.helmet", "item.helmet"} },
		"helmet not head":  func(c *Compiled) { c.Inventory.Definitions["item.helmet"] = inv.Definition{EquipSlot: "body"} },
		"helmet no slot":   func(c *Compiled) { c.Inventory.Definitions["item.helmet"] = inv.Definition{} },
		"no hud":           func(c *Compiled) { c.Hud = nil },
		"no off states":    func(c *Compiled) { c.Visor.OffStates = nil },
		"unknown state":    func(c *Compiled) { c.Visor.OffStates = []string{"none"} },
		"state twice":      func(c *Compiled) { c.Visor.OffStates = []string{"weak", "weak"} },
		"all states off":   func(c *Compiled) { c.Visor.OffStates = []string{"weak", "dome"} },
		"a reason missing": func(c *Compiled) { c.Visor.Reasons = c.Visor.Reasons[:5] },
		"unknown reason":   func(c *Compiled) { c.Visor.Reasons[1].ID = "dusty" },
		"reasons swapped": func(c *Compiled) {
			c.Visor.Reasons[0], c.Visor.Reasons[1] = c.Visor.Reasons[1], c.Visor.Reasons[0]
		},
		"ok not last": func(c *Compiled) {
			c.Visor.Reasons = append([]VisorReason{c.Visor.Reasons[5]}, c.Visor.Reasons[:5]...)
		},
		"no text key":   func(c *Compiled) { c.Visor.Reasons[2].TextKey = "" },
		"no text":       func(c *Compiled) { c.Visor.Reasons[2].TextKey = "ui.hud.visor.none" },
		"no ru text":    func(c *Compiled) { c.Localization.Messages[len(c.Localization.Messages)-1].Texts["ru"] = "" },
		"no actions":    func(c *Compiled) { c.InputActions = nil },
		"no key action": func(c *Compiled) { c.InputActions.Actions = nil },
		"key is a hold": func(c *Compiled) { c.InputActions.Actions[0].Hold = true },
		"key not in the world": func(c *Compiled) {
			c.InputActions.Actions[0].Contexts = []string{"inventory"}
		},
	} {
		c := visorCompiled()
		change(&c)
		if err := validateVisor(c); err == nil {
			t.Fatalf("%s: want a failure", name)
		}
	}
}

// The glass is one fact: the generated server writes it only in the visor command, and the chip HUD only asks.
func TestVisorTemplateWritesTheGlassOnlyInItsCommand(t *testing.T) {
	raw, err := os.ReadFile("templates/visor.go.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	src := string(raw)
	command := strings.Index(src, "func (r *Runtime) visorCommand")
	if command < 0 {
		t.Fatal("no visor command")
	}
	for _, m := range regexp.MustCompile(`r\.state\.[A-Za-z.]+\s*=[^=]`).FindAllStringIndex(src, -1) {
		if m[0] < command {
			t.Fatalf("visor template writes state outside its command: %s", src[m[0]:m[1]])
		}
	}
	hud, err := os.ReadFile("templates/chip_hud.go.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(hud), "r.visorView(locale)") {
		t.Fatal("the chip HUD does not fill state.hud.visor")
	}
}
