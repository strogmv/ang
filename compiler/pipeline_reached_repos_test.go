package compiler_test

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler"
	"github.com/strogmv/ang/compiler/emitter"
)

// reachedReposDomain: three entities, none of them listed in cue/repo or in
// an architecture service; a DTO that is never a repository.
const reachedReposDomain = `package domain

Account: {
	id:    string
	email: string
}

Ticket: {
	id:    string
	title: string
}

AuditLog: {
	id:     string
	action: string
}

QuoteView: {
	@dto(only="true")
	total: float
}
`

const reachedReposAPI = `package api

// sources + repo.Find
GetAccount: {
	service: "accounts"
	input: {id: string}
	output: {email: string}
	sources: {account: {kind: "sql", entity: "Account"}}
	flow: [
		{action: "repo.Find", source: "Account", input: "req.ID", output: "account", error: "Not found"},
		{action: "mapping.Assign", to: "resp.Email", value: "account.Email"},
	]
}

// Go reaching s.TicketRepo, and audit.Log (AuditLog)
CloseTicket: {
	service: "accounts"
	input: {id: string}
	output: {ok: bool}
	flow: [
		{action: "logic.Call", func: "s.TicketRepo.Delete", args: ["ctx", "req.ID"]},
		{action: "audit.Log", event: "ticket.closed", actorId: "req.ID", targetId: "req.ID"},
		{action: "mapping.Assign", to: "resp.Ok", value: "true"},
	]
}
`

// An entity an operation reaches — sources, a repo.* step, s.XRepo in its Go,
// audit.Log — without an entry in cue/repo or an architecture service got a
// service field XRepo port.XRepository but no port.XRepository and no
// adapter: go build failed with "undefined: port.AccountRepository" while
// validate was silent (backlog 72). Such an entity gets its repository like
// one listed in cue/repo.
func TestPipelineGivesEveryReachedEntityARepository(t *testing.T) {
	basePath := t.TempDir()
	for rel, text := range map[string]string{"domain/accounts.cue": reachedReposDomain, "api/accounts.cue": reachedReposAPI} {
		path := filepath.Join(basePath, "cue", rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entities, services, endpoints, repos, events, bizErrors, schedules, _, scopes, err := compiler.RunPipeline(basePath)
	if err != nil {
		t.Fatalf("RunPipeline: %v", err)
	}
	var repoEntities []string
	for _, r := range repos {
		repoEntities = append(repoEntities, r.Entity)
	}
	sort.Strings(repoEntities)
	if got := strings.Join(repoEntities, ","); got != "Account,AuditLog,Ticket" {
		t.Fatalf("repositories = %s, want Account,AuditLog,Ticket", got)
	}

	schema, err := compiler.ConvertAndTransform(entities, services, events, bizErrors, endpoints, scopes, repos,
		normalizer.ConfigDef{}, nil, nil, schedules, nil, normalizer.ProjectDef{})
	if err != nil {
		t.Fatalf("ConvertAndTransform: %v", err)
	}
	outDir := t.TempDir()
	em := emitter.New(outDir, filepath.Join(outDir, "frontend"), filepath.Join("templates"))
	em.GoModule = "example.com/test"
	for name, emit := range map[string]func() error{
		"service":    func() error { return em.EmitServiceFromIR(schema) },
		"impl":       func() error { return em.EmitServiceImplFromIR(schema, nil) },
		"repository": func() error { return em.EmitRepositoryFromIR(schema) },
		"postgres":   func() error { return em.EmitPostgresRepoFromIR(schema) },
	} {
		if err := emit(); err != nil {
			t.Fatalf("emit %s: %v", name, err)
		}
	}

	// Every repository field of the implementation has its port and adapter.
	var impl string
	matches, _ := filepath.Glob(filepath.Join(outDir, "internal", "service", "*.go"))
	for _, m := range matches {
		b, _ := os.ReadFile(m)
		if strings.Contains(string(b), "type AccountsImpl struct") {
			impl = string(b)
		}
	}
	fields := regexp.MustCompile(`(?m)^\t(\w+)Repo\s+port\.(\w+)Repository$`).FindAllStringSubmatch(impl, -1)
	if len(fields) != 3 {
		t.Fatalf("AccountsImpl repository fields = %v, want 3:\n%s", fields, impl)
	}
	for _, f := range fields {
		port, err := os.ReadFile(filepath.Join(outDir, "internal", "port", strings.ToLower(f[2])+"repository.go"))
		if err != nil || !strings.Contains(string(port), "type "+f[2]+"Repository interface") {
			t.Errorf("AccountsImpl.%sRepo has no port.%sRepository: %v", f[1], f[2], err)
		}
		adapters, _ := filepath.Glob(filepath.Join(outDir, "internal", "adapter", "repository", "postgres", "*.go"))
		found := false
		for _, a := range adapters {
			if b, _ := os.ReadFile(a); strings.Contains(string(b), "func New"+f[2]+"Repository(") {
				found = true
			}
		}
		if !found {
			t.Errorf("no postgres.New%sRepository among %v", f[2], adapters)
		}
	}
}
