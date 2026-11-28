package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/strogmv/ang/compiler/pieces"
	"io"
	"os/exec"
)

func runPieces(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("pieces", flag.ContinueOnError)
	fs.SetOutput(stderr)
	catalog := fs.String("catalog", "", "CUE piece catalog directory")
	rules := fs.String("rules", "", "world CUE directory supplying combat_runtime.rules.cover")
	out := fs.String("out", "", "SDK output directory")
	id := fs.String("id", "level.pilot_bridge", "level ID")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *catalog == "" || *rules == "" || *out == "" {
		return fmt.Errorf("pieces requires -catalog -rules -out")
	}
	cmd := exec.Command("cue", "export", ".", "-e", "catalog")
	cmd.Dir = *catalog
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("pieces CUE: %w (%s)", err, raw)
	}
	var c pieces.PieceCatalog
	if err = json.Unmarshal(raw, &c); err != nil {
		return err
	}
	// Read only the rule file: the SDK file does not exist yet on a fresh tree.
	cmd = exec.Command("cue", "export", *rules+"/combat_grid_cover.cue", "-e", "world.combat_runtime.rules.cover")
	raw, err = cmd.Output()
	if err != nil {
		return err
	}
	var r pieces.PieceCoverRule
	if err = json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if err = c.Validate(r); err != nil {
		return err
	}
	return c.WriteSDK(*id, *out)
}
