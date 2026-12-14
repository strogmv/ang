package gamepoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

func canonicalJSONBytes(data []byte) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

// clientArt is the view projection of world.art: lists instead of maps (Unity JsonUtility), sorted for stable bytes.
func clientArt(c Compiled) map[string]any {
	glyphs := make([]string, 0, len(c.TileSprites))
	for g := range c.TileSprites {
		glyphs = append(glyphs, g)
	}
	sort.Strings(glyphs)
	tiles := make([]map[string]any, 0, len(glyphs))
	for _, g := range glyphs {
		tiles = append(tiles, map[string]any{"glyph": g, "sprite": c.TileSprites[g]})
	}
	names := make([]string, 0, len(c.Art.Sprites))
	for n := range c.Art.Sprites {
		names = append(names, n)
	}
	sort.Strings(names)
	sprites := make([]map[string]any, 0, len(names))
	for _, n := range names {
		s := c.Art.Sprites[n]
		weights := s.Weights
		if len(weights) == 0 {
			weights = make([]int, s.Variants)
			for i := range weights {
				weights[i] = 1
			}
		}
		sprites = append(sprites, map[string]any{"name": n, "shape": s.Shape, "style": s.Style, "height": s.Height, "variants": s.Variants, "weights": weights})
	}
	art := map[string]any{"hud": c.Art.HUD, "floor": c.Art.Floor, "scenes": clientArtScenes(c.Art.Scenes), "painted": c.Art.Painted, "camera": c.Art.Camera, "tile_w": c.Art.Tile.W, "tile_h": c.Art.Tile.H, "tiles": tiles, "sprites": sprites, "characters": clientCharacters(c.Art.Characters)}
	// The people (people_looks.go): only in worlds that bind any, so earlier projects keep their resource.
	if len(c.Art.PeopleBodies) > 0 {
		art["people"] = clientPeople(c.Art)
		art["person_looks"] = clientPersonLooks(c.Art)
		art["person_populations"] = clientPersonPopulations(c.Art)
		if len(c.Art.PostureAge) > 0 {
			art["posture_age"] = c.Art.PostureAge
		}
		if c.Art.Breathing != nil {
			art["breathing"] = c.Art.Breathing
		}
	}
	// The biomonitor's colours, brightness and blinking per tier (biomonitor.go), only in worlds that have the table.
	if c.Biomonitor != nil {
		art["biomonitor"] = clientBiomonitor(c.Biomonitor)
	}
	return art
}

// clientLoading is the view projection of world.loading: a sorted list of screens (Unity JsonUtility has no maps).
func clientLoading(c Compiled) map[string]any {
	ids := make([]string, 0, len(c.Loading.Screens))
	for id := range c.Loading.Screens {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	screens := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		s := c.Loading.Screens[id]
		screens = append(screens, map[string]any{"id": id, "image": s.Image, "context": s.Context})
	}
	return map[string]any{"caption": c.Loading.Caption, "min_ms": c.Loading.MinMS, "screens": screens}
}

// clientMenu is the view projection of world.menu.
func clientMenu(c Compiled) map[string]any {
	return map[string]any{"background": c.Menu.Background}
}

func clientResource(c Compiled) ([]byte, error) {
	cfg := c.Config
	view := map[string]any{
		"painted_pieces":    c.PaintedPieces,
		"location_sdk":      c.LocationSDK,
		"modular_locations": c.ModularLocations,
		"localization":      clientLocalization(c.Localization),
		"content_hash":      c.ContentHash,
		"spatial":           clientSpatial(c.Spatial),
		"art":               clientArt(c),
		"loading":           clientLoading(c),
		"menu":              clientMenu(c),
		"config": map[string]any{
			"title": cfg.Title, "subtitle": cfg.Subtitle, "seed": cfg.Seed, "tick_hz": cfg.TickHz,
			"queue_capacity": cfg.QueueCapacity, "input_ack_budget_ms": cfg.InputAckBudgetMS,
			"min_client_fps": cfg.MinClientFPS, "presentation_lead_ms": cfg.PresentationLeadMS,
			"presentation_horizon_ms": cfg.PresentationHorizonMS, "labels": cfg.Labels,
			"capture_min_contact_members":    c.Inventory.Preparation.MinContactMembers,
			"capture_support_distance_cells": c.Inventory.Preparation.SupportDistance,
		},
	}
	// Quick save (owner 19.11): how long the client's note shows; the slots and the rotation stay server-owned, the keys
	// are the input actions quick_save and quick_load (controls v1).
	if q := cfg.QuickSave; q != nil {
		view["config"].(map[string]any)["quick_save"] = map[string]any{"note_seconds": q.NoteSeconds}
	}
	// Immutable model calibration only; routes and hidden station poses stay server-owned.
	if c.TrainMotion != nil {
		view["train_modules"] = c.TrainMotion.Modules
		// Train v3: places and look of the passenger cars' insides; counts stay server-owned (live frames).
		if c.TrainMotion.Cabin != nil {
			view["train_cabin"] = map[string]any{"train_id": c.TrainMotion.TrainID, "cabin": c.TrainMotion.Cabin}
		}
	}
	// World text (demo-hub v11-text) only when the world has inscriptions: earlier projects keep their resource.
	if c.WorldTextDrawn != nil {
		view["world_text"] = c.WorldTextDrawn
	}
	// Access zones (owner 13.11) only in worlds that have them: the floor marking is drawn from these.
	if len(c.AccessZones) > 0 {
		view["access_zones"] = clientAccessZones(c.AccessZones)
	}
	// Camera cutaway v1 only in worlds that have it: the numbers of the cut and the occluder kinds per level.
	if c.CameraCutaway != nil {
		view["camera_cutaway"] = clientCameraCutaway(c.CameraCutaway)
	}
	// Platform beacons v1 only in worlds that have them.
	if c.PlatformBeacons != nil {
		view["platform_beacons"] = clientPlatformBeacons(c.PlatformBeacons)
	}
	// Edge fog v1: the shared numbers and the levels' own; every level of a world with levels has it.
	if c.EdgeFog != nil {
		view["edge_fog"] = clientEdgeFog(c.EdgeFog)
	}
	// Place light v1 only in worlds that have it: the baked light and the contact shadow of the drawn hero, per level by data.
	if c.PlaceLight != nil {
		view["place_light"] = clientPlaceLight(c.PlaceLight)
	}
	// Foot contact v1 only in worlds that have it: the numbers of the client's sole-on-the-floor step.
	if c.FootContact != nil {
		view["foot_contact"] = clientFootContact(c.FootContact)
	}
	// People skeleton v1 only in worlds that have it: the bones, sockets and triangle caps of every pack (the packer and the client read it).
	if c.PeopleSkeleton != nil {
		view["people_skeleton"] = clientPeopleSkeleton(c.PeopleSkeleton)
	}
	// People motion v1 only in worlds that have it: the hero's walk and run and the walk of the bench's gait profiles.
	if c.PeopleMotion != nil {
		view["people_motion"] = clientPeopleMotion(c.PeopleMotion)
	}
	// Cloth motion v1 only in worlds that have it: per level, the strip curtains people push and the drapes a draft sways.
	if c.ClothMotion != nil {
		view["cloth_motion"] = clientClothMotion(c.ClothMotion)
	}
	// People read v1 only in worlds that have it: per level, the grade of the surroundings, the haze and the people's pass.
	if c.MarketFinish != nil {
		view["market_finish"] = c.MarketFinish
	}
	if c.PeopleRead != nil {
		view["people_read"] = clientPeopleRead(c.PeopleRead)
	}
	// Painted location v1 only in worlds that have it: the mode (now / painted) and the corners with their pictures.
	if c.PaintedLocation != nil {
		view["painted_location"] = clientPaintedLocation(c.PaintedLocation)
	}
	// Items display v1 only in worlds that have it: bodies, looks, icons, stand-ins (item_view.gd).
	if c.ItemDisplay != nil {
		view["item_display"] = c.ItemDisplay.view
	}
	// Vending terminals (demo-hub v12-vending) only in worlds that have them.
	if c.Vending != nil {
		view["vending"] = clientVending(c.Vending)
	}
	// The street musician (market musician v1) only in worlds that have him: the spot, the props, the tunes' phrase plans.
	if c.Busker != nil {
		view["busker"] = clientBusker(c.Busker)
	}
	// Craft places of the hub islands (demo-hub v16-goods) only in worlds that have them.
	if c.Craft != nil {
		view["craft"] = clientCraft(c.Craft)
	}
	if c.HallClosing != nil {
		view["hall_closing"] = c.HallClosing
	}
	if c.NoiseWaves != nil {
		view["noise_waves"] = c.NoiseWaves
	}
	if c.TacticalMode != nil {
		view["tactical_mode"] = c.TacticalMode
	}
	// The loading screen between places (loading_screen.go): kinds, stages, places with their names, pictures and nodes.
	if c.LoadingScreen != nil {
		view["loading_screen"] = clientLoadingScreen(c.LoadingScreen)
	}
	// Combat pace (owner 20.11): the client's playback of a fight; the server never reads it.
	if c.CombatPace != nil {
		view["combat_pace"] = c.CombatPace
	}
	// Camera frame (29.11): the wheel's range and the walk and fight distances; the server never reads it.
	if c.CameraFrame != nil {
		view["camera_frame"] = c.CameraFrame
	}
	// Rally: the hub's formation table (rally.go), only in worlds that have it.
	if c.Rally != nil {
		table := clientRally(c.Rally)
		overlayRallyScene(table, &c)
		view["rally"] = table
	}
	// Moment cameras (11.12): the perspective views of single moments; the server never reads them.
	if len(c.MomentCameras) > 0 {
		view["moment_cameras"] = clientMomentCameras(c)
	}
	// Combat look (moment 1 in Godot): how each blow is drawn; the server never reads it either.
	if len(c.CombatLook) > 0 {
		view["combat_look"] = c.CombatLook
	}
	// The sound of the hall (demo-hub v26-alive) only in worlds that have it.
	if c.Soundscape != nil {
		// JsonUtility reads no maps: the clip table goes as a list of key + files
		raw, err := json.Marshal(c.Soundscape)
		if err != nil {
			return nil, err
		}
		var sound map[string]any
		if err := json.Unmarshal(raw, &sound); err != nil {
			return nil, err
		}
		keys := make([]string, 0, len(c.Soundscape.Clips))
		for k := range c.Soundscape.Clips {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		rows := []map[string]any{}
		for _, k := range keys {
			rows = append(rows, map[string]any{"key": k, "files": c.Soundscape.Clips[k]})
		}
		sound["clip_files"] = rows
		delete(sound, "clips")
		view["soundscape"] = sound
	}
	if len(c.PlayableScenes) > 0 {
		var scenes map[string]json.RawMessage
		if err := json.Unmarshal(c.PlayableScenes, &scenes); err != nil {
			return nil, err
		}
		var ordered []json.RawMessage
		ids := make([]string, 0, len(scenes))
		for id := range scenes {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			// The authoring preset also contains patrols, aggression and stock.
			// Unity receives only launch labels and physical light presentation.
			var authored map[string]json.RawMessage
			if err := json.Unmarshal(scenes[id], &authored); err != nil {
				return nil, err
			}
			public := map[string]json.RawMessage{}
			for _, key := range []string{"id", "scenario", "level", "name_key", "presentation"} {
				if value, ok := authored[key]; ok {
					public[key] = value
				}
			}
			data, err := json.Marshal(public)
			if err != nil {
				return nil, err
			}
			ordered = append(ordered, data)
		}
		view["playable_scenes"] = ordered
	}
	return json.MarshalIndent(view, "", "  ")
}

func validateAIFixtureFacts(data []byte, facts map[string]bool) error {
	var c struct {
		Facts map[string]json.RawMessage `json:"facts"`
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return err
	}
	for key := range facts {
		if _, ok := c.Facts[key]; !ok {
			return fmt.Errorf("unknown AI fixture fact %s", key)
		}
		switch key {
		case "target.alive", "target.dead", "group.formed", "group.in_position", "custody.captured", "custody.held", "custody.at_medblock", "custody.handed_over":
			return fmt.Errorf("AI fixture cannot override live state %s", key)
		}
	}
	return nil
}
