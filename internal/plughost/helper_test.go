package plughost

// helper_test.go — the test binary as a plugin. TestMain runs it in place of
// the tests when PLUGHOST_HELPER names a mode, so the host's tests drive a
// real child process: real pipes, real exits, real signals.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("PLUGHOST_HELPER"); mode != "" {
		if err := runHelper(mode, os.Getenv("PLUGHOST_STATE")); err != nil {
			fmt.Fprintln(os.Stderr, "helper:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// helperStarts counts the helper's starts in state, returning this one's.
func helperStarts(state string) int {
	p := filepath.Join(state, "starts")
	b, _ := os.ReadFile(p)
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	n++
	_ = os.WriteFile(p, []byte(strconv.Itoa(n)), 0o644)
	return n
}

// helper is an in-memory device serving every class.
type helper struct {
	mu      sync.Mutex
	mode    string
	start   int
	host    *apiplugin.Host
	tdp     apiplugin.TDPState
	curve   []apiplugin.FanCurvePoint
	profile string
	glow    int
	limit   int
	rumble  int
	lit     map[string]apiplugin.LightingState
}

func runHelper(mode, state string) error {
	h := &helper{mode: mode, start: helperStarts(state), profile: "balanced", limit: 80, rumble: 3,
		lit: map[string]apiplugin.LightingState{}}
	fmt.Fprintf(os.Stderr, "helper start %d in mode %s\n", h.start, mode)
	id := "fakehw"
	if mode == "other-id" || (mode == "renamed" && h.start > 1) {
		id = "someone-else"
	}
	p := &apiplugin.Plugin{
		ID:   id,
		Init: h.init,
		Fans: h, Power: power2{h}, Profiles: profiles2{h}, Lighting: lighting2{h},
		Toggles: toggles2{h}, Battery: h, Rumble: rumble2{h}, Telemetry: h,
		OnShutdown: func() { _ = os.WriteFile(filepath.Join(state, "shutdown"), []byte("1"), 0o644) },
	}
	if mode == "no-battery" {
		p.Battery = nil
	}
	return apiplugin.Serve(p)
}

func (h *helper) init(hello apiplugin.Hello, host *apiplugin.Host) (apiplugin.Describe, error) {
	h.host = host
	if root, _ := hello.Classes[apiplugin.ClassFans].Params["root"].(string); root != "/fake" {
		return apiplugin.Describe{}, fmt.Errorf("fans params root %q", root)
	}
	labels := []string{"CPU fan"}
	if h.mode == "change" && h.start > 1 {
		labels = []string{"Left fan"}
	}
	d := apiplugin.Describe{
		Fans:     &apiplugin.FanShape{Points: 8, TempMin: 30, TempMax: 100, PWMMax: 200, Labels: labels},
		Power:    &apiplugin.PowerHints{Interface: "fakeadj"},
		Profiles: &apiplugin.ProfileInfo{Names: []string{"quiet", "balanced"}, Default: "balanced", Labels: map[string]string{"quiet": "Hush"}},
		Lighting: &apiplugin.LightingCaps{
			Zones:         []apiplugin.LightingZone{{Name: "ring", Label: "Ring"}},
			Modes:         []apiplugin.LightingMode{{Name: "static", Label: "Static", Color: true}},
			Speeds:        []string{"slow"},
			BrightnessMax: 3,
		},
		Toggles: []apiplugin.ToggleSpec{
			{ID: "glow", Label: "Glow", Kind: apiplugin.KindBool},
			{ID: "level", Label: "Level", Kind: apiplugin.KindRange, Min: 400, Max: 3000, Step: 100, Unit: "MHz",
				Group: "Frequency", Tunable: true},
		},
		Rumble:    &apiplugin.RumbleRange{Min: 0, Max: 5},
		Telemetry: &apiplugin.TelemetryInfo{PowerDraw: "fake"},
		Buttons:   []string{"home"},
	}
	if h.mode == "bad-toggle" {
		d.Toggles = append(d.Toggles, apiplugin.ToggleSpec{ID: "pick", Label: "Pick", Kind: apiplugin.KindChoice})
	}
	if h.mode == "no-lighting" {
		d.Unavailable = map[string]string{apiplugin.ClassLighting: "the ring controller is not attached"}
	}
	return d, nil
}

func (h *helper) RPM() ([]int, error) {
	switch {
	case h.mode == "hang-once" && h.start == 1, h.mode == "hang":
		select {} // never answers
	case (h.mode == "crash-once" || h.mode == "change" || h.mode == "renamed") && h.start == 1:
		os.Exit(3)
	}
	return []int{1500}, nil
}
func (h *helper) Mode() (apiplugin.FanMode, error) { return apiplugin.FanModeCustom, nil }
func (h *helper) ApplyCurve(p []apiplugin.FanCurvePoint) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.curve = p
	return nil
}
func (h *helper) LiveCurve() ([]apiplugin.FanCurvePoint, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.curve, nil
}
func (h *helper) Release() error { return nil }

func (h *helper) ChargeLimit() (int, error) { return h.limit, nil }
func (h *helper) SetChargeLimit(p int) error {
	h.limit = p
	return nil
}
func (h *helper) Status() (apiplugin.BatteryStatus, error) {
	return apiplugin.BatteryStatus{Capacity: 64, OnAC: true, ACKnown: true, State: "charging", Charger: "usb-c"}, nil
}
func (h *helper) Sample() (apiplugin.Sample, error) {
	// GPU is not declared: the host must drop it.
	return apiplugin.Sample{TempC: 55, PackagePowerW: 12.5, GPUTempC: 70, RPM: []int{1500}}, nil
}

type power2 struct{ *helper }

func (p power2) Read() (apiplugin.TDPState, error) { return p.tdp, nil }
func (p power2) Apply(s apiplugin.TDPState) error {
	p.tdp = s
	return nil
}

type profiles2 struct{ *helper }

func (p profiles2) Get() (string, error) { return p.profile, nil }
func (p profiles2) Set(name string) error {
	if name != "quiet" && name != "balanced" {
		return apiplugin.ErrNotOffered
	}
	p.profile = name
	return nil
}

type lighting2 struct{ *helper }

func (l lighting2) Apply(zone string, s apiplugin.LightingState) error {
	l.lit[zone] = s
	return nil
}
func (l lighting2) Off(string) error                { return nil }
func (l lighting2) SetBrightness(string, int) error { return nil }
func (l lighting2) PresentZones() ([]string, error) { return []string{"ring"}, nil }
func (l lighting2) Reopen() error                   { return nil }

type toggles2 struct{ *helper }

func (t toggles2) Get(id string) (int, error) {
	if id != "glow" {
		return 0, apiplugin.ErrUnsupported
	}
	return t.glow, nil
}

// Set turns the glow on and, to let a test see a press, presses home.
func (t toggles2) Set(id string, v int) error {
	if id != "glow" {
		return apiplugin.ErrUnsupported
	}
	t.glow = v
	if v == 1 {
		return t.host.Press("home")
	}
	return nil
}

// Release puts the glow back off, as a plugin restores what it found.
func (t toggles2) Release(id string) error {
	if id != "glow" {
		return apiplugin.ErrUnsupported
	}
	t.glow = 0
	return nil
}

type rumble2 struct{ *helper }

func (r rumble2) Get() (int, error) { return r.rumble, nil }
func (r rumble2) Set(v int) error {
	if v < 0 {
		return errors.New("negative")
	}
	r.rumble = v
	return nil
}
