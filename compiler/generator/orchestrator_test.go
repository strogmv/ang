package generator

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler"
)

func TestExecute_SkipsMissingCapabilities(t *testing.T) {
	td := normalizer.TargetDef{Name: "go"}
	caps := compiler.CapabilitySet{
		compiler.CapabilityHTTP: true,
	}

	called := false
	err := Execute(td, caps, []Step{
		{
			Name:     "Needs SQL",
			Requires: []compiler.Capability{compiler.CapabilitySQLRepo},
			Run: func() error {
				called = true
				return nil
			},
		},
	}, func(string, ...interface{}) {}, nil)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if called {
		t.Fatalf("step should be skipped when capabilities are missing")
	}
}

// A step the target lists in backend_skip does not run, and the build log
// says why; a step without that key, or not listed, runs.
func TestExecuteSkipsStepsTheTargetListsInBackendSkip(t *testing.T) {
	td := normalizer.TargetDef{Name: "go", BackendSkip: []string{"k8s-manifests"}}
	caps := compiler.CapabilitySet{}
	ran := map[string]bool{}
	step := func(name, key string) Step {
		return Step{Name: name, SkipKey: key, Run: func() error { ran[name] = true; return nil }}
	}
	var events []StepEvent
	var logged []string
	err := Execute(td, caps, []Step{
		step("K8s Manifests", "k8s-manifests"),
		step("Contract Tests", "contract-tests"),
		step("Server Main", ""),
	}, func(format string, args ...interface{}) { logged = append(logged, fmt.Sprintf(format, args...)) },
		func(ev StepEvent) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if ran["K8s Manifests"] || !ran["Contract Tests"] || !ran["Server Main"] {
		t.Fatalf("ran = %v, want everything but K8s Manifests", ran)
	}
	if len(events) == 0 || events[0].Step != "K8s Manifests" || events[0].Status != "skip" || events[0].SkippedBy != "backend_skip" {
		t.Fatalf("first event = %+v, want a skip by backend_skip", events)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], `"k8s-manifests" is listed in backend_skip`) {
		t.Fatalf("log = %q", logged)
	}
}

func TestExecuteRunsAdjacentParallelSafeStepsConcurrently(t *testing.T) {
	started := make(chan string, 2)
	release := make(chan struct{})
	steps := []Step{
		{Name: "one", ParallelSafe: true, Run: func() error { started <- "one"; <-release; return nil }},
		{Name: "two", ParallelSafe: true, Run: func() error { started <- "two"; <-release; return nil }},
	}
	done := make(chan error, 1)
	go func() {
		done <- Execute(normalizer.TargetDef{Name: "go"}, compiler.CapabilitySet{}, steps, nil, nil)
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("parallel-safe steps did not start concurrently")
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStepRegistry_DuplicateStepNameFailsFast(t *testing.T) {
	t.Parallel()

	reg := NewStepRegistry()
	reg.Register(Step{Name: "Service Impls", Run: func() error { return nil }})
	reg.Register(Step{Name: "Service Impls", Run: func() error { return nil }})

	if err := reg.Err(); err == nil || !strings.Contains(err.Error(), "duplicate step name") {
		t.Fatalf("expected duplicate step name error, got: %v", err)
	}
	if got := len(reg.Steps()); got != 1 {
		t.Fatalf("expected duplicate step to be ignored, got %d steps", got)
	}
}

func TestStepRegistry_DuplicateArtifactKeyFailsFast(t *testing.T) {
	t.Parallel()

	reg := NewStepRegistry()
	reg.Register(Step{Name: "Service Impls", ArtifactKey: "go:service_impl", Run: func() error { return nil }})
	reg.Register(Step{Name: "Service Implementations Alt", ArtifactKey: "go:service_impl", Run: func() error { return nil }})

	if err := reg.Err(); err == nil || !strings.Contains(err.Error(), "duplicate artifact key") {
		t.Fatalf("expected duplicate artifact key error, got: %v", err)
	}
	if got := len(reg.Steps()); got != 1 {
		t.Fatalf("expected duplicate artifact key step to be ignored, got %d steps", got)
	}
}

func TestStepRegistry_Execute(t *testing.T) {
	td := normalizer.TargetDef{Name: "go"}
	caps := compiler.CapabilitySet{
		compiler.CapabilityHTTP:            true,
		compiler.CapabilityProfileGoLegacy: false,
	}

	reg := NewStepRegistry()
	called := false
	reg.Register(Step{
		Name:     "OpenAPI",
		Requires: []compiler.Capability{compiler.CapabilityHTTP},
		Run: func() error {
			called = true
			return nil
		},
	})

	if err := reg.Execute(td, caps, func(string, ...interface{}) {}, nil); err != nil {
		t.Fatalf("registry execute: %v", err)
	}
	if !called {
		t.Fatalf("expected registered step to run")
	}
}

// A step skipped only for a usage capability is reported as unused, not as a
// target that cannot generate it.
func TestExecute_ReportsUnusedStepsAsNotUsed(t *testing.T) {
	var logged string
	err := Execute(normalizer.TargetDef{Name: "go"}, compiler.CapabilitySet{compiler.CapabilityProfileGoLegacy: true}, []Step{{
		Name:     "Redis Client",
		Requires: []compiler.Capability{compiler.CapabilityProfileGoLegacy, compiler.CapabilityUsesRedisClient},
		Run:      func() error { t.Fatal("must not run"); return nil },
	}}, func(format string, args ...interface{}) { logged = fmt.Sprintf(format, args...) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logged, "not used by the project") {
		t.Fatalf("log = %q", logged)
	}
}
