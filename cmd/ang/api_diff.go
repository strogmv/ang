package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

// runAPIDiff compares two OpenAPI documents with the contract gate's rules
// (diffOpenAPIContracts) and recommends a semver bump.
func runAPIDiff(args []string) {
	fs := flag.NewFlagSet("api-diff", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	basePath := fs.String("base", "api/openapi.base.yaml", "baseline OpenAPI spec")
	currentPath := fs.String("current", "api/openapi.yaml", "current OpenAPI spec")
	writeBase := fs.Bool("write-base", false, "overwrite base with current")
	if err := fs.Parse(args); err != nil {
		fmt.Printf("API diff FAILED: %v\n", err)
		os.Exit(1)
	}

	if *writeBase {
		data, err := os.ReadFile(*currentPath)
		if err != nil {
			fmt.Printf("API diff FAILED: %v\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(*basePath, data, 0644); err != nil {
			fmt.Printf("API diff FAILED: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Baseline written to %s\n", *basePath)
		return
	}

	if err := apiDiff(os.Stdout, *basePath, *currentPath); err != nil {
		fmt.Printf("API diff FAILED: %v\n", err)
		os.Exit(1)
	}
}

func apiDiff(w io.Writer, basePath, currentPath string) error {
	base, err := os.ReadFile(basePath)
	if err != nil {
		return err
	}
	current, err := os.ReadFile(currentPath)
	if err != nil {
		return err
	}
	diff, err := diffOpenAPIContracts(base, current)
	if err != nil {
		return err
	}
	printAPIDiff(w, diff)
	return nil
}

func printAPIDiff(w io.Writer, diff openAPIContractDiff) {
	fmt.Fprintln(w, "API Diff Report\n--------------")
	if diff.Transition {
		fmt.Fprintln(w, "One document predates OpenAPI format 2: compared as format 1 described the API.")
	}
	if len(diff.BreakingChanges) == 0 {
		fmt.Fprintln(w, "Breaking changes: none")
	} else {
		fmt.Fprintln(w, "Breaking changes:")
		for _, item := range diff.BreakingChanges {
			fmt.Fprintln(w, "  - "+item)
		}
	}
	if len(diff.Additions) == 0 {
		fmt.Fprintln(w, "Additions: none")
	} else {
		fmt.Fprintln(w, "Additions:")
		for _, item := range diff.Additions {
			fmt.Fprintln(w, "  - "+item)
		}
	}
	semver := "patch"
	switch {
	case len(diff.BreakingChanges) > 0:
		semver = "major"
	case len(diff.Additions) > 0:
		semver = "minor"
	}
	fmt.Fprintf(w, "Recommended semver bump: %s\n", semver)
}
