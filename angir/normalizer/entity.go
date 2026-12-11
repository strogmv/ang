package normalizer

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"cuelang.org/go/cue"
)

// ExtractEntities scans a CUE value and extracts struct definitions (starting with #).
func (n *Normalizer) ExtractEntities(val cue.Value) ([]Entity, error) {
	if !val.Exists() || val.IncompleteKind() == cue.BottomKind {
		return nil, nil
	}
	var entities []Entity

	iter, err := val.Fields(cue.All())
	if err != nil {
		return nil, err
	}

	for iter.Next() {
		label := iter.Selector().String()
		value := iter.Value()

		if strings.HasPrefix(label, "#") {
			if strings.HasSuffix(label, "Service") || strings.HasSuffix(label, "API") || label == "#AppConfig" || label == "#RBAC" {
				continue
			}
			label = strings.TrimPrefix(label, "#")
		}
		if strings.HasSuffix(label, "Service") || strings.HasSuffix(label, "API") || label == "AppConfig" || label == "RBAC" {
			continue
		}
		if strings.HasPrefix(label, "_") {
			continue
		}
		entity, err := n.parseEntity(label, value)
		if err != nil {
			return nil, fmt.Errorf("failed to parse entity %s: %w", label, err)
		}
		if err := rejectNullableFields(entity); err != nil {
			return nil, err
		}
		entities = append(entities, entity)
	}

	return entities, nil
}

// entityMetadataLabels are the fields a domain entity reads as its metadata,
// not as data.
var entityMetadataLabels = map[string]bool{
	"fsm": true, "indexes": true, "methods": true, "owner": true, "root": true, "owns": true,
	"bounded_context": true, "boundedContext": true, "read_model": true, "readModel": true, "refreshOn": true,
}

func (n *Normalizer) parseEntity(name string, val cue.Value) (Entity, error) {
	return n.parseEntityOf(name, val, false)
}

// parseOperationType reads an operation's input or output, or a cue/api
// definition used as a field type: every field is data, whatever its name.
// The names a domain entity reads as its metadata (owner, root, owns,
// methods, fsm, indexes, bounded_context, read_model, refreshOn, ddl) and the
// `fields:` container are entity syntax; in an operation type they vanished
// without a word, and a struct-valued `fields:` replaced the whole type
// (backlog 59). Attributes (@owner, @dto, …) are read as for an entity.
func (n *Normalizer) parseOperationType(name string, val cue.Value) (Entity, error) {
	return n.parseEntityOf(name, val, true)
}

func (n *Normalizer) parseEntityOf(name string, val cue.Value, operationType bool) (Entity, error) {
	// entityField looks up a field an entity reads as metadata. An operation
	// type has none (its fields of those names are data): it gets the value
	// of a path no CUE struct has, which does not exist.
	entityField := func(label string) cue.Value {
		if operationType {
			return val.LookupPath(cue.MakePath(cue.Def("#ang_operation_type_has_no_metadata")))
		}
		return val.LookupPath(cue.ParsePath(label))
	}
	description, _ := val.LookupPath(cue.ParsePath("description")).String()
	entityVal := val
	entity := Entity{
		Name:        name,
		Description: description,
		Fields:      []Field{},
		Metadata:    map[string]any{},
		Source:      formatPos(val),
	}

	// 1. Explicit owner via "owner" field
	if owner, err := entityField("owner").String(); err == nil && owner != "" {
		entity.Owner = owner
	}

	// 2. Explicit owner via @owner attribute
	for _, attr := range val.Attributes(cue.ValueAttr | cue.FieldAttr | cue.DeclAttr) {
		if attr.Name() != "owner" {
			continue
		}
		if s, found, _ := attr.Lookup(0, ""); found {
			entity.Owner = s
			break
		}
	}

	// 3. Deduction from file name if owner is missing
	if entity.Owner == "" {
		if pos := val.Pos(); pos.IsValid() {
			file := pos.Filename()
			base := filepath.Base(file)
			owner := strings.TrimSuffix(base, filepath.Ext(base))
			// Special cases for common shared entities
			if owner == "domain" || owner == "types" || owner == "common" || owner == "entities" {
				entity.Owner = "" // Shared/Universal
			} else {
				entity.Owner = owner
			}
		}
	}

	// Bounded context source of truth:
	// 1) @bounded_context("tender")
	// 2) bounded_context: "tender"
	// 3) inferred from owner/file as fallback
	for _, attr := range val.Attributes(cue.ValueAttr | cue.FieldAttr | cue.DeclAttr) {
		if attr.Name() != "bounded_context" && attr.Name() != "boundedContext" {
			continue
		}
		if s, found, _ := attr.Lookup(0, ""); found {
			entity.BoundedContext = strings.TrimSpace(strings.ToLower(s))
			break
		}
	}
	if entity.BoundedContext == "" {
		if bc, err := entityField("bounded_context").String(); err == nil {
			entity.BoundedContext = strings.TrimSpace(strings.ToLower(bc))
		}
	}
	if entity.BoundedContext == "" {
		if bc, err := entityField("boundedContext").String(); err == nil {
			entity.BoundedContext = strings.TrimSpace(strings.ToLower(bc))
		}
	}
	if entity.BoundedContext == "" {
		entity.BoundedContext = inferBoundedContext(entity.Owner)
	}

	// Aggregate ownership metadata:
	// 1) root: true
	// 2) owns: ["ChildEntityA", "ChildEntityB"]
	// 3) @aggregate(root=true, owns="A,B")
	if b, err := entityField("root").Bool(); err == nil {
		entity.AggregateRoot = b
	}
	if ownsVal := entityField("owns"); ownsVal.Exists() {
		switch ownsVal.IncompleteKind() {
		case cue.ListKind:
			list, _ := ownsVal.List()
			for list.Next() {
				if s, err := list.Value().String(); err == nil {
					s = strings.TrimSpace(s)
					if s != "" {
						entity.Owns = append(entity.Owns, s)
					}
				}
			}
		default:
			if s, err := ownsVal.String(); err == nil {
				s = strings.TrimSpace(s)
				if s != "" {
					entity.Owns = append(entity.Owns, s)
				}
			}
		}
	}
	if attr := val.Attribute("aggregate"); attr.Err() == nil {
		if v, found, _ := attr.Lookup(0, "root"); found {
			if b, err := strconv.ParseBool(v); err == nil {
				entity.AggregateRoot = b
			}
		}
		if v, found, _ := attr.Lookup(0, "owns"); found {
			for _, part := range strings.Split(v, ",") {
				part = strings.TrimSpace(part)
				if part != "" {
					entity.Owns = append(entity.Owns, part)
				}
			}
		}
	}
	if len(entity.Owns) > 0 {
		seenOwns := make(map[string]struct{}, len(entity.Owns))
		dedup := make([]string, 0, len(entity.Owns))
		for _, owned := range entity.Owns {
			if _, ok := seenOwns[owned]; ok {
				continue
			}
			seenOwns[owned] = struct{}{}
			dedup = append(dedup, owned)
		}
		entity.Owns = dedup
	}

	// 3b. GDPR policy via @gdpr attribute on entity.
	// Example: @gdpr(erasable=true, exportable=true, retention="2y", owner_field="userId")
	for _, attr := range val.Attributes(cue.ValueAttr | cue.FieldAttr | cue.DeclAttr) {
		if attr.Name() != "gdpr" {
			continue
		}
		policy := &GDPRPolicy{OwnerField: "userId"}
		if v, found, _ := attr.Lookup(0, "erasable"); found {
			if b, err := strconv.ParseBool(v); err == nil {
				policy.Erasable = b
			}
		}
		if v, found, _ := attr.Lookup(0, "exportable"); found {
			if b, err := strconv.ParseBool(v); err == nil {
				policy.Exportable = b
			}
		}
		if v, found, _ := attr.Lookup(0, "retention"); found && v != "" {
			policy.Retention = strings.Trim(v, `"`)
		}
		if v, found, _ := attr.Lookup(0, "owner_field"); found && v != "" {
			policy.OwnerField = strings.Trim(v, `"`)
		}
		entity.GDPRPolicy = policy
		break
	}

	// 4. Optional storage override via @storage attribute
	if attr := val.Attribute("storage"); attr.Err() == nil {
		if s, found, _ := attr.Lookup(0, ""); found && s != "" {
			entity.Metadata["storage"] = s
		}
	}

	// 5. The DTO marker: @dto(only="true") on the entity. A hidden
	// `_dto: true` field is no marker (CUE paths cannot name hidden fields);
	// LintEntityMarkers reports it.
	if attr := val.Attribute("dto"); attr.Err() == nil {
		if v, found, _ := attr.Lookup(0, "only"); found && v == "true" {
			entity.Metadata["dto"] = true
		}
	}

	// 6a. Shared architecture flag: @shared_arch or shared_arch: true in CUE.
	//     Marks entity as cross-service accessible (no ARCHITECTURE_VIOLATION).
	//     Set @shared_arch on the entity definition in cue/domain/*.cue.
	sharedArch := false
	for _, attr := range val.Attributes(cue.ValueAttr | cue.FieldAttr | cue.DeclAttr) {
		if attr.Name() != "shared_arch" {
			continue
		}
		sharedArch = true
		if reason, found, _ := attr.Lookup(0, "reason"); found {
			reason = strings.TrimSpace(reason)
			if reason != "" {
				entity.Metadata["shared_arch_reason"] = reason
			}
		}
		if ticket, found, _ := attr.Lookup(0, "ticket"); found {
			ticket = strings.TrimSpace(ticket)
			if ticket != "" {
				entity.Metadata["shared_arch_ticket"] = ticket
			}
		}
	}
	if b, err := entityField("shared_arch").Bool(); err == nil && b {
		sharedArch = true
	}
	if sharedVal := entityField("shared_arch"); sharedVal.Exists() && sharedVal.IncompleteKind() == cue.StructKind {
		if b, err := sharedVal.LookupPath(cue.ParsePath("enabled")).Bool(); err == nil && b {
			sharedArch = true
		}
		if reason, err := sharedVal.LookupPath(cue.ParsePath("reason")).String(); err == nil {
			reason = strings.TrimSpace(reason)
			if reason != "" {
				entity.Metadata["shared_arch_reason"] = reason
			}
		}
		if ticket, err := sharedVal.LookupPath(cue.ParsePath("ticket")).String(); err == nil {
			ticket = strings.TrimSpace(ticket)
			if ticket != "" {
				entity.Metadata["shared_arch_ticket"] = ticket
			}
		}
	}
	if reason, err := entityField("shared_arch_reason").String(); err == nil {
		reason = strings.TrimSpace(reason)
		if reason != "" {
			entity.Metadata["shared_arch_reason"] = reason
		}
	}
	if ticket, err := entityField("shared_arch_ticket").String(); err == nil {
		ticket = strings.TrimSpace(ticket)
		if ticket != "" {
			entity.Metadata["shared_arch_ticket"] = ticket
		}
	}
	if sharedArch {
		entity.Metadata["shared_arch"] = true
	}

	// 6. Read-model contract for ACL analytics projections.
	if rm := parseReadModelDef(val); rm != nil && !operationType {
		entity.ReadModel = rm
		entity.Metadata["read_model"] = true
	}

	// If entity has a 'fields' field, iterate that instead
	fieldsContainer := entityVal
	fieldsVal := entityField("fields")
	if fieldsVal.Exists() && fieldsVal.Kind() == cue.StructKind {
		fieldsContainer = fieldsVal
	}

	iter, err := fieldsContainer.Fields(cue.All())
	if err != nil {
		return entity, err
	}

	for iter.Next() {
		// A hidden field (_name) is not data: CUE does not export it. It
		// used to become a Go field: `_dto: true` gave 47 dealingi-back
		// structs a `DTO bool` field and the SDK a `dto: boolean`.
		if iter.Selector().LabelType() == cue.HiddenLabel {
			continue
		}
		fLabel := iter.Selector().String()
		fLabel = cleanName(fLabel)

		if !operationType && fLabel == "ddl" && isEntityDDLValue(iter.Value()) {
			continue
		}
		if !operationType && entityMetadataLabels[fLabel] {
			continue
		}

		val := iter.Value()
		if err := checkShadowedType(fLabel, val); err != nil {
			return entity, err
		}
		var defVal string

		dVal, _ := val.Default()
		if dVal.IsConcrete() && (dVal.IncompleteKind() != cue.StructKind && dVal.IncompleteKind() != cue.ListKind) {
			defVal = fmt.Sprint(dVal)
		}

		field := Field{
			Name:        fLabel,
			IsOptional:  iter.IsOptional(),
			Type:        n.detectType(fLabel, val),
			Default:     defVal,
			DB:          parseDBTags(val),
			ValidateTag: inferValidatorTags(fLabel, val),
			Constraints: extractConstraints(val),
			EnvVar:      parseEnvTag(val),
			UI:          parseUIHints(val),
			Source:      formatPos(val),
		}
		// Align TIMESTAMP/TIMESTAMPTZ columns with time.Time when detection fell back to string.
		if strings.EqualFold(field.Type, "string") && field.DB.Type != "" {
			if t := strings.ToUpper(field.DB.Type); strings.Contains(t, "TIMESTAMP") {
				field.Type = "time.Time"
			}
		}

		// Field level SkipDomain logic
		if fLabel == "ui" {
			field.SkipDomain = true
		}
		if attr := val.Attribute("dto"); attr.Err() == nil {
			if v, found, _ := attr.Lookup(0, "only"); found && v == "true" {
				field.SkipDomain = true
			}
		}

		if attr := val.Attribute("secret"); attr.Err() == nil {
			field.IsSecret = true
		} else if !strings.HasSuffix(name, "Request") && !strings.HasSuffix(name, "Response") {
			// Auto-detect secrets by field name only for domain entities,
			// not for operation input/output (Request/Response) where fields
			// like "password", "accessToken", "refreshToken" are part of the API contract.
			if strings.Contains(strings.ToLower(fLabel), "password") || strings.Contains(strings.ToLower(fLabel), "token") {
				field.IsSecret = true
			}
		}

		if attr := val.Attribute("managed"); attr.Err() == nil {
			if field.Metadata == nil {
				field.Metadata = make(map[string]any)
			}
			field.Metadata[FieldMetaManaged] = true
		}

		if err := applyNullable(&field, val); err != nil {
			return Entity{}, err
		}
		if attr := val.Attribute("pii"); attr.Err() == nil {
			field.IsPII = true
			if cls, found, _ := attr.Lookup(0, "classification"); found {
				if field.Metadata == nil {
					field.Metadata = make(map[string]any)
				}
				field.Metadata["pii_classification"] = cls
			}
		}

		if attr := val.Attribute("encrypt"); attr.Err() == nil {
			if field.Metadata == nil {
				field.Metadata = make(map[string]any)
			}
			mode := "randomized"
			if m, found, _ := attr.Lookup(0, "mode"); found {
				mode = m
			}
			field.Metadata["encrypt"] = mode
			if cs, found, _ := attr.Lookup(0, "client_side"); found && cs == "true" {
				field.Metadata["client_side_encryption"] = true
			}
		}

		if attr := val.Attribute("redact"); attr.Err() == nil {
			if field.Metadata == nil {
				field.Metadata = make(map[string]any)
			}
			field.Metadata["redact"] = true
		}

		// @gdpr("pii") — alias for @pii, also sets metadata["gdpr"]
		// @gdpr("sensitive") — alias for @secret, also sets metadata["gdpr"]
		// @gdpr("pii", retention="90d") — PII with per-field retention override
		if attr := val.Attribute("gdpr"); attr.Err() == nil {
			cls := ""
			if c, found, _ := attr.Lookup(0, ""); found {
				cls = c
			}
			if field.Metadata == nil {
				field.Metadata = make(map[string]any)
			}
			field.Metadata["gdpr"] = cls
			switch cls {
			case "pii":
				field.IsPII = true
			case "sensitive":
				field.IsSecret = true
			}
			if ret, found, _ := attr.Lookup(0, "retention"); found && ret != "" {
				field.Metadata["gdpr_retention"] = strings.Trim(ret, `"`)
			}
		}

		if attr := val.Attribute("image"); attr.Err() == nil {
			field.FileMeta = &FileMeta{Kind: "image", Thumbnail: true}
		} else if attr := val.Attribute("file"); attr.Err() == nil {
			kind := "auto"
			if k, found, _ := attr.Lookup(0, "kind"); found {
				kind = k
			}
			thumb := false
			if t, found, _ := attr.Lookup(0, "thumbnail"); found {
				if b, err := strconv.ParseBool(t); err == nil {
					thumb = b
				}
			}
			field.FileMeta = &FileMeta{Kind: kind, Thumbnail: thumb}
		}
		// The fields of every operation type — input, output, a cue/api
		// definition used as a field type — get inline types and domain
		// merges; a cue/domain entity only when named like one (backlog 89).
		if err := n.typeNestedField(nestedTypeOwner{name: exportName(name), dto: operationType || isDTOName(name), top: true}, fLabel, val, &field); err != nil {
			return entity, err
		}
		if strings.HasSuffix(name, "Request") {
			if _, err := parseQueryAttr(val, &field); err != nil {
				return entity, err
			}
			if err := parseHeaderAttr(val, &field); err != nil {
				return entity, err
			}
		}
		entity.Fields = append(entity.Fields, field)
	}

	// Parse FSM
	fsmVal := entityField("fsm")
	if fsmVal.Exists() {
		fsm := &FSM{
			States:      []string{},
			Transitions: make(map[string][]string),
		}

		if f, err := fsmVal.LookupPath(cue.ParsePath("field")).String(); err == nil {
			fsm.Field = strings.Trim(f, "")
		}

		statesVal := fsmVal.LookupPath(cue.ParsePath("states"))
		if statesVal.Exists() {
			list, _ := statesVal.List()
			for list.Next() {
				s, err := list.Value().String()
				if err != nil {
					continue
				}
				s = strings.TrimSpace(s)
				if s == "" {
					continue
				}
				fsm.States = append(fsm.States, s)
			}
		}

		trVal := fsmVal.LookupPath(cue.ParsePath("transitions"))
		if trVal.Exists() {
			switch trVal.IncompleteKind() {
			case cue.ListKind:
				list, _ := trVal.List()
				for list.Next() {
					tv := list.Value()
					fromState, err := tv.LookupPath(cue.ParsePath("from")).String()
					if err != nil {
						continue
					}
					toState, err := tv.LookupPath(cue.ParsePath("to")).String()
					if err != nil {
						continue
					}
					fromState = strings.TrimSpace(fromState)
					toState = strings.TrimSpace(toState)
					if fromState == "" || toState == "" {
						continue
					}
					fsm.Transitions[fromState] = append(fsm.Transitions[fromState], toState)
				}
			default:
				iter, _ := trVal.Fields()
				for iter.Next() {
					fromState := strings.TrimSpace(iter.Selector().String())
					var toStates []string
					list, _ := iter.Value().List()
					for list.Next() {
						s, err := list.Value().String()
						if err != nil {
							continue
						}
						toStates = append(toStates, strings.TrimSpace(s))
					}
					if fromState == "" || len(toStates) == 0 {
						continue
					}
					fsm.Transitions[fromState] = append(fsm.Transitions[fromState], toStates...)
				}
			}
		}
		entity.FSM = fsm
	}

	if !operationType {
		indexes, err := parseEntityIndexes(entityVal)
		if err != nil {
			return entity, err
		}
		entity.Indexes = indexes
	}

	checks, err := parseEntityChecks(val)
	if err != nil {
		return entity, err
	}
	entity.Checks = checks

	if !operationType {
		ddl, err := parseEntityDDL(entityVal)
		if err != nil {
			return entity, err
		}
		entity.DDL = ddl
	}

	queue, err := parseEntityQueue(val)
	if err != nil {
		return entity, err
	}
	entity.Queue = queue

	entity.UI = parseEntityUI(entityVal)

	override, err := parseEntityDBTable(val)
	if err != nil {
		return entity, err
	}
	entity.Table = TableName(entity.Name, override, n.TableNames)

	return entity, nil
}
