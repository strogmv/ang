// Package servicerepos says which repositories a service implementation
// holds. The emitter gives <Service>Impl one field per entity listed here,
// and the normalize phase gives each such entity a repository (port,
// adapters, wiring), so the two cannot disagree.
package servicerepos

import (
	"sort"
	"strings"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/pkg/names"
)

// Entities lists, sorted, the entities whose repositories the operations of
// s reach: their sources, the source of repo.* / db.* steps, list.Enrich
// lookups, AuditLog for audit.Log, User for auth.RequireRole, the source of
// entity.PatchValidated with a unique field, and s.<X>Repo in their Go.
// DTOs are left out.
func Entities(s normalizer.Service, entities []normalizer.Entity) []string {
	dtoEntities := make(map[string]bool, len(entities))
	for _, ent := range entities {
		if dto, ok := ent.Metadata["dto"].(bool); ok && dto {
			dtoEntities[ent.Name] = true
		}
	}

	unique := make(map[string]bool)
	var res []string

	var scanSteps func([]normalizer.FlowStep)
	scanSteps = func(steps []normalizer.FlowStep) {
		for _, step := range steps {
			if strings.HasPrefix(step.Action, "repo.") || strings.HasPrefix(step.Action, "db.") {
				if src, ok := step.Args["source"].(string); ok && src != "" && !unique[src] && !dtoEntities[src] {
					unique[src] = true
					res = append(res, src)
				}
			}
			if step.Action == "list.Enrich" {
				if src, ok := step.Args["lookupSource"].(string); ok && src != "" && !unique[src] && !dtoEntities[src] {
					unique[src] = true
					res = append(res, src)
				}
			}
			// audit.Log requires AuditLog repository
			if step.Action == "audit.Log" {
				if !unique["AuditLog"] && !dtoEntities["AuditLog"] {
					unique["AuditLog"] = true
					res = append(res, "AuditLog")
				}
			}
			// auth.RequireRole requires User repository
			if step.Action == "auth.RequireRole" {
				if !unique["User"] && !dtoEntities["User"] {
					unique["User"] = true
					res = append(res, "User")
				}
			}
			// entity.PatchValidated may require repository for unique checks
			if step.Action == "entity.PatchValidated" {
				hasUnique := false
				if fields, ok := step.Args["fields"].(map[string]map[string]string); ok {
					for _, cfg := range fields {
						if strings.TrimSpace(cfg["unique"]) != "" {
							hasUnique = true
							break
						}
					}
				}
				if hasUnique {
					repoEntity := ""
					if src, ok := step.Args["source"].(string); ok {
						repoEntity = strings.TrimSpace(src)
					}
					if repoEntity != "" && !unique[repoEntity] && !dtoEntities[repoEntity] {
						unique[repoEntity] = true
						res = append(res, repoEntity)
					}
				}
			}
			if v, ok := step.Args["_do"].([]normalizer.FlowStep); ok {
				scanSteps(v)
			}
			if v, ok := step.Args["_ifNew"].([]normalizer.FlowStep); ok {
				scanSteps(v)
			}
			if v, ok := step.Args["_ifExists"].([]normalizer.FlowStep); ok {
				scanSteps(v)
			}
			if v, ok := step.Args["_then"].([]normalizer.FlowStep); ok {
				scanSteps(v)
			}
			if v, ok := step.Args["_else"].([]normalizer.FlowStep); ok {
				scanSteps(v)
			}
			if v, ok := step.Args["_default"].([]normalizer.FlowStep); ok {
				scanSteps(v)
			}
			if cases, ok := step.Args["_cases"].(map[string][]normalizer.FlowStep); ok {
				for _, branch := range cases {
					scanSteps(branch)
				}
			}
		}
	}

	for _, m := range s.Methods {
		for _, src := range m.Sources {
			if src.Entity == "" || unique[src.Entity] || dtoEntities[src.Entity] {
				continue
			}
			unique[src.Entity] = true
			res = append(res, src.Entity)
		}
		scanSteps(m.Flow)
	}

	// Repositories the operations' Go reaches (impl code, logic.Call funcs):
	// s.RunCandidateRepo needs the field whether or not an operation lists
	// RunCandidate in sources.
	entityByGoName := make(map[string]string, len(entities))
	for _, ent := range entities {
		if !dtoEntities[ent.Name] {
			entityByGoName[names.ToGoName(ent.Name)] = ent.Name
		}
	}
	for _, m := range s.Methods {
		for _, goName := range normalizer.GoRepoReferences(normalizer.MethodCodeText(m)) {
			ent, ok := entityByGoName[goName]
			if !ok || unique[ent] {
				continue
			}
			unique[ent] = true
			res = append(res, ent)
		}
	}

	sort.Strings(res)
	return res
}
