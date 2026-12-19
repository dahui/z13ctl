// Command fakehw is an example voltaire plugin. Everything it serves keeps
// its state in plain files under the directory the device file gives as
// params.root, so it runs on any machine and a test (or a curious reader)
// can see and change what its "hardware" holds:
//
//	fan_rpm, fan_mode, curve   fans: the reading, auto/custom, the points
//	pl1, pl2, pl3              power limits, watts
//	glow                       a switch
//	epp, min_freq              tunable controls a custom profile can carry
//	driver                     a read-only value
//	charge_limit, capacity     the battery
//
// It shows the parts of the SDK a plugin author needs: a description at
// hello, a handler per class, and a tunable toggle that captures what was
// there before its first write and puts it back on release, keeping the
// capture in a file so a restart does not lose it.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

func main() {
	h := &hw{}
	err := plugin.Serve(&plugin.Plugin{
		ID:   "fakehw",
		Init: h.init,
		Fans: fans{h}, Power: power{h}, Toggles: toggles{h}, Battery: battery{h},
	})
	if err != nil {
		log.Fatal(err)
	}
}

// hw is the files under root.
type hw struct{ root string }

func (h *hw) init(hello plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
	// Feature plugins ([toggles] plugins) get no params of their own, so
	// any block's root will do.
	for _, b := range hello.Classes {
		if root, ok := b.Params["root"].(string); ok && root != "" {
			h.root = root
		}
	}
	if h.root == "" {
		return plugin.Describe{}, errors.New("the device file gives fakehw no params.root")
	}
	if err := os.MkdirAll(h.root, 0o755); err != nil {
		return plugin.Describe{}, err
	}
	return plugin.Describe{
		Fans:  &plugin.FanShape{Points: 8, TempMin: 30, TempMax: 100, PWMMax: 255, Labels: []string{"Fan"}},
		Power: &plugin.PowerHints{Interface: "fakehw"},
		Toggles: []plugin.ToggleSpec{
			// Drawn with the RGB controls, and in the drawer. It asks to replace
			// them, which voltaire honours only on a device whose lighting
			// fakehw serves; elsewhere it is drawn beside them.
			{ID: "glow", Label: "Logo glow", Kind: plugin.KindBool, Slot: "lighting", Replace: true, Quick: true},
			// The two CPU controls sit beside CPU boost; the energy preference
			// is the drawer's quick one.
			{ID: "epp", Label: "Energy preference", Kind: plugin.KindChoice, Group: "CPU", Tunable: true,
				Slot: "cpu-boost", Quick: true,
				Description: "What the CPU favours when it picks a frequency.",
				Choices: []plugin.ToggleChoice{
					{Value: 0, Label: "Performance"}, {Value: 1, Label: "Balanced"},
					{Value: 2, Label: "Efficient"}, {Value: 3, Label: "Power saver"},
				}},
			{ID: "min_freq", Label: "Minimum frequency", Kind: plugin.KindRange, Group: "CPU", Tunable: true,
				Slot: "cpu-boost",
				Min:  400, Max: 3000, Step: 100, Unit: "MHz"},
			{ID: "driver", Label: "Driver mode", Kind: plugin.KindChoice, Group: "CPU", ReadOnly: true,
				Choices: []plugin.ToggleChoice{{Value: 0, Label: "Active"}, {Value: 1, Label: "Passive"}}},
		},
	}, nil
}

func (h *hw) path(name string) string { return filepath.Join(h.root, name) }

// readInt reads a file holding one integer, def when it does not exist.
func (h *hw) readInt(name string, def int) (int, error) {
	b, err := os.ReadFile(h.path(name))
	if errors.Is(err, os.ErrNotExist) {
		return def, nil
	}
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func (h *hw) writeInt(name string, v int) error {
	return os.WriteFile(h.path(name), []byte(strconv.Itoa(v)+"\n"), 0o644)
}

type fans struct{ *hw }

func (f fans) RPM() ([]int, error) {
	v, err := f.readInt("fan_rpm", 2000)
	return []int{v}, err
}

func (f fans) Mode() (plugin.FanMode, error) {
	b, _ := os.ReadFile(f.path("fan_mode"))
	if strings.TrimSpace(string(b)) == "custom" {
		return plugin.FanModeCustom, nil
	}
	return plugin.FanModeAuto, nil
}

func (f fans) ApplyCurve(points []plugin.FanCurvePoint) error {
	parts := make([]string, len(points))
	for i, p := range points {
		parts[i] = fmt.Sprintf("%d:%d", p.Temp, p.PWM)
	}
	if err := os.WriteFile(f.path("curve"), []byte(strings.Join(parts, ",")+"\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(f.path("fan_mode"), []byte("custom\n"), 0o644)
}

func (f fans) LiveCurve() ([]plugin.FanCurvePoint, error) {
	b, err := os.ReadFile(f.path("curve"))
	if err != nil {
		return nil, err
	}
	var out []plugin.FanCurvePoint
	for _, p := range strings.Split(strings.TrimSpace(string(b)), ",") {
		var pt plugin.FanCurvePoint
		if _, err := fmt.Sscanf(p, "%d:%d", &pt.Temp, &pt.PWM); err != nil {
			return nil, err
		}
		out = append(out, pt)
	}
	return out, nil
}

func (f fans) Release() error { return os.WriteFile(f.path("fan_mode"), []byte("auto\n"), 0o644) }

type power struct{ *hw }

func (p power) Read() (plugin.TDPState, error) {
	var s plugin.TDPState
	var errs []error
	for _, l := range []struct {
		name string
		v    *int
	}{{"pl1", &s.PL1SPL}, {"pl2", &s.PL2SPPT}, {"pl3", &s.FPPT}} {
		v, err := p.readInt(l.name, 15)
		*l.v = v
		errs = append(errs, err)
	}
	return s, errors.Join(errs...)
}

func (p power) Apply(s plugin.TDPState) error {
	return errors.Join(p.writeInt("pl1", s.PL1SPL), p.writeInt("pl2", s.PL2SPPT), p.writeInt("pl3", s.FPPT))
}

type toggles struct{ *hw }

// defaults is what each toggle reads before anything wrote it: the
// "system's" value a release puts back.
var defaults = map[string]int{"glow": 0, "epp": 1, "min_freq": 400, "driver": 0}

func (t toggles) Get(id string) (int, error) {
	def, ok := defaults[id]
	if !ok {
		return 0, plugin.ErrUnsupported
	}
	return t.readInt(id, def)
}

// Set writes a toggle. For a tunable one, the value there before the first
// write is kept in .captured-<id> until a release, and the value written in
// .wrote-<id>, so a release can tell whether it is still the plugin's.
func (t toggles) Set(id string, v int) error {
	if _, ok := defaults[id]; !ok || id == "driver" {
		return plugin.ErrUnsupported
	}
	if id == "epp" || id == "min_freq" {
		if _, err := os.Stat(t.path(".captured-" + id)); errors.Is(err, os.ErrNotExist) {
			cur, err := t.Get(id)
			if err != nil {
				return err
			}
			if err := t.writeInt(".captured-"+id, cur); err != nil {
				return err
			}
		}
		if err := t.writeInt(".wrote-"+id, v); err != nil {
			return err
		}
	}
	return t.writeInt(id, v)
}

// Release puts back what was there before the first write, but only while
// the value is still the one the plugin wrote: something else changing it
// since is its owner taking it back.
func (t toggles) Release(id string) error {
	if id != "epp" && id != "min_freq" {
		return plugin.ErrUnsupported
	}
	captured, err := t.readInt(".captured-"+id, -1)
	if err != nil || captured < 0 {
		return err
	}
	wrote, _ := t.readInt(".wrote-"+id, -1)
	if cur, _ := t.Get(id); cur == wrote {
		if err := t.writeInt(id, captured); err != nil {
			return err
		}
	}
	_ = os.Remove(t.path(".wrote-" + id))
	return os.Remove(t.path(".captured-" + id))
}

type battery struct{ *hw }

func (b battery) ChargeLimit() (int, error)    { return b.readInt("charge_limit", 100) }
func (b battery) SetChargeLimit(pct int) error { return b.writeInt("charge_limit", pct) }
func (b battery) Status() (plugin.BatteryStatus, error) {
	c, err := b.readInt("capacity", 80)
	return plugin.BatteryStatus{Capacity: c, OnAC: true, ACKnown: true}, err
}
