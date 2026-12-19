// Command gpu-perf is a voltaire feature plugin: amdgpu's performance level
// as a control a custom profile can carry.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

// levels are the values the control takes, in the kernel's words. A custom
// profile stores the index, so the order never changes.
var levels = []string{"auto", "low", "high"}

func main() {
	g := &gpu{}
	err := plugin.Serve(&plugin.Plugin{
		ID:      "gpu-perf",
		Init:    g.init,
		Toggles: g,
	})
	if err != nil {
		log.Fatal(err)
	}
}

// gpu is one card's power_dpm_force_performance_level.
type gpu struct {
	attr  string // the attribute
	state string // where the value before our first write is kept
}

var cardRe = regexp.MustCompile(`^card\d+$`)

func (g *gpu) init(hello plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
	unavailable := func(why string) (plugin.Describe, error) {
		return plugin.Describe{Unavailable: map[string]string{plugin.ClassToggles: why}}, nil
	}
	card, _ := hello.Classes[plugin.ClassToggles].Params["card"].(string)
	if card == "" {
		card = "card0"
	}
	if !cardRe.MatchString(card) {
		return unavailable(fmt.Sprintf("params.card %q is not a DRM card name such as card1", card))
	}
	g.attr = "/sys/class/drm/" + card + "/device/power_dpm_force_performance_level"
	if _, err := os.Stat(g.attr); err != nil {
		return unavailable("no amdgpu performance level for " + card)
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return unavailable("XDG_RUNTIME_DIR is not set, so a release could not find what to restore")
	}
	g.state = filepath.Join(run, "voltaire-gpu-perf")
	if err := os.MkdirAll(g.state, 0o700); err != nil {
		return plugin.Describe{}, err
	}

	choices := []plugin.ToggleChoice{{Value: 0, Label: "Automatic"}, {Value: 1, Label: "Lowest clocks"}, {Value: 2, Label: "Highest clocks"}}
	return plugin.Describe{Toggles: []plugin.ToggleSpec{{
		ID: "level", Label: "GPU performance", Kind: plugin.KindChoice, Choices: choices,
		Description: "Hold the integrated GPU at its lowest or highest clocks, or let the driver choose.",
		Group:       "GPU", Tunable: true, Slot: "tdp", Quick: true,
	}}}, nil
}

// read is the attribute's current word.
func (g *gpu) read() (string, error) {
	b, err := os.ReadFile(g.attr)
	return strings.TrimSpace(string(b)), err
}

func (g *gpu) Get(id string) (int, error) {
	if id != "level" {
		return 0, plugin.ErrUnsupported
	}
	cur, err := g.read()
	if err != nil {
		return 0, err
	}
	if i := slices.Index(levels, cur); i >= 0 {
		return i, nil
	}
	return 0, fmt.Errorf("the performance level is %q, which this plugin does not offer", cur)
}

// Set writes a level. The value there before the first write is kept in
// "captured" until a release, and the word written in "wrote", so a release
// can tell whether the value is still ours.
func (g *gpu) Set(id string, v int) error {
	if id != "level" {
		return plugin.ErrUnsupported
	}
	if v < 0 || v >= len(levels) {
		return fmt.Errorf("level %d is not one of 0–%d", v, len(levels)-1)
	}
	captured := filepath.Join(g.state, "captured")
	if _, err := os.Stat(captured); errors.Is(err, os.ErrNotExist) {
		cur, err := g.read()
		if err != nil {
			return err
		}
		if err := os.WriteFile(captured, []byte(cur), 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(g.state, "wrote"), []byte(levels[v]), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(g.attr, []byte(levels[v]), 0o644); err != nil {
		return err
	}
	if cur, err := g.read(); err == nil && cur != levels[v] {
		return fmt.Errorf("the performance level reads %q after writing %q", cur, levels[v])
	}
	return nil
}

// Release puts back what was there before the first write, but only while
// the value is still the one written: anything else changing it since is
// its owner taking it back. A release of a level never written does nothing.
func (g *gpu) Release(id string) error {
	if id != "level" {
		return plugin.ErrUnsupported
	}
	captured, err := os.ReadFile(filepath.Join(g.state, "captured"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	wrote, _ := os.ReadFile(filepath.Join(g.state, "wrote"))
	if cur, err := g.read(); err == nil && cur == string(wrote) {
		if err := os.WriteFile(g.attr, captured, 0o644); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(g.state, "wrote"))
	return os.Remove(filepath.Join(g.state, "captured"))
}
