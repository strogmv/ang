package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"github.com/strogmv/ang/compiler/levelbuilder"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func runLevelBuilder(args []string, stdout, stderr io.Writer) error {
	f := flag.NewFlagSet("level-builder", flag.ContinueOnError)
	f.SetOutput(stderr)
	book := f.String("book", "", "game checkout")
	out := f.String("out", "", "compiled catalog output")
	id := f.String("level", "", "assemble this level")
	seed := f.Uint64("seed", 0, "seed")
	probe := f.String("floor-probe", "", "diagnostic millimetre x,y,z")
	until := f.Uint64("until", 0, "also assemble every seed up to this one and print each verdict")
	coplanar := f.Bool("coplanar", false, "on a rejected seed list the z-fighting triangle pairs of the last layout")
	holeStep := f.Int("holes-step", 100, "sample step in mm for -holes")
	holes := f.Bool("holes", false, "print the floor samples without an actual triangle, per surface")
	seams := f.Bool("seams", false, "on a rejected seed list the floor cells whose actual faces leave a slit")
	frames := f.String("frames", "", "write diagnostic PNG frames of the layout here: x,y,z,zoom_mm per frame, separated by ';'")
	frameDir := f.String("frame-dir", "", "directory for -frames")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *book == "" {
		return fmt.Errorf("level-builder requires -book")
	}
	c, err := levelbuilder.LoadCUE(*book)
	if err != nil {
		return err
	}
	var value any = c
	if *id != "" && *until > *seed {
		failed := 0
		hashes := map[string]int{}
		for n := *seed; n <= *until; n++ {
			layout, e := c.Assemble(*id, n, nil)
			if e != nil {
				failed++
				fmt.Fprintf(stdout, "seed %d: %v\n", n, e)
				continue
			}
			hashes[levelbuilder.BuilderHash(layout)]++
		}
		fmt.Fprintf(stdout, "%d seeds, %d failed, %d different layouts\n", *until-*seed+1, failed, len(hashes))
		if failed > 0 {
			return fmt.Errorf("%d rejected seeds", failed)
		}
		return nil
	}
	if *id != "" {
		var layout levelbuilder.BuilderLayout
		layout, err = c.Assemble(*id, *seed, nil)
		value = layout
		if err != nil {
			if *out != "" {
				b, _ := json.Marshal(map[string]any{"pass": false, "error": err.Error(), "layout": layout})
				_ = os.WriteFile(*out+".failure.json", b, 0644)
			}
			if *probe != "" {
				parts := strings.Split(*probe, ",")
				if len(parts) != 3 {
					return fmt.Errorf("probe requires x,y,z")
				}
				var n [3]int
				for i, p := range parts {
					n[i], _ = strconv.Atoi(p)
				}
				for _, hit := range c.ProbeFloor(layout, levelbuilder.BuilderPoint{X: n[0], Y: n[1], Z: n[2]}) {
					fmt.Fprintln(stderr, hit)
				}
			}
			if *coplanar {
				for _, row := range c.CoplanarFindings(layout, 60) {
					fmt.Fprintln(stderr, row)
				}
			}
			if *seams {
				for _, row := range c.FloorSeamGaps(layout, 80) {
					fmt.Fprintln(stderr, row)
				}
			}
			if *holes {
				for _, row := range c.FloorHoles(layout, 40, *holeStep) {
					fmt.Fprintln(stderr, row)
				}
			}
			return err
		}
	}
	if *frames != "" && *id != "" {
		layout := value.(levelbuilder.BuilderLayout)
		if err = os.MkdirAll(*frameDir, 0755); err != nil {
			return err
		}
		for i, spec := range strings.Split(*frames, ";") {
			var n [4]int
			parts := strings.Split(spec, ",")
			if len(parts) != 4 {
				return fmt.Errorf("frame requires x,y,z,zoom")
			}
			for j, p := range parts {
				n[j], _ = strconv.Atoi(p)
			}
			frame, e := c.Render(layout, levelbuilder.BuilderPoint{X: n[0], Y: n[1], Z: n[2]}, n[3], 1280, 800)
			if e != nil {
				return e
			}
			file, e := os.Create(filepath.Join(*frameDir, fmt.Sprintf("frame-%d.png", i)))
			if e != nil {
				return e
			}
			e = png.Encode(file, frame.Image())
			if ce := file.Close(); e == nil {
				e = ce
			}
			if e != nil {
				return e
			}
		}
	}
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if *out == "" {
		_, err = stdout.Write(b)
		return err
	}
	if err = os.MkdirAll(filepath.Dir(*out), 0755); err != nil {
		return err
	}
	return os.WriteFile(*out, b, 0644)
}
