package gamepoc

import (
	"regexp"
	"strings"
	"testing"
)

// Godot 4.8 resize_font_to_fit (row 9 of design/engine/godot-4.8/IMPROVE.md): generated labels in a box the screen fixes
// fit their type between the theme's least size and the size asked for; free-flowing labels keep wrapping.

func TestScreenCatalogCarriesTheThemesLeastTextSize(t *testing.T) {
	root, c, d := screenFixture(t)
	c.GodotTheme.MinTextPX = 12
	raw, err := compileGodotScreens(root, c, d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `\"min_text_px\":12`) {
		t.Fatal("catalog lost the theme's min_text_px")
	}
	c.GodotTheme.MinTextPX = 14
	raw, err = compileGodotScreens(root, c, d)
	if err != nil || !strings.Contains(string(raw), `\"min_text_px\":14`) {
		t.Fatalf("catalog does not follow the theme's min_text_px: %v", err)
	}
}

func TestScreenElementsFitFixedBoxLabelsOnly(t *testing.T) {
	data, err := sources.ReadFile("templates/godot_screen_elements.gd.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	// one place turns the engine feature on: fit_font, with the minimum from the catalog and the maximum from font_px (x1.25 large)
	if strings.Count(text, "resize_font_to_fit = true") != 1 {
		t.Fatal("resize_font_to_fit must be set in exactly one helper")
	}
	helper := text[strings.Index(text, "func fit_font("):strings.Index(text, "func _label(")]
	for _, piece := range []string{
		`var biggest := roundi(px*(1.25 if ui._large() else 1.0))`,
		`label.maximum_font_size = biggest`,
		`label.minimum_font_size = mini(int(Catalog.specification().get("min_text_px", 12)), biggest)`,
		`label.resize_font_to_fit = true`,
	} {
		if !strings.Contains(helper, piece) {
			t.Fatalf("fit_font lost %q", piece)
		}
	}
	// the one fixed box: the face label of a wrapped button, anchored full-rect in it
	if strings.Count(text, `var label := _label(button, copy, px, true)`) != 1 {
		t.Fatal("the wrapped button's face label must ask for a fixed box")
	}
	// the response button's copy label sits in a row as tall as its words: fitting there collapsed it to the least size
	if strings.Contains(text, "fit_font(button.copy_label") {
		t.Fatal("the response button's copy label must keep wrapping, not fit")
	}
	// free-flowing labels (kind label, empty list, anything else) are never fitted: a fitting label's minimum height
	// collapses to one line, so it would shrink and clip inside a column that grows with its words
	calls := regexp.MustCompile(`_label\([^\n]*\)`).FindAllString(text, -1)
	fitted := 0
	for _, call := range calls {
		if strings.HasSuffix(call, ", true)") {
			fitted++
		}
	}
	if fitted != 1 {
		t.Fatalf("exactly the button face may ask for a fixed box, got %d calls: %v", fitted, calls)
	}
	// the review reads what is drawn, not the size the theme asked for
	review, err := sources.ReadFile("templates/godot_screen_review.gd.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(review), "label.get_rendered_font_size()<12") || strings.Contains(string(review), `label.get_theme_font_size("font_size")<12`) {
		t.Fatal("review must judge the rendered size of a fitted label")
	}
}
