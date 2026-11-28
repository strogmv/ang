package levelbuilder

import (
	"encoding/json"
	"fmt"
)

// BuilderDraft contains constraints, never positions. Only the optional image
// interpretation tool creates it; deterministic assembly does not invoke AI.
type BuilderDraft struct {
	ScaleKnown bool   `json:"scale_known"`
	Outline    string `json:"outline"`
	Constants  []struct {
		Key        string `json:"key"`
		Value      int    `json:"value"`
		Unit       string `json:"unit"`
		Provenance string `json:"provenance"`
		Source     string `json:"source"`
	} `json:"constants"`
	Families     []string `json:"families"`
	Landmarks    []string `json:"landmarks"`
	Missing      []string `json:"missing"`
	Reference    string   `json:"reference"`
	ReferenceSHA string   `json:"reference_sha256"`
}

func (c BuilderCatalog) ApplyDraft(raw []byte, level string) (BuilderCatalog, error) {
	// Deep copy: an invocation cannot mutate the server's canonical catalog.
	encoded, err := json.Marshal(c)
	if err != nil {
		return c, err
	}
	var out BuilderCatalog
	if err = json.Unmarshal(encoded, &out); err != nil {
		return c, err
	}
	var d BuilderDraft
	if err = json.Unmarshal(raw, &d); err != nil {
		return c, err
	}
	values := map[string]int{}
	for _, v := range d.Constants {
		if _, exists := values[v.Key]; exists || v.Source == "" || v.Value < 0 {
			return c, fmt.Errorf("draft: duplicate/invalid constant %s", v.Key)
		}
		if v.Provenance != "measured" && v.Provenance != "assumed" {
			return c, fmt.Errorf("draft: provenance %s", v.Key)
		}
		if v.Unit == "mm" && !d.ScaleKnown && v.Provenance != "assumed" {
			return c, fmt.Errorf("draft: unknown metric scale")
		}
		values[v.Key] = v.Value
	}
	for _, key := range []string{"width_mm", "depth_mm", "passage_width_mm", "cargo_density_permille", "hall_count", "bridge_spans", "service_fillings"} {
		if _, ok := values[key]; !ok {
			return c, fmt.Errorf("draft: missing %s", key)
		}
	}
	if len(values) != 7 || values["width_mm"]%500 != 0 || values["depth_mm"]%500 != 0 || values["width_mm"] > 128000 || values["depth_mm"] > 128000 || values["passage_width_mm"] < 1000 || values["passage_width_mm"] > 2000 || values["cargo_density_permille"] > 250 || values["hall_count"] != 2 || values["bridge_spans"] != 3 || values["service_fillings"] != 2 {
		return c, fmt.Errorf("draft: constants conflict with the available kit")
	}
	if len(d.Families) != len(c.Kinds) {
		return c, fmt.Errorf("draft: block families differ from the kit")
	}
	for _, k := range c.Kinds {
		found := false
		for _, f := range d.Families {
			found = found || f == k.ID
		}
		if !found {
			return c, fmt.Errorf("draft: missing family %s", k.ID)
		}
	}
	found := false
	for i := range out.Levels {
		l := &out.Levels[i]
		if l.ID != level {
			continue
		}
		found = true
		if values["width_mm"] < l.Width*500 || values["depth_mm"] < l.Depth*500 {
			return c, fmt.Errorf("draft: outline is too small for fixed ready elements")
		}
		l.Width = values["width_mm"] / 500
		l.Depth = values["depth_mm"] / 500
	}
	if !found {
		return c, fmt.Errorf("draft: unknown level %s", level)
	}
	out.CartWidth = values["passage_width_mm"]
	// Density scales the removable cargo count only; one of each required cover
	// kind remains. It cannot move doors, routes, reserves or ready mechanisms.
	for ki := range out.Kinds {
		for vi := range out.Kinds[ki].Variants {
			v := &out.Kinds[ki].Variants[vi]
			for ri := range v.Cargo {
				r := &v.Cargo[ri]
				r.Count = max(len(r.Kinds), (r.Count*values["cargo_density_permille"]+179)/180)
			}
		}
	}
	out.Version += "/draft-" + d.ReferenceSHA
	return out, out.ValidateCatalog()
}
