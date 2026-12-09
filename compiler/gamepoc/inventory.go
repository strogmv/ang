package gamepoc

import (
	"bytes"
	"cuelang.org/go/cue"
	"encoding/json"
	"fmt"
	inv "github.com/strogmv/ang/compiler/inventory/runtime"
	"math"
	"math/big"
	"sort"
)

func inventoryModel(world, level cue.Value, levelID string, resolvedLife ...json.RawMessage) (inv.Model, error) {
	m := inv.Model{Version: 1, Definitions: map[string]inv.Definition{}, Currencies: map[string]inv.Currency{}, Actors: map[string]bool{}, Owners: map[string]bool{}, Levels: map[string]inv.Cell{}, Stores: map[string]inv.Store{}, Accounts: map[string]inv.Account{}, Entitlements: map[string]inv.Entitlement{}}
	readString := func(v cue.Value, p string) string { s, _ := v.LookupPath(cue.ParsePath(p)).String(); return s }
	readInt := func(v cue.Value, p string) int64 { n, _ := v.LookupPath(cue.ParsePath(p)).Int64(); return n }
	readFloat := func(v cue.Value, p string, otherwise float64) float64 {
		f, e := v.LookupPath(cue.ParsePath(p)).Float64()
		if e != nil {
			return otherwise
		}
		return f
	}
	objects := func(v cue.Value, visit func(string, cue.Value) error) error {
		it, err := v.Fields()
		if err != nil {
			return err
		}
		for it.Next() {
			if err := visit(it.Selector().Unquoted(), it.Value()); err != nil {
				return err
			}
		}
		return nil
	}
	m.LevelSettlement = map[string]string{levelID: readString(level, "settlement")}
	if err := world.LookupPath(cue.ParsePath("economy.markets")).Decode(&m.Markets); err != nil {
		return m, err
	}
	policy := world.LookupPath(cue.ParsePath("inventory"))
	if err := policy.LookupPath(cue.ParsePath("reservation")).Decode(&m.Reservation); err != nil {
		return m, err
	}
	if err := policy.LookupPath(cue.ParsePath("preparation")).Decode(&m.Preparation); err != nil {
		return m, err
	}
	m.IssuePoints = map[string]inv.IssuePoint{}
	if err := policy.LookupPath(cue.ParsePath("actions")).Decode(&m.Actions); err != nil {
		return m, err
	}
	m.MaxDepth = int(readInt(policy, "max_depth"))
	m.MaxItems = int(readInt(policy, "max_instances"))
	if err := world.LookupPath(cue.ParsePath("economy.currencies")).Decode(&m.Currencies); err != nil {
		return m, err
	}
	if err := policy.LookupPath(cue.ParsePath("initial_entitlements")).Decode(&m.Entitlements); err != nil {
		return m, err
	}
	if err := policy.LookupPath(cue.ParsePath("initial_accounts")).Decode(&m.Accounts); err != nil {
		return m, err
	}
	for id, a := range m.Accounts {
		a.ID = id
		m.Accounts[id] = a
	}
	var capacity inv.Capacity
	if err := policy.LookupPath(cue.ParsePath("actor_capacity")).Decode(&capacity); err != nil {
		return m, err
	}
	for _, kind := range []string{"persons", "factions", "settlements"} {
		if err := objects(world.LookupPath(cue.ParsePath(kind)), func(id string, v cue.Value) error {
			m.Owners[id] = true
			if kind == "persons" {
				m.Actors[id] = true
				sid := inv.ActorStore(id)
				m.Stores[sid] = inv.Store{ID: sid, Kind: "actor", Anchor: inv.Anchor{Kind: "actor", Actor: id}, Owner: id, Capacity: capacity}
			}
			return nil
		}); err != nil {
			return m, err
		}
	}
	if dress := policy.LookupPath(cue.ParsePath("dress")); dress.Exists() {
		var d inv.DressPolicy
		if err := dress.Decode(&d); err != nil {
			return m, err
		}
		m.Dress = &d
		const hero = "char.hero"
		for kind, capacity := range map[string]inv.Capacity{"belt": d.Belt, "pockets": d.Pockets} {
			id := inv.DressStore(hero, kind)
			m.Stores[id] = inv.Store{ID: id, Name: "ui.dress." + kind, Kind: "actor", Anchor: inv.Anchor{Kind: "actor", Actor: hero}, Owner: hero, Capacity: capacity}
		}
	}
	if err := objects(world.LookupPath(cue.ParsePath("items")), func(id string, v cue.Value) error {
		definition := inv.Definition{ID: id, Name: readString(v, "name"), Carrier: readString(v, "carrier"), Mass: readInt(v, "physical.mass_g"), Volume: readInt(v, "physical.volume_ml"), StackLimit: readInt(v, "stack_limit"), ContainerVolume: readInt(v, "container.capacity_ml"), Currency: readString(v, "currency.unit"), Denomination: readInt(v, "currency.amount")}
		definition.Weapon = v.LookupPath(cue.ParsePath("weapon")).Exists() || v.LookupPath(cue.ParsePath("use")).Exists()
		definition.EquipSlot = readString(v, "equipment.slot")
		definition.Purpose = readString(v, "purpose")
		definition.StepLoudness = int(readInt(v, "equipment.step_loudness_permille"))
		definition.Visibility = int(readInt(v, "equipment.visibility_permille"))
		definition.ShowsCaste = readString(v, "equipment.shows_caste")
		definition.UseEffect = readString(v, "use.effect")
		definition.UseReach = int(readInt(v, "use.reach"))
		definition.WearPerUse = int64(math.Round(readFloat(v, "use.wear_per_use", readFloat(v, "durable.wear_per_use", 0)) * 1000000))
		definition.PriceUnit = readString(v, "base_price.unit")
		raw, e := v.LookupPath(cue.ParsePath("base_price.avg")).MarshalJSON()
		if e != nil {
			return e
		}
		price, ok := new(big.Rat).SetString(string(raw))
		if !ok {
			return fmt.Errorf("invalid price %s", id)
		}
		price.Mul(price, big.NewRat(m.Currencies[definition.PriceUnit].Scale, 1))
		if !price.Num().IsInt64() || !price.Denom().IsInt64() {
			return fmt.Errorf("price precision exceeds int64: %s", id)
		}
		definition.PriceNumerator = price.Num().Int64()
		definition.PriceDenominator = price.Denom().Int64()
		m.Definitions[id] = definition

		return nil
	}); err != nil {
		return m, err
	}
	size := inv.Cell{X: int(readInt(level, "size.w")), Y: int(readInt(level, "size.h"))}
	m.Levels[levelID] = size
	storageID := func(name string) string { return levelID + "/" + name }
	if err := objects(level.LookupPath(cue.ParsePath("storage")), func(name string, v cue.Value) error {
		var capacity inv.Capacity
		var at inv.Cell
		if err := v.LookupPath(cue.ParsePath("capacity")).Decode(&capacity); err != nil {
			return err
		}
		if err := v.LookupPath(cue.ParsePath("at")).Decode(&at); err != nil {
			return err
		}
		locked, _ := v.LookupPath(cue.ParsePath("locked")).Bool()
		id := storageID(name)
		m.Stores[id] = inv.Store{ID: id, Name: readString(v, "name"), Kind: readString(v, "kind"), Anchor: inv.Anchor{Kind: "world", Level: levelID, At: at}, Capacity: capacity, Owner: readString(v, "owner"), Locked: locked}
		return nil
	}); err != nil {
		return m, err
	}
	if err := objects(level.LookupPath(cue.ParsePath("equipment_issue")), func(name string, v cue.Value) error {
		var point inv.IssuePoint
		point.ID = levelID + "/" + name
		point.Name = readString(v, "name")
		point.Store = storageID(readString(v, "storage"))
		if err := v.LookupPath(cue.ParsePath("known_to_profiles")).Decode(&point.KnownProfiles); err != nil {
			return err
		}
		if err := v.LookupPath(cue.ParsePath("access_profiles")).Decode(&point.AccessProfiles); err != nil {
			return err
		}
		m.IssuePoints[point.ID] = point
		return nil
	}); err != nil {
		return m, err
	}
	props, err := level.LookupPath(cue.ParsePath("props")).List()
	if err != nil {
		return m, err
	}
	for props.Next() {
		p := props.Value()
		def := world.LookupPath(cue.MakePath(cue.Str("prop_defs"), cue.Str(readString(p, "def"))))
		volume := readInt(def, "container.capacity_ml")
		if volume < 1 {
			continue
		}
		var at inv.Cell
		if err := p.LookupPath(cue.ParsePath("at")).Decode(&at); err != nil {
			return m, err
		}
		id := storageID("prop/" + readString(p, "id"))
		m.Stores[id] = inv.Store{ID: id, Name: readString(def, "name"), Kind: "container", Anchor: inv.Anchor{Kind: "world", Level: levelID, At: at}, Capacity: inv.Capacity{Mass: 9000000000000000, Volume: volume, Stacks: m.MaxItems}, Owner: readString(p, "owner"), Locked: p.LookupPath(cue.ParsePath("lock")).Exists()}
	}
	placements, err := level.LookupPath(cue.ParsePath("placements")).List()
	if err != nil {
		return m, err
	}
	for placements.Next() {
		p := placements.Value()
		src := inv.Source{ID: levelID + "/" + readString(p, "id"), Definition: readString(p, "content.item"), Quantity: readInt(p, "content.qty"), Condition: int64(math.Round(readFloat(p, "content.condition", 1) * 1000000)), Owner: readString(p, "owner"), Hidden: readString(p, "visibility") == "hidden"}
		src.ForSale, _ = p.LookupPath(cue.ParsePath("for_sale")).Bool()
		where := p.LookupPath(cue.ParsePath("where"))
		switch {
		case where.LookupPath(cue.ParsePath("at")).Exists():
			src.Location = inv.Location{Kind: "ground", Level: levelID}
			if err := where.LookupPath(cue.ParsePath("at")).Decode(&src.Location.At); err != nil {
				return m, err
			}
		case readString(where, "prop") != "":
			src.Location = inv.Location{Kind: "store", Store: storageID("prop/" + readString(where, "prop"))}
		case readString(where, "storage") != "":
			src.Location = inv.Location{Kind: "store", Store: storageID(readString(where, "storage"))}
		case readString(where, "actor") != "":
			src.Location = inv.Location{Kind: "store", Store: inv.ActorStore(readString(where, "actor"))}
		case readString(where, "inside") != "":
			src.Location = inv.Location{Kind: "store", Store: inv.ItemStore(inv.InstanceID(levelID+"/"+readString(where, "inside"), 0, 0))}
		default:
			return m, fmt.Errorf("placement %s has no supported location", src.ID)
		}
		if readString(p, "content.kind") == "loot" {
			table := world.LookupPath(cue.MakePath(cue.Str("loot_tables"), cue.Str(readString(p, "content.table"))))
			src.Rolls = int(readInt(table, "rolls"))
			src.NothingWeight = int64(math.Round(readFloat(table, "nothing_weight", 0) * 1000000))
			entries, err := table.LookupPath(cue.ParsePath("entries")).List()
			if err != nil {
				return m, err
			}
			for entries.Next() {
				e := entries.Value()
				src.Loot = append(src.Loot, inv.Loot{Definition: readString(e, "item"), Weight: int64(math.Round(readFloat(e, "weight", 0) * 1000000)), Min: readInt(e, "qty.min"), Max: readInt(e, "qty.max"), ConditionMin: int64(math.Round(readFloat(e, "condition.min", 1) * 1000000)), ConditionMax: int64(math.Round(readFloat(e, "condition.max", 1) * 1000000))})
			}
			if len(src.Loot) == 0 {
				return m, fmt.Errorf("empty loot source %s", src.ID)
			}
		}
		m.Sources = append(m.Sources, src)
	}
	fills, _ := level.LookupPath(cue.ParsePath("fills")).List()
	for fills.Next() {
		kind := readString(fills.Value(), "kind")
		if kind == "stalls" || kind == "clutter" {
			return m, fmt.Errorf("inventory for fill %s must be materialized before loading this level", readString(fills.Value(), "id"))
		}
	}

	// Life equipment stores are physical inventory at their declared map coordinates.
	if life := world.LookupPath(cue.ParsePath("life")); life.Exists() {
		var data struct {
			Locations map[string]struct {
				Terrain []string `json:"terrain"`
			} `json:"locations"`
			Maintenance struct {
				Assets []struct {
					ID        string       `json:"id"`
					Name      string       `json:"name"`
					Level     string       `json:"level"`
					At        inv.Cell     `json:"at"`
					Part      string       `json:"part_definition"`
					Spares    int          `json:"initial_spares"`
					Condition int64        `json:"initial_condition_ppm"`
					Capacity  inv.Capacity `json:"storage_capacity"`
				}
			} `json:"maintenance"`
		}
		var lifeErr error
		if len(resolvedLife) > 0 && len(resolvedLife[0]) > 0 {
			lifeErr = json.Unmarshal(resolvedLife[0], &data)
		} else {
			lifeErr = life.Decode(&data)
		}
		if lifeErr != nil {
			return m, lifeErr
		}
		for id, l := range data.Locations {
			if len(l.Terrain) > 0 {
				m.Levels[id] = inv.Cell{X: len(l.Terrain[0]), Y: len(l.Terrain)}
			}
		}
		for _, a := range data.Maintenance.Assets {
			if _, ok := m.Definitions[a.Part]; !ok {
				return m, fmt.Errorf("unknown maintenance part %s", a.Part)
			}
			for _, kind := range []string{"spares", "installed", "retired"} {
				id := "maintenance/" + a.ID + "/" + kind
				if _, exists := m.Stores[id]; exists {
					return m, fmt.Errorf("duplicate maintenance store %s", id)
				}
				m.Stores[id] = inv.Store{ID: id, Name: a.Name + " · " + kind, Kind: "container", Anchor: inv.Anchor{Kind: "world", Level: a.Level, At: a.At}, Capacity: a.Capacity}
				quantity := int64(0)
				condition := int64(1000000)
				if kind == "spares" {
					quantity = int64(a.Spares)
				}
				if kind == "installed" {
					quantity = 1
					condition = a.Condition
				}
				if quantity > 0 {
					m.Sources = append(m.Sources, inv.Source{ID: id, Definition: a.Part, Quantity: quantity, Condition: condition, Location: inv.Location{Kind: "store", Store: id}})
				}
			}
		}
	}
	// Commerce stock is finite initial inventory, separate from its movement schedule.
	for path, target := range map[string]any{"deliveries": &m.Deliveries, "shopfronts": &m.Shopfronts} {
		if v := policy.LookupPath(cue.ParsePath(path)); v.Exists() {
			if err := v.Decode(target); err != nil {
				return m, err
			}
		}
	}
	var businessStores []inv.Store
	if v := policy.LookupPath(cue.ParsePath("business_stores")); v.Exists() {
		if err := decodeRowsStrict(v, &businessStores); err != nil {
			return m, fmt.Errorf("business_stores: %w", err)
		}
	}
	for _, st := range businessStores {
		if _, exists := m.Stores[st.ID]; exists {
			return m, fmt.Errorf("duplicate business storage %s", st.ID)
		}
		m.Stores[st.ID] = st
	}
	var businessStock []inv.Source
	if v := policy.LookupPath(cue.ParsePath("business_stock")); v.Exists() {
		if err := decodeRowsStrict(v, &businessStock); err != nil {
			return m, fmt.Errorf("business_stock: %w", err)
		}
	}
	m.Sources = append(m.Sources, businessStock...)
	if err := chestModel(&m, policy); err != nil {
		return m, err
	}
	sort.Slice(m.Sources, func(i, j int) bool { return m.Sources[i].ID < m.Sources[j].ID })
	if _, err := inv.New(m, 425); err != nil {
		return m, fmt.Errorf("inventory initial state: %w", err)
	}
	return m, nil
}

// decodeRowsStrict decodes a list of initial stock or stores refusing a field the runtime row has no place for, and names
// the row: a misspelt field (16.11: `condition` for `condition_ppm`) was lost silently and every commerce item started at
// condition 0.
func decodeRowsStrict[T any](v cue.Value, out *[]T) error {
	raw, err := v.MarshalJSON()
	if err != nil {
		return err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return err
	}
	*out = make([]T, 0, len(rows))
	for i, row := range rows {
		var id struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(row, &id)
		var one T
		d := json.NewDecoder(bytes.NewReader(row))
		d.DisallowUnknownFields()
		if err := d.Decode(&one); err != nil {
			return fmt.Errorf("row %d %q: %w", i, id.ID, err)
		}
		*out = append(*out, one)
	}
	return nil
}

// Equipment may only promise modifiers supported by the world's active simulation.
func validateInventoryDress(c *Compiled) error {
	policy := c.Inventory.Dress
	if policy == nil {
		return nil
	}
	consumers, err := heroFileConsumers(c)
	if err != nil {
		return err
	}
	if !consumers["step_loudness"] {
		return fmt.Errorf("world.inventory.dress: weight has no step loudness consumer")
	}
	sources := make(map[string]inv.Source, len(c.Inventory.Sources))
	for _, source := range c.Inventory.Sources {
		sources[source.ID] = source
	}
	for scenario, initialBelt := range policy.InitialBelt {
		if len(initialBelt) > policy.Belt.Stacks {
			return fmt.Errorf("%s: initial belt exceeds its capacity", scenario)
		}
		seen := map[string]bool{}
		for _, id := range initialBelt {
			source, ok := sources[id]
			if !ok || seen[id] || source.Owner != "char.hero" || source.Quantity != 1 || source.Definition == "" {
				return fmt.Errorf("%s: initial belt requires a unique fixed hero item source %s", scenario, id)
			}
			seen[id] = true
		}
	}
	slots := map[string]bool{}
	for _, slot := range policy.Slots {
		if slots[slot.ID] {
			return fmt.Errorf("world.inventory.dress: duplicate slot %s", slot.ID)
		}
		slots[slot.ID] = true
	}
	if len(slots) != 10 {
		return fmt.Errorf("world.inventory.dress: expected ten body slots")
	}
	for id, d := range c.Inventory.Definitions {
		if _, _, ok := c.Crafting.PartOf(id); ok {
			d.Purpose = "component"
			c.Inventory.Definitions[id] = d
		}
		if d.Purpose == "" {
			return fmt.Errorf("%s: missing inventory purpose", id)
		}
		if d.EquipSlot != "" && !slots[d.EquipSlot] {
			return fmt.Errorf("%s: unknown equipment slot %s", id, d.EquipSlot)
		}
		if d.EquipSlot == "" && (d.StepLoudness != 0 || d.Visibility != 0 || d.ShowsCaste != "") {
			return fmt.Errorf("%s: clothing effects require an equipment slot", id)
		}
		if d.StepLoudness != 0 && !consumers["step_loudness"] {
			return fmt.Errorf("%s: step loudness has no consumer", id)
		}
		if (d.Visibility != 0 || d.ShowsCaste != "") && !consumers["visibility"] {
			return fmt.Errorf("%s: visible clothing has no recognition consumer", id)
		}
	}
	return nil
}

// chestModel: the chest policy and the containers of the world (inventory_chest.cue). A container is an ordinary store of kind
// "container" anchored at a cell of its level; what it holds is ordinary initial stock; the chest policy adds only who may open
// it, what opens the lock and how «take all» goes.
func chestModel(m *inv.Model, policy cue.Value) error {
	chest := policy.LookupPath(cue.ParsePath("chest"))
	if !chest.Exists() {
		return nil
	}
	var data struct {
		TakeAP  int `json:"take_ap"`
		PutAP   int `json:"put_ap"`
		OpenFor struct {
			Own     bool `json:"own"`
			Unowned bool `json:"unowned"`
			Foreign bool `json:"foreign"`
		} `json:"open_for"`
		TakeAll struct {
			OnMisfit string `json:"on_misfit"`
		} `json:"take_all"`
		Bag struct {
			Open    bool `json:"open"`
			Take    bool `json:"take"`
			PutDown struct {
				Floor bool `json:"floor"`
				Shelf bool `json:"shelf"`
			} `json:"put_down"`
			FloorThings int `json:"floor_things_per_cell"`
		} `json:"bag"`
		Bags map[string]struct {
			Level     string `json:"level"`
			At        inv.Cell
			Item      string  `json:"item"`
			Owner     string  `json:"owner"`
			Condition float64 `json:"condition"`
			Contents  []struct {
				Item      string  `json:"item"`
				Qty       int64   `json:"qty"`
				Condition float64 `json:"condition"`
				Owner     string  `json:"owner"`
			} `json:"contents"`
		} `json:"bags"`
		Containers map[string]struct {
			Level    string `json:"level"`
			At       inv.Cell
			Name     string `json:"name"`
			Owner    string `json:"owner"`
			Locked   bool   `json:"locked"`
			KeyItem  string `json:"key_item"`
			Capacity struct {
				Volume int64 `json:"volume_ml"`
				Stacks int   `json:"stacks"`
			} `json:"capacity"`
			Contents []struct {
				Item      string  `json:"item"`
				Qty       int64   `json:"qty"`
				Condition float64 `json:"condition"`
				Owner     string  `json:"owner"`
			} `json:"contents"`
		} `json:"containers"`
	}
	raw, err := chest.MarshalJSON()
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return err
	}
	if data.OpenFor.Foreign {
		return fmt.Errorf("world.inventory.chest.open_for.foreign: someone else's container is never offered")
	}
	if m.Dress == nil {
		return fmt.Errorf("world.inventory.chest: the chest is a mode of the dress screen; world.inventory.dress is required")
	}
	m.Chest = &inv.ChestPolicy{TakeAP: data.TakeAP, PutAP: data.PutAP, OwnOpens: data.OpenFor.Own, FreeOpens: data.OpenFor.Unowned,
		OnMisfit: data.TakeAll.OnMisfit, Containers: map[string]inv.ChestContainer{},
		Bag: inv.BagPolicy{Open: data.Bag.Open, Take: data.Bag.Take, Floor: data.Bag.PutDown.Floor, Shelf: data.Bag.PutDown.Shelf, FloorThings: data.Bag.FloorThings}}
	if data.Bag.FloorThings < 0 || (data.Bag.PutDown.Floor && data.Bag.FloorThings < 1) {
		return fmt.Errorf("world.inventory.chest.bag.floor_things_per_cell must be at least 1 when a bag may be put on the floor")
	}
	names := make([]string, 0, len(data.Containers))
	for name := range data.Containers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		c := data.Containers[name]
		id := c.Level + "/chest/" + name
		if _, exists := m.Stores[id]; exists {
			return fmt.Errorf("duplicate chest store %s", id)
		}
		m.Stores[id] = inv.Store{ID: id, Name: c.Name, Kind: "container", Anchor: inv.Anchor{Kind: "world", Level: c.Level, At: c.At},
			Capacity: inv.Capacity{Mass: 9000000000000000, Volume: c.Capacity.Volume, Stacks: c.Capacity.Stacks}, Owner: c.Owner, Locked: c.Locked}
		m.Chest.Containers[id] = inv.ChestContainer{KeyItem: c.KeyItem}
		for n, line := range c.Contents {
			if _, ok := m.Definitions[line.Item]; !ok {
				return fmt.Errorf("%s: unknown item %s", id, line.Item)
			}
			m.Sources = append(m.Sources, inv.Source{ID: fmt.Sprintf("%s/%d", id, n), Definition: line.Item, Quantity: line.Qty,
				Condition: int64(math.Round(line.Condition * 1000000)), Owner: line.Owner, Location: inv.Location{Kind: "store", Store: id}, Level: c.Level})
		}
	}
	bagNames := make([]string, 0, len(data.Bags))
	for name := range data.Bags {
		bagNames = append(bagNames, name)
	}
	sort.Strings(bagNames)
	for _, name := range bagNames {
		b := data.Bags[name]
		d, ok := m.Definitions[b.Item]
		if !ok || d.ContainerVolume < 1 {
			return fmt.Errorf("world.inventory.chest.bags.%s: %s is no container item", name, b.Item)
		}
		id := b.Level + "/chest/bag/" + name
		condition := b.Condition
		if condition <= 0 {
			condition = 1
		}
		// the bag is one fixed instance on the floor; its things are initial stock of the bag's own store (item/<instance>)
		m.Sources = append(m.Sources, inv.Source{ID: id, Definition: b.Item, Quantity: 1, Condition: int64(math.Round(condition * 1000000)), Owner: b.Owner,
			Location: inv.Location{Kind: "ground", Level: b.Level, At: b.At}, Level: b.Level})
		for n, line := range b.Contents {
			if _, ok := m.Definitions[line.Item]; !ok {
				return fmt.Errorf("%s: unknown item %s", id, line.Item)
			}
			m.Sources = append(m.Sources, inv.Source{ID: fmt.Sprintf("%s/%d", id, n), Definition: line.Item, Quantity: line.Qty,
				Condition: int64(math.Round(line.Condition * 1000000)), Owner: line.Owner,
				Location: inv.Location{Kind: "store", Store: inv.ItemStore(inv.InstanceID(id, 0, 0))}, Level: b.Level})
		}
	}
	return nil
}
