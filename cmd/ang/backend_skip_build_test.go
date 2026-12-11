package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// target.backend_skip turns optional backend outputs off for good: they are
// not generated, the next build removes the files an earlier one wrote for
// them (ang-generated.txt), and the build stays complete, so --check is green
// right after it. An unknown name fails the build and lists the known ones.
func TestBackendSkipRemovesItsOutputsAndKeepsTheBuildComplete(t *testing.T) {
	projectDir := filepath.Join(t.TempDir(), "skipapp")
	if err := initFromTemplate(initTemplateOptions{
		TemplateName: "saas",
		TargetDir:    projectDir,
		ProjectName:  "skipapp",
		Lang:         "go",
		DB:           "postgres",
		ModulePath:   "github.com/example/skipapp",
		Force:        true,
	}); err != nil {
		t.Fatal(err)
	}
	repoRoot, _ := filepath.Abs("../..")
	writeTestFile(t, filepath.Join(projectDir, "go.mod"), "module github.com/example/skipapp\n\ngo 1.25\n\nreplace github.com/strogmv/ang => "+repoRoot+"\n")
	build := []string{projectDir, "--mode=in_place", "--backend-dir=.", "--skip-go-verify"}
	check := append(append([]string(nil), build...), "--check")

	skipped := []string{
		"scripts/atlas-apply.sh",
		"deploy/k8s/server-configmap.yaml",
		"deploy/k8s/server-deployment.yaml",
		"deploy/k8s/server-service.yaml",
		"tests/contract/contract_test.go",
	}
	kept := []string{"atlas.hcl", "scripts/atlas-diff.sh", "cmd/server/main.go"}

	if err := runBuild(build); err != nil {
		t.Fatalf("initial build: %v", err)
	}
	listed, _, err := readGeneratedFiles(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range append(append([]string(nil), skipped...), kept...) {
		if _, ok := listed[rel]; !ok {
			t.Fatalf("without backend_skip the build must generate %s", rel)
		}
	}

	projectCUE := filepath.Join(projectDir, "cue", "project", "project.cue")
	raw, err := os.ReadFile(projectCUE)
	if err != nil {
		t.Fatal(err)
	}
	setSkip := func(list string) {
		t.Helper()
		edited := strings.Replace(string(raw), "\t\toutput_dir:", "\t\tbackend_skip: "+list+"\n\t\toutput_dir:", 1)
		if edited == string(raw) {
			t.Fatalf("scaffold project.cue changed shape:\n%s", raw)
		}
		writeTestFile(t, projectCUE, edited)
	}

	setSkip(`["k8s"]`)
	var buildErr error
	out := captureStdout(t, func() { buildErr = runBuild(build) })
	if buildErr == nil || !strings.Contains(out, `backend_skip: unknown backend output \"k8s\" (outputs: atlas-apply-script, contract-tests, k8s-manifests)`) {
		t.Fatalf("an unknown backend_skip name must fail the build naming the outputs, got %v\n%s", buildErr, out)
	}

	setSkip(`["atlas-apply-script", "contract-tests", "k8s-manifests"]`)
	if err := runBuild(check); err == nil {
		t.Fatal("check passed although the build is about to remove skipped outputs")
	}
	if err := runBuild(build); err != nil {
		t.Fatalf("build with backend_skip: %v", err)
	}
	listed, _, err = readGeneratedFiles(projectDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range skipped {
		if _, err := os.Stat(filepath.Join(projectDir, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("%s must be removed: %v", rel, err)
		}
		if _, ok := listed[rel]; ok {
			t.Errorf("%s must leave ang-generated.txt", rel)
		}
	}
	for _, rel := range kept {
		if _, err := os.Stat(filepath.Join(projectDir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s must stay: %v", rel, err)
		}
	}
	conventions, err := os.ReadFile(filepath.Join(projectDir, "docs", "ang", "conventions.md"))
	if err != nil || !strings.Contains(string(conventions), "| `k8s-manifests` | skipped |") {
		t.Errorf("conventions.md must list k8s-manifests as skipped: %v", err)
	}
	if err := runBuild(check); err != nil {
		t.Fatalf("check right after the build must pass: %v", err)
	}
}
