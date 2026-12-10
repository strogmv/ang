package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ledgerEntryCUE is an entity no cue/repo entry and no architecture service
// lists; the operations below reach it through sources, repo.* steps and
// s.LedgerEntryRepo in Go.
const ledgerEntryCUE = `package domain

LedgerEntry: {
	id:     string
	amount: int
	note?:  string
}
`

const ledgerOpsCUE = `package api

GetLedgerEntry: {
	service: "ledger"
	input: {id: string}
	output: {amount: int}
	sources: {entry: {kind: "sql", entity: "LedgerEntry"}}
	flow: [
		{action: "repo.Find", source: "LedgerEntry", input: "req.ID", output: "entry", error: "Not found"},
		{action: "mapping.Assign", to: "resp.Amount", value: "entry.Amount"},
	]
}

CountLedgerEntries: {
	service: "ledger"
	input: {}
	output: {count: int}
	impls: go: {
		code: """
			entries, err := s.LedgerEntryRepo.ListAll(ctx, 100, 0)
			if err != nil {
				return resp, err
			}
			resp.Count = len(entries)
			return resp, nil
			"""
	}
}
`

// The scaffold a new project starts from, plus an entity only its operations
// mention, compiles as a whole — cmd/server (the main template), adapters,
// services, the project's tests — offline, against the versions ANG pins.
// Before: build tests vetted single packages because cmd/server needed a
// module the local cache could lack (backlog 74); vetting it found that every
// project without e-mail templates imported a package ANG did not generate
// (internal/pkg/emailtemplates), and an entity reached without a cue/repo
// entry got a service field of a repository port nothing generated (72).
func TestScaffoldProjectCompilesWithAnEntityOnlyOperationsName(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and vets a generated project")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	projectDir := filepath.Join(t.TempDir(), "ledgerapp")
	if err := initFromTemplate(initTemplateOptions{
		TemplateName: "saas",
		TargetDir:    projectDir,
		ProjectName:  "ledgerapp",
		Lang:         "go",
		DB:           "postgres",
		ModulePath:   "github.com/example/ledgerapp",
		Force:        true,
	}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(projectDir, "cue", "domain", "ledger.cue"), ledgerEntryCUE)
	writeTestFile(t, filepath.Join(projectDir, "cue", "api", "ledger.cue"), ledgerOpsCUE)
	if err := runBuild([]string{projectDir, "--mode=in_place", "--backend-dir=.", "--skip-go-verify", "--skip-frontend"}); err != nil {
		t.Fatalf("build: %v", err)
	}
	port, err := os.ReadFile(filepath.Join(projectDir, "internal", "port", "ledgerentryrepository.go"))
	if err != nil || !strings.Contains(string(port), "type LedgerEntryRepository interface") {
		t.Fatalf("no port.LedgerEntryRepository: %v", err)
	}
	vetGeneratedPackagesOffline(t, projectDir, "github.com/example/ledgerapp", "./...")
}
