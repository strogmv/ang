package emitter

import (
	"fmt"
	"slices"
	"strings"
)

// BackendOutput is an optional part of the generated backend: the files one
// emitter step writes. A project lists the ones it does not use in
// target.backend_skip; the step then does not run, and what an earlier build
// wrote for it is removed through ang-generated.txt (the build stays
// complete, unlike --skip-contract-tests). Key is the step's name in kebab
// case, and the step carries it as generator.Step.SkipKey.
type BackendOutput struct {
	Key         string
	Step        string
	Description string
	Outputs     []string // relative to the backend directory
}

// BackendOutputs are the outputs target.backend_skip can name.
var BackendOutputs = []BackendOutput{
	{Key: "atlas-apply-script", Step: "Atlas Apply Script", Description: "scripts/atlas-apply.sh: `atlas migrate apply` of db/migrations; a project that applies migrations its own way (a ledger) does not want it", Outputs: []string{"scripts/atlas-apply.sh"}},
	{Key: "contract-tests", Step: "Contract Tests", Description: "tests/contract: an HTTP contract test per endpoint", Outputs: []string{"tests/contract/contract_test.go"}},
	{Key: "k8s-manifests", Step: "K8s Manifests", Description: "deploy/k8s: ConfigMap, Deployment and Service of the server", Outputs: []string{"deploy/k8s"}},
}

// ValidateBackendSkip rejects names that are not backend outputs, so a typo
// cannot silently keep generating what it meant to skip.
func ValidateBackendSkip(skip []string) error {
	keys := make([]string, 0, len(BackendOutputs))
	for _, o := range BackendOutputs {
		keys = append(keys, o.Key)
	}
	for _, name := range skip {
		if !slices.Contains(keys, strings.TrimSpace(name)) {
			return fmt.Errorf("backend_skip: unknown backend output %q (outputs: %s)", name, strings.Join(keys, ", "))
		}
	}
	return nil
}

func (e *Emitter) backendOutputEnabled(key string) bool {
	for _, skipped := range e.BackendSkip {
		if strings.TrimSpace(skipped) == key {
			return false
		}
	}
	return true
}
