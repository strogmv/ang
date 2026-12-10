package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The sample project is what a reader builds first, and nothing rebuilt it:
// on 096d3b7 a full `ang build` of examples/blog failed go verify (its go.mod
// lacked go-chi/cors and otelhttp), its OpenAPI contract lagged the generator
// by seven breaking changes, and files of outputs ANG no longer generates
// (python SDK, DTOs, memory repositories, sqlc) were still committed.
//
// This builds a copy fully — generation, contract gate and go verify, without
// --accept-contract or --skip-go-verify — offline (GOPROXY=off: the sample's
// go.mod uses the versions ANG's own go.mod selects, so building this test
// binary put them in the module cache) and fails when the build breaks or the
// result differs from the committed sample. To update the sample:
//
//	go run ./cmd/ang build --project examples/blog [--accept-contract]   # from the repository root
//	(cd examples/blog && go mod tidy)   # versions as in ANG's go.mod
func TestExampleBlogBuildsFullyAndIsCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the blog sample, go verify included")
	}
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	// The sample's CUE imports ANG's schema through the repository's cue.mod.
	sampleRoot := t.TempDir()
	for _, rel := range []string{"cue.mod", filepath.Join("cue", "schema"), filepath.Join("examples", "blog")} {
		copySampleTree(t, filepath.Join(repoRoot, rel), filepath.Join(sampleRoot, rel))
	}
	project := filepath.Join(sampleRoot, "examples", "blog")

	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOWORK", "off")
	t.Setenv("ANG_RELEASE_REF", "")
	// Generated source comments name CUE files relative to the working
	// directory (backlog 91), so build the way the sample is updated: from the
	// repository root, --project examples/blog.
	t.Chdir(sampleRoot)
	if err := runBuild([]string{"--project", filepath.Join("examples", "blog")}); err != nil {
		t.Fatalf("full build of examples/blog: %v (the build log above says which stage; a module missing offline means the sample's go.mod and ANG's disagree on a version)", err)
	}

	committed := sampleFiles(t, filepath.Join(repoRoot, "examples", "blog"))
	built := sampleFiles(t, project)
	var drift []string
	for rel, data := range built {
		old, ok := committed[rel]
		switch {
		case !ok:
			drift = append(drift, "new      "+rel)
		case !bytes.Equal(old, data):
			drift = append(drift, "changed  "+rel)
		}
	}
	for rel := range committed {
		if _, ok := built[rel]; !ok {
			drift = append(drift, "removed  "+rel)
		}
	}
	if len(drift) > 0 {
		sort.Strings(drift)
		if len(drift) > 40 {
			drift = append(drift[:40], "…")
		}
		t.Fatalf("examples/blog is not what this ANG generates (%d files); rebuild it with go run ./cmd/ang build --project examples/blog and commit:\n%s", len(drift), strings.Join(drift, "\n"))
	}
}

// sampleFiles reads every file of a sample tree except the local build cache
// (.ang/cache, gitignored).
func sampleFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".ang/cache" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func copySampleTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if filepath.ToSlash(rel) == ".ang/cache" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
}
