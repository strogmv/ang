package behavior

import (
	"embed"
	"fmt"
	"github.com/strogmv/ang/compiler/determinism"
	"github.com/strogmv/ang/compiler/levelbuilder"
	"github.com/strogmv/ang/compiler/pieces"
	"go/format"
)

//go:embed templates/*
var sources embed.FS

// Fixtures are concrete JSON exported from CUE for generated tests only.
// Planning drives the HTN scenarios, Utility the personal-goal scenarios
// (each case already carries the psyche derived by CUE).
type Fixtures struct{ Planning, Utility []byte }

// Render returns files relative to a standalone Go package named behavior.
// Catalogs and optional model scenarios are concrete JSON exported from CUE.
// This compiler owns no transport, Unity, actor movement, or host event loop.
// JSON fixture files are embedded only by generated tests.
func Render(catalog, scenarios []byte) (map[string][]byte, error) {
	return RenderWith(catalog, Fixtures{Planning: scenarios})
}

// RenderWith is Render with every fixture kind; tests are emitted only when the
// planning fixture is present, the utility fixture defaults to an empty case list.
func RenderWith(catalog []byte, fixtures Fixtures) (map[string][]byte, error) {
	if err := ValidateCatalog(catalog); err != nil {
		return nil, err
	}
	files := map[string][]byte{"painted_pieces.gen.go": pieces.Source()}
	for name, source := range levelbuilder.Sources() {
		files[name] = source
	}
	for _, name := range []string{"LICENSE.go-behaviortree", "NOTICE.go-behaviortree"} {
		data, err := sources.ReadFile("templates/" + name)
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
	templates := map[string]string{"population.go.tmpl": "population.gen.go", "practice.go.tmpl": "practice.gen.go", "development_life.go.tmpl": "development_life.gen.go", "inspection.go.tmpl": "inspection.gen.go", "maintenance.go.tmpl": "maintenance.gen.go", "life.go.tmpl": "life.gen.go", "approach.go.tmpl": "approach.gen.go", "gestures.go.tmpl": "gestures.gen.go", "supply.go.tmpl": "supply.gen.go", "search.go.tmpl": "search.gen.go", "planner.go.tmpl": "planner.gen.go", "reactions.go.tmpl": "reactions.gen.go", "progress.go.tmpl": "progress.gen.go", "memory.go.tmpl": "memory.gen.go", "utility.go.tmpl": "utility.gen.go", "perception.go.tmpl": "perception.gen.go"}
	templates["illumination.go.tmpl"] = "illumination.gen.go"
	templates["counter_rng.go.tmpl"] = "counter_rng.gen.go"
	templates["life_brain.go.tmpl"] = "life_brain.gen.go"
	templates["life_decisions.go.tmpl"] = "life_decisions.gen.go"
	templates["life_traffic.go.tmpl"] = "life_traffic.gen.go"
	templates["courtesy.go.tmpl"] = "courtesy.gen.go"
	templates["life_travel.go.tmpl"] = "life_travel.gen.go"
	templates["life_platform.go.tmpl"] = "life_platform.gen.go"
	templates["life_residence.go.tmpl"] = "life_residence.gen.go"
	templates["life_riders.go.tmpl"] = "life_riders.gen.go"
	templates["population_profile.go.tmpl"] = "population_profile.gen.go"
	templates["multideck.go.tmpl"] = "multideck.gen.go"
	templates["gates.go.tmpl"] = "gates.gen.go"
	templates["life_body.go.tmpl"] = "life_body.gen.go"
	templates["combat.go.tmpl"] = "combat.gen.go"
	templates["combat_grid.go.tmpl"] = "combat_grid.gen.go"
	templates["combat_geometry.go.tmpl"] = "combat_geometry.gen.go"
	templates["combat_explosives.go.tmpl"] = "combat_explosives.gen.go"
	templates["life_safety.go.tmpl"] = "life_safety.gen.go"
	if len(fixtures.Planning) > 0 {
		templates["illumination_test.go.tmpl"] = "illumination_generated_test.go"
		templates["combat_test.go.tmpl"] = "combat_generated_test.go"
		templates["combat_grid_test.go.tmpl"] = "combat_grid_generated_test.go"
		templates["combat_geometry_test.go.tmpl"] = "combat_geometry_generated_test.go"
		templates["combat_explosives_test.go.tmpl"] = "combat_explosives_generated_test.go"
		templates["life_safety_test.go.tmpl"] = "life_safety_generated_test.go"
		templates["npc_stage0_test.go.tmpl"] = "npc_stage0_generated_test.go"
		templates["life_brain_test.go.tmpl"] = "life_brain_generated_test.go"
		templates["population_test.go.tmpl"] = "population_generated_test.go"
		templates["population_profile_test.go.tmpl"] = "population_profile_generated_test.go"
		templates["autonomous_traffic_test.go.tmpl"] = "autonomous_traffic_generated_test.go"
		templates["practice_test.go.tmpl"] = "practice_generated_test.go"
		templates["inspection_test.go.tmpl"] = "inspection_generated_test.go"
		templates["maintenance_test.go.tmpl"] = "maintenance_generated_test.go"
		templates["life_test.go.tmpl"] = "life_generated_test.go"
		templates["multideck_test.go.tmpl"] = "multideck_generated_test.go"
		templates["life_platform_test.go.tmpl"] = "life_platform_generated_test.go"
		templates["gates_test.go.tmpl"] = "gates_generated_test.go"
		templates["life_residence_test.go.tmpl"] = "life_residence_generated_test.go"
		templates["life_riders_test.go.tmpl"] = "life_riders_generated_test.go"
		templates["courtesy_test.go.tmpl"] = "courtesy_generated_test.go"
		templates["navigation_knowledge_test.go.tmpl"] = "navigation_knowledge_generated_test.go"
		templates["approach_test.go.tmpl"] = "approach_generated_test.go"
		templates["gestures_test.go.tmpl"] = "gestures_generated_test.go"
		templates["planner_test.go.tmpl"] = "planner_generated_test.go"
		templates["reactions_test.go.tmpl"] = "reactions_generated_test.go"
		templates["search_test.go.tmpl"] = "search_generated_test.go"
		templates["progress_test.go.tmpl"] = "progress_generated_test.go"
		templates["memory_test.go.tmpl"] = "memory_generated_test.go"
		templates["utility_test.go.tmpl"] = "utility_generated_test.go"
		templates["perception_test.go.tmpl"] = "perception_generated_test.go"
		files["catalog.json"] = catalog
		files["planning_scenarios.json"] = fixtures.Planning
		utility := fixtures.Utility
		if len(utility) == 0 {
			utility = []byte(`{"law":{},"cases":[]}`)
		}
		files["utility_scenarios.json"] = utility
	}
	for name, dest := range templates {
		source, err := sources.ReadFile("templates/" + name)
		if err != nil {
			return nil, err
		}
		data, err := format.Source(source)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := determinism.CheckImports(dest, data); err != nil {
			return nil, err
		}
		files[dest] = data
	}
	return files, nil
}
