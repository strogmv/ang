package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// rawGoScopeCUE is Go that the generated method used to break: names the
// template declared next to the code (err, the metrics' observeDone, the
// transaction's txErr) and the rewrites it applied to the code (`err :=` to
// `err =`, a variable l to slog, .ExternalId to .ExternalID, inside strings
// too).
const rawGoScopeCUE = `package api

RenameInvoice: {
	service: "billing"
	input: {id: string}
	output: {label: string, path: string}
	impls: go: {
		lang: "go"
		imports: ["strconv"]
		code: """
			// err of another type than the method's result
			err := strconv.Itoa(len(req.ID))
			type line struct {
				ExternalId string
				Name       string
			}
			l := line{ExternalId: "x-" + err, Name: "first"}
			observeDone := l.Name + "/" + l.ExternalId
			resp := port.RenameInvoiceResponse{Label: observeDone, Path: "$.data.userId"}
			return resp, nil
			"""
	}
}

ReissueInvoice: {
	service:       "billing"
	transactional: true
	input: {id: string}
	output: {ok: bool}
	impls: go: {
		lang: "go"
		imports: ["strconv"]
		code: """
			err := strconv.Itoa(len(req.ID))
			txErr := err != ""
			var resp port.ReissueInvoiceResponse
			resp.Ok = txErr
			return resp, nil
			"""
	}
}
`

// Item 11 of docs/tech-debt-backlog.md: impls: go: code is a block of its own
// and is not rewritten, so any Go name is legal in it. The generated service
// package must compile with operation metrics on (the template used to
// declare observeDone next to the code).
func TestRawGoCodeRunsInItsOwnScope(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	projectDir := filepath.Join(t.TempDir(), "rawgoapp")
	if err := initFromTemplate(initTemplateOptions{
		TemplateName: "saas",
		TargetDir:    projectDir,
		ProjectName:  "rawgoapp",
		Lang:         "go",
		DB:           "postgres",
		ModulePath:   "github.com/example/rawgoapp",
		Force:        true,
	}); err != nil {
		t.Fatal(err)
	}
	projectCUE := filepath.Join(projectDir, "cue", "project", "project.cue")
	data, err := os.ReadFile(projectCUE)
	if err != nil {
		t.Fatal(err)
	}
	withMetrics := strings.Replace(string(data), "target: {", "target: {\n\t\toperation_metrics: true", 1)
	withMetrics = strings.Replace(withMetrics, "targets: [{", "targets: [{\n\t\toperation_metrics: true", 1)
	writeTestFile(t, projectCUE, withMetrics)
	writeTestFile(t, filepath.Join(projectDir, "cue", "api", "rawgo.cue"), rawGoScopeCUE)
	if err := runBuild([]string{projectDir, "--mode=in_place", "--backend-dir=.", "--skip-go-verify", "--skip-frontend"}); err != nil {
		t.Fatalf("build: %v", err)
	}
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(projectDir, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	rename := read("internal/service/billing__rename_invoice.gen.go")
	for _, want := range []string{
		`defer observeOperation(&ctx, "Billing", "RenameInvoice")(&err)`,
		"err := strconv.Itoa(len(req.ID))",
		`l := line{ExternalId: "x-" + err, Name: "first"}`,
		`Path: "$.data.userId"`,
		"//line ../../cue/api/rawgo.cue:12\n",
	} {
		if !strings.Contains(rename, want) {
			t.Errorf("billing__rename_invoice.gen.go lacks %q:\n%s", want, rename)
		}
	}
	if strings.Contains(rename, "slog.") || strings.Contains(rename, "ExternalID") {
		t.Errorf("the code was rewritten:\n%s", rename)
	}
	reissue := read("internal/service/billing__reissue_invoice.gen.go")
	if !strings.Contains(reissue, "err := strconv.Itoa(len(req.ID))") || !strings.Contains(reissue, "s.txManager.WithTx") {
		t.Errorf("billing__reissue_invoice.gen.go:\n%s", reissue)
	}

	vetGeneratedPackagesOffline(t, projectDir, "github.com/example/rawgoapp", "./internal/service/")
}

// vetGeneratedPackagesOffline runs go vet on packages of a generated project,
// offline, against the versions ANG's go.mod pins (runGoOffline).
func vetGeneratedPackagesOffline(t *testing.T, projectDir, module string, pkgs ...string) {
	t.Helper()
	runGoOffline(t, projectDir, module, append([]string{"vet"}, pkgs...)...)
}

// runGoOffline runs a go command (vet, test …) in a generated project with
// ANG's own requirements and go.sum, and the module cache as the only proxy.
// ANG's go.mod pins every package generated Go imports
// (generated_runtime_deps_test.go), and building this test binary put them in
// the cache, so the command needs no network and the proof never skips: a
// package outside that set fails the test (backlog 74).
func runGoOffline(t *testing.T, projectDir, module string, goArgs ...string) {
	t.Helper()
	repoRoot, _ := filepath.Abs("../..")
	angMod, err := os.ReadFile(filepath.Join(repoRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	requires := string(angMod)[strings.Index(string(angMod), "require"):]
	writeTestFile(t, filepath.Join(projectDir, "go.mod"), "module "+module+"\n\ngo 1.27.0\n\n"+requires)
	sum, err := os.ReadFile(filepath.Join(repoRoot, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(projectDir, "go.sum"), string(sum))
	modCache, err := exec.Command("go", "env", "GOMODCACHE").Output()
	if err != nil || strings.TrimSpace(string(modCache)) == "" {
		t.Fatalf("go env GOMODCACHE: %v", err)
	}
	download := filepath.Join(strings.TrimSpace(string(modCache)), "cache", "download")
	cmd := exec.Command("go", goArgs...)
	cmd.Dir = projectDir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-mod=mod", "GOPROXY=file://"+filepath.ToSlash(download), "GOSUMDB=off", "GOTOOLCHAIN=local")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return
	}
	hint := ""
	switch {
	case strings.Contains(string(out), "providing package "+module+"/") || strings.Contains(string(out), "provides package "+module+"/"):
		hint = "\n(the generated code imports a package of the project that the generator did not write)"
	case regexp.MustCompile(`cannot find module providing package|no required module provides package`).Match(out):
		hint = "\n(generated Go imports a package ANG's go.mod does not pin: import it in cmd/ang/generated_runtime_deps_test.go and run go mod tidy)"
	}
	t.Fatalf("go %s in the generated project: %v\n%s%s", strings.Join(goArgs, " "), err, out, hint)
}
