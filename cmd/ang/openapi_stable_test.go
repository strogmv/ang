package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Item 85 of docs/tech-debt-backlog.md: `ang openapi` (and `ang build
// --openapi`) wrote api/openapi.yaml from the normalizer's types, the build's
// OpenAPI step from the IR: paths in another order, an open struct
// (`{...}`) an object in one and any value in the other, no compiler hash.
// All three write one document now.
func TestOpenAPICommandWritesWhatTheBuildWrites(t *testing.T) {
	projectDir := filepath.Join(t.TempDir(), "stable-app")
	if err := initFromTemplate(initTemplateOptions{
		TemplateName: "saas",
		TargetDir:    projectDir,
		ProjectName:  "stable-app",
		Lang:         "go",
		DB:           "postgres",
		ModulePath:   "github.com/example/stable-app",
		Force:        true,
	}); err != nil {
		t.Fatal(err)
	}
	repoRoot, _ := filepath.Abs("../..")
	writeTestFile(t, filepath.Join(projectDir, "go.mod"), "module github.com/example/stable-app\n\ngo 1.25\n\nreplace github.com/strogmv/ang => "+repoRoot+"\n")
	writeTestFile(t, filepath.Join(projectDir, "cue", "api", "stable.cue"), `package api

HTTP: {
	WatchTenant: {method: "WS", path: "/ws/tenants/{tenantId}", auth: {type: "jwt"}}
	GetTenantSettings: {method: "GET", path: "/tenants/{tenantId}/settings"}
	AddTenantNote: {method: "POST", path: "/tenants/{tenantId}/notes"}
}

WatchTenant: {
	service: "auth"
	input: {tenantID: string}
	output: {}
}

GetTenantSettings: {
	service: "auth"
	input: {tenantID: string}
	output: {settings: {...}, flags: [...string]}
}

AddTenantNote: {
	service: "auth"
	input: {tenantID: string, note: string, meta?: {...}}
	output: {ok: bool}
}
`)
	build := []string{projectDir, "--mode=in_place", "--backend-dir=.", "--skip-go-verify", "--skip-frontend"}
	if err := runBuild(build); err != nil {
		t.Fatalf("build: %v", err)
	}
	contract := filepath.Join(projectDir, "api", "openapi.yaml")
	built, err := os.ReadFile(contract)
	if err != nil {
		t.Fatal(err)
	}

	printed := captureStdout(t, func() { runOpenAPI([]string{"--stdout", projectDir}) })
	if printed != string(built) {
		t.Errorf("`ang openapi` differs from `ang build`:\n%s", firstDifference(string(built), printed))
	}

	if err := runBuild(append(build, "--openapi")); err != nil {
		t.Fatalf("build --openapi: %v", err)
	}
	again, err := os.ReadFile(contract)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(built) {
		t.Errorf("`ang build --openapi` rewrote the contract:\n%s", firstDifference(string(built), string(again)))
	}
}

// firstDifference shows the first line two documents differ on.
func firstDifference(a, b string) string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return "line " + strconv.Itoa(i+1) + ":\n  build:   " + x + "\n  command: " + y
		}
	}
	return "(same lines, different bytes)"
}
