package amd

// powercap.go — the "amdgpu-power-cap" power method: the APU's slow and fast
// PPT through amdgpu's hwmon, on Van Gogh-class APUs (GC 10.3.1: the Steam
// Deck's, and the ROG Xbox Ally's Ryzen Z2 A), where steamos-manager drives
// the TDP the same way.
//
// The kernel (drivers/gpu/drm/amd/pm/amdgpu_pm.c) labels power1 "slowPPT"
// and power2 "fastPPT" on GC 10.3.1 only; on every other amdgpu the same
// files are "PPT" and "PPT1", which on a discrete card is the board's power,
// not the CPU's. So the driver uses a hwmon only when both labels say so,
// looking at every amdgpu card, never the first one alone. Values are
// microwatts, truncated to whole watts by the kernel; power*_cap_min/max are
// the kernel's bounds.
//
// The kernel's bounds for Van Gogh (vangogh_ppt.c: 0–29 W slow, 0–30 W fast)
// are the same on every machine, so unlike asus-armoury's per-model ones
// they narrow the device file's range and never widen it.

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// The hwmon labels the driver insists on.
const (
	labelSlowPPT = "slowPPT"
	labelFastPPT = "fastPPT"
)

// findPowerCapDir returns the amdgpu hwmon directory whose power1 is the
// slow PPT and power2 the fast PPT, "" when no card has one.
func findPowerCapDir() string {
	for _, dev := range amdgpuDevicePaths() {
		dir := gpuHwmonDir(dev)
		if dir == "" {
			continue
		}
		if readLabel(dir+"/power1_label") == labelSlowPPT && readLabel(dir+"/power2_label") == labelFastPPT {
			return dir
		}
	}
	return ""
}

func readLabel(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// PowerCapAvailable reports whether this machine's APU exposes its PPT
// through amdgpu, for the factory's unavailable reason.
func PowerCapAvailable() bool { return findPowerCapDir() != "" }

// GPUPowerCap is driver.PowerLimiter over amdgpu's power caps. PL1 is the
// slow PPT (power1, the sustained limit here: there is no STAPM file), PL3
// the fast PPT (power2); PL2 reads as PL1 and is never written on its own,
// and there are no APU/Platform sPPT mirrors.
type GPUPowerCap struct {
	file driver.PowerEnvelope // the device data's envelope
}

// NewGPUPowerCap returns the limiter over the device data's envelope. The
// fast limit may go as high as the highest stock row's fast PPT (the Xbox
// Ally's firmware boosts to 25 W over a 20 W sustained limit). Pure: nothing
// is read until it is used.
func NewGPUPowerCap(file driver.PowerEnvelope) *GPUPowerCap {
	file.Interface = "amdgpu"
	file.NoSPPTMirrors = true
	pl3 := driver.PowerRange{Min: file.TDPMin, Max: file.TDPMaxForced}
	for _, row := range file.StockProfilePPT {
		pl3.Max = max(pl3.Max, row.FPPT)
	}
	file.PL2 = driver.PowerRange{Min: file.TDPMin, Max: file.TDPMaxForced}
	file.PL3 = pl3
	return &GPUPowerCap{file: file}
}

// DeviceEnvelope is the envelope from device data alone, touching nothing.
func (p *GPUPowerCap) DeviceEnvelope() driver.PowerEnvelope { return p.file }

// Envelope is the device data's envelope narrowed by the kernel's bounds
// where it reports them. A bound that cannot be read leaves the file's.
func (p *GPUPowerCap) Envelope() driver.PowerEnvelope {
	env := p.file
	dir := findPowerCapDir()
	if dir == "" {
		return env
	}
	if lo, hi, ok := capBounds(dir, 1); ok {
		env.TDPMin = max(env.TDPMin, lo)
		env.TDPMaxForced = min(env.TDPMaxForced, hi)
		env.TDPMaxSafe = min(env.TDPMaxSafe, env.TDPMaxForced)
		env.PL2 = narrow(env.PL2, lo, hi)
	}
	if lo, hi, ok := capBounds(dir, 2); ok {
		env.PL3 = narrow(env.PL3, lo, hi)
	}
	return env
}

func narrow(r driver.PowerRange, lo, hi int) driver.PowerRange {
	return driver.PowerRange{Min: max(r.Min, lo), Max: min(r.Max, hi)}
}

// capBounds reads powerN_cap_min/max in watts.
func capBounds(dir string, n int) (lo, hi int, ok bool) {
	lo, err1 := readMicrowatts(fmt.Sprintf("%s/power%d_cap_min", dir, n))
	hi, err2 := readMicrowatts(fmt.Sprintf("%s/power%d_cap_max", dir, n))
	if err1 != nil || err2 != nil || hi <= 0 || lo > hi {
		return 0, 0, false
	}
	return lo, hi, true
}

func readMicrowatts(path string) (int, error) {
	uw, err := readIntFile(path)
	if err != nil {
		return 0, err
	}
	return uw / 1_000_000, nil
}

// Read reads both caps back. PL2 mirrors PL1: there is no third limit.
func (p *GPUPowerCap) Read() (api.TDPState, error) {
	dir := findPowerCapDir()
	if dir == "" {
		return api.TDPState{}, errNoPowerCap
	}
	slow, err := readMicrowatts(dir + "/power1_cap")
	if err != nil {
		return api.TDPState{}, fmt.Errorf("reading the slow PPT: %w", err)
	}
	fast, err := readMicrowatts(dir + "/power2_cap")
	if err != nil {
		return api.TDPState{}, fmt.Errorf("reading the fast PPT: %w", err)
	}
	return api.TDPState{PL1SPL: slow, PL2SPPT: slow, FPPT: fast}, nil
}

var errNoPowerCap = fmt.Errorf("power limits: no amdgpu hwmon labelled %s/%s", labelSlowPPT, labelFastPPT)

// Apply writes the slow PPT (PL1) and then the fast one (FPPT), each clamped
// to the envelope; a fast limit below the slow one is raised to it. Raw: the
// safety engine is the only caller.
func (p *GPUPowerCap) Apply(t api.TDPState) error {
	dir := findPowerCapDir()
	if dir == "" {
		return errNoPowerCap
	}
	env := p.Envelope()
	slow := clamp(t.PL1SPL, env.TDPMin, env.TDPMaxForced)
	fast := clamp(max(t.FPPT, slow), env.PL3.Min, env.PL3.Max)
	for _, w := range []struct {
		file  string
		watts int
	}{{"power1_cap", slow}, {"power2_cap", fast}} {
		if err := os.WriteFile(dir+"/"+w.file, []byte(strconv.Itoa(w.watts*1_000_000)), 0o644); err != nil {
			return fmt.Errorf("setting %s to %d W: %w", w.file, w.watts, err)
		}
	}
	return nil
}

// PlanWrites names what Apply would write, for a dry run.
func (p *GPUPowerCap) PlanWrites(t api.TDPState) []string {
	dir := findPowerCapDir()
	if dir == "" {
		dir = "<no amdgpu hwmon labelled slowPPT/fastPPT>"
	}
	env := p.DeviceEnvelope()
	slow := clamp(t.PL1SPL, env.TDPMin, env.TDPMaxForced)
	fast := clamp(max(t.FPPT, slow), env.PL3.Min, env.PL3.Max)
	return []string{
		fmt.Sprintf("write %d to %s/power1_cap (slow PPT, %d W)", slow*1_000_000, dir, slow),
		fmt.Sprintf("write %d to %s/power2_cap (fast PPT, %d W)", fast*1_000_000, dir, fast),
	}
}
