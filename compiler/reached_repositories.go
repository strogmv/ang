package compiler

import (
	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler/servicerepos"
)

// withReachedRepositories gives a repository to every entity an operation
// reaches (servicerepos.Entities: sources, repo.* steps, s.<X>Repo in Go, …)
// that neither cue/repo nor an architecture service lists, as if it were
// listed without finders. The service implementation holds a field for each
// such entity, so without one the generated code named port.XRepository
// that nothing generated (backlog 72). Names of no entity and DTOs get none:
// the flow checks report those.
func withReachedRepositories(services []normalizer.Service, entities []normalizer.Entity, repos []normalizer.Repository) []normalizer.Repository {
	known := make(map[string]bool, len(entities))
	for _, ent := range entities {
		if isDTO, _ := ent.Metadata["dto"].(bool); !isDTO {
			known[ent.Name] = true
		}
	}
	has := make(map[string]bool, len(repos))
	for _, r := range repos {
		has[r.Entity] = true
	}
	for _, svc := range services {
		for _, ent := range servicerepos.Entities(svc, entities) {
			if has[ent] || !known[ent] {
				continue
			}
			has[ent] = true
			repos = append(repos, normalizer.Repository{Name: ent + "Repository", Entity: ent})
		}
	}
	return repos
}
