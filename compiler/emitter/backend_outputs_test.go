package emitter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/strogmv/ang/angir/ir"
)

func TestValidateBackendSkipNamesTheOutputs(t *testing.T) {
	if err := ValidateBackendSkip([]string{"k8s-manifests", " contract-tests", "atlas-apply-script"}); err != nil {
		t.Fatalf("known outputs rejected: %v", err)
	}
	err := ValidateBackendSkip([]string{"k8s"})
	if err == nil {
		t.Fatal("an unknown output must be an error")
	}
	for _, want := range []string{`backend_skip: unknown backend output "k8s"`, "atlas-apply-script, contract-tests, k8s-manifests"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestConventionsDocListsBackendOutputStatus(t *testing.T) {
	root := t.TempDir()
	em := New(root, filepath.Join(root, "sdk"), "templates")
	em.BackendSkip = []string{"k8s-manifests"}
	if err := em.EmitConventionsDoc(&ir.Schema{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "docs", "ang", "conventions.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Optional backend outputs", "| `k8s-manifests` | skipped |", "| `contract-tests` | generated |", "backend_skip"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("conventions.md lacks %q", want)
		}
	}
}

// scripts/atlas-apply.sh is a step of its own; Infra Configs keeps atlas.hcl
// and scripts/atlas-diff.sh.
func TestAtlasApplyScriptIsItsOwnStep(t *testing.T) {
	root := t.TempDir()
	em := New(root, "", "templates")
	if err := em.EmitInfraConfigs(); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"atlas.hcl", "scripts/atlas-diff.sh"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("Infra Configs must write %s: %v", rel, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "scripts", "atlas-apply.sh")); !os.IsNotExist(err) {
		t.Fatalf("Infra Configs must not write scripts/atlas-apply.sh: %v", err)
	}
	if err := em.EmitAtlasApplyScript(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "scripts", "atlas-apply.sh"))
	if err != nil || info.Mode()&0o100 == 0 {
		t.Fatalf("scripts/atlas-apply.sh must be an executable: %v", err)
	}
}
