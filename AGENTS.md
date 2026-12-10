# AGENTS.md

This is the ANG generator repository; read CLAUDE.md for the layout and checks.

1. Go code under `cmd/`, `compiler/`, `angir/`, `templates/` and `tool/` is hand-written source: edit
   it directly, with a test.
2. Generated code exists only in `examples/*` (everything there except `cue/` and `ang.yaml`). Never
   hand-edit it: change the CUE, templates or emitters and regenerate with
   `go run ./cmd/ang build --project examples/blog` from the repository root (add
   `--accept-contract` when the change is meant to alter its API contract), then commit
   what it wrote. `TestExampleBlogBuildsFullyAndIsCurrent` (cmd/ang, part of `go test ./...`)
   builds a copy fully, go verify included and offline, and fails when the build breaks or the
   committed sample differs from it. The sample's go.mod uses the versions ANG's go.mod selects
   (`cmd/ang/generated_runtime_deps_test.go` pins what generated code imports), so a module
   ANG's tests cached is all go verify needs.
3. Before saying a change is done: `go build ./...`, `go vet ./...`, `go test ./... -count=1` and
   `make lint` (gofmt + staticcheck `U1000,SA*,S*`: unused code, misuse, deprecated APIs). Delete
   what U1000 reports instead of suppressing it; a func only templates call is used once it is
   registered in a `template.FuncMap`.
4. Prefer minimal, deterministic changes and preserve unrelated edits.
