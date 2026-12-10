package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/strogmv/ang/angir/ir"
	"github.com/strogmv/ang/angir/normalizer"
	"github.com/strogmv/ang/compiler"
	"github.com/strogmv/ang/compiler/emitter"
)

func runOpenAPI(args []string) {
	fs := flag.NewFlagSet("openapi", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	out := fs.String("out", "", "output file (default: api/openapi.yaml)")
	stdout := fs.Bool("stdout", false, "print to stdout instead of writing to file")
	projectPath := fs.String("path", ".", "project root")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintf(os.Stderr, "openapi: %v\n", err)
		os.Exit(1)
	}
	if fs.NArg() > 0 {
		*projectPath = fs.Arg(0)
	}

	data, err := projectOpenAPI(*projectPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "openapi: %v\n", err)
		os.Exit(1)
	}
	if *stdout {
		fmt.Print(string(data))
		return
	}
	outPath := strings.TrimSpace(*out)
	if outPath == "" {
		outPath = filepath.Join(*projectPath, "api", "openapi.yaml")
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "openapi: %v\n", err)
		os.Exit(1)
	}
	if err := emitter.WriteFileIfChanged(outPath, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "openapi: %v\n", err)
		os.Exit(1)
	}
}

// projectOpenAPI compiles the project as `ang build` does and renders the
// document the build writes for its first target.
func projectOpenAPI(projectPath string) ([]byte, error) {
	in, failure := loadBuildInputs(projectPath)
	if failure != nil {
		return nil, fmt.Errorf("%s: %w", failure.op, failure.err)
	}
	compiled, err := compiler.CompileForEmit(projectPath, compiler.PipelineOptions{CueRoot: in.cueRoot}, in.emitOptions())
	if err != nil {
		return nil, err
	}
	goModule := readGoModuleAt(projectPath)
	if goModule == "" {
		goModule = "github.com/strogmv/ang"
	}
	return renderTargetOpenAPI(compiled.IR, in, in.targetDefs[0], goModule)
}

// renderTargetOpenAPI is api/openapi.yaml as the build's OpenAPI step writes
// it for target td: td's copy of the IR (target.auth_default), the project's
// auth definition, the compiler fingerprint.
func renderTargetOpenAPI(schema *ir.Schema, in buildInputs, td normalizer.TargetDef, goModule string) ([]byte, error) {
	targetSchema, check, err := compiler.ApplyAuthDefault(schema, td.AuthDefault)
	if err == nil {
		err = check.Err()
	}
	if err != nil {
		return nil, err
	}
	em := emitter.New("", "", in.tmplDir)
	em.Version = compiler.Version
	em.CompilerHash = compiler.BuildFingerprint()
	em.GoModule = goModule
	return em.RenderOpenAPI(targetSchema, in.projectDef, in.authDef)
}

// emitOptions is what CompileForEmit takes from the build inputs.
func (in buildInputs) emitOptions() compiler.CompileForEmitOptions {
	var project normalizer.ProjectDef
	if in.projectDef != nil {
		project = *in.projectDef
	}
	var config normalizer.ConfigDef
	if in.cfgDef != nil {
		config = *in.cfgDef
	}
	return compiler.CompileForEmitOptions{
		Config:      config,
		Auth:        in.authDef,
		RBAC:        in.rbacDef,
		Views:       in.views,
		Project:     project,
		InfraValues: in.infraValues,
		Templates:   in.templatesCatalog,
	}
}
