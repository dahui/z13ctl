package amd

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// powerCapCards lays out a discrete card first (its caps labelled PPT/PPT1,
// the board's power) and the APU second (slowPPT/fastPPT), returning both
// hwmon directories. Caps and bounds are in watts here, microwatts on disk.
func powerCapCards(t *testing.T, slowMax, fastMax int) (dgpu, apu string) {
	t.Helper()
	dir := t.TempDir()
	swap(t, &sysDrmDir, dir)
	write := func(p, v string) {
		if err := os.WriteFile(p, []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	uw := func(w int) string { return strconv.Itoa(w * 1_000_000) }
	if err := os.MkdirAll(dir+"/drivers/amdgpu", 0o755); err != nil {
		t.Fatal(err)
	}
	card := func(n, l1, l2 string, max1, max2 int) string {
		dev := dir + "/" + n + "/device"
		hw := dev + "/hwmon/hwmon" + n[len(n)-1:]
		if err := os.MkdirAll(hw, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dir+"/drivers/amdgpu", dev+"/driver"); err != nil {
			t.Fatal(err)
		}
		write(hw+"/name", "amdgpu")
		write(hw+"/power1_label", l1)
		write(hw+"/power2_label", l2)
		write(hw+"/power1_cap", uw(10))
		write(hw+"/power2_cap", uw(12))
		write(hw+"/power1_cap_min", "0")
		write(hw+"/power2_cap_min", "0")
		write(hw+"/power1_cap_max", uw(max1))
		write(hw+"/power2_cap_max", uw(max2))
		return hw
	}
	dgpu = card("card0", "PPT", "PPT1", 200, 220)
	apu = card("card1", labelSlowPPT, labelFastPPT, slowMax, fastMax)
	return dgpu, apu
}

func readW(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return n / 1_000_000
}

// xboxAlly is the RC73YA's envelope: 4–20 W sustained, the firmware's top
// row boosting to 25 W.
func xboxAlly() *GPUPowerCap {
	return NewGPUPowerCap(driver.PowerEnvelope{
		TDPMin: 4, TDPMaxSafe: 20, TDPMaxForced: 20,
		StockProfilePPT: map[string]api.TDPState{"performance": {PL1SPL: 20, PL2SPPT: 20, FPPT: 25}},
	})
}

// TestPowerCapWritesTheAPUNeverADiscreteCard: the slowPPT/fastPPT labels
// pick the hwmon, wherever the APU sorts; the discrete card is untouched.
func TestPowerCapWritesTheAPUNeverADiscreteCard(t *testing.T) {
	dgpu, apu := powerCapCards(t, 29, 30)
	p := xboxAlly()
	if err := p.Apply(api.TDPState{PL1SPL: 15, FPPT: 18}); err != nil {
		t.Fatal(err)
	}
	if s, f := readW(t, apu+"/power1_cap"), readW(t, apu+"/power2_cap"); s != 15 || f != 18 {
		t.Errorf("APU caps %d/%d, want 15/18", s, f)
	}
	if s, f := readW(t, dgpu+"/power1_cap"), readW(t, dgpu+"/power2_cap"); s != 10 || f != 12 {
		t.Errorf("the discrete card was written: %d/%d", s, f)
	}
	got, err := p.Read()
	if err != nil || got != (api.TDPState{PL1SPL: 15, PL2SPPT: 15, FPPT: 18}) {
		t.Errorf("Read = %+v (%v)", got, err)
	}
}

// TestPowerCapBoundsNarrowNeverWiden: the kernel's 29/30 W (the same on
// every Van Gogh) leave the file's 20/25 W; a kernel that reports less wins.
func TestPowerCapBoundsNarrowNeverWiden(t *testing.T) {
	_, apu := powerCapCards(t, 29, 30)
	p := xboxAlly()
	env := p.Envelope()
	if env.TDPMin != 4 || env.TDPMaxForced != 20 || env.TDPMaxSafe != 20 || env.PL3 != (driver.PowerRange{Min: 4, Max: 25}) {
		t.Errorf("envelope %d/%d/%d PL3 %+v, want the file's 4/20/20 and 4–25", env.TDPMin, env.TDPMaxSafe, env.TDPMaxForced, env.PL3)
	}
	if err := p.Apply(api.TDPState{PL1SPL: 40, FPPT: 60}); err != nil {
		t.Fatal(err)
	}
	if s, f := readW(t, apu+"/power1_cap"), readW(t, apu+"/power2_cap"); s != 20 || f != 25 {
		t.Errorf("an over-range request wrote %d/%d, want 20/25", s, f)
	}
	if err := p.Apply(api.TDPState{PL1SPL: 12, FPPT: 6}); err != nil {
		t.Fatal(err)
	}
	if f := readW(t, apu+"/power2_cap"); f != 12 {
		t.Errorf("fast PPT %d below the slow 12", f)
	}

	_, _ = powerCapCards(t, 15, 18)
	env = p.Envelope()
	if env.TDPMaxForced != 15 || env.TDPMaxSafe != 15 || env.PL3.Max != 18 {
		t.Errorf("narrower kernel bounds: %d/%d PL3 %+v, want 15/15 and 18", env.TDPMaxSafe, env.TDPMaxForced, env.PL3)
	}
	if env := p.DeviceEnvelope(); env.TDPMaxForced != 20 {
		t.Errorf("DeviceEnvelope read the kernel: %d", env.TDPMaxForced)
	}
}

// TestPowerCapNeedsBothLabels: a machine whose only amdgpu caps are a
// discrete card's, or whose labels are not Van Gogh's, has no power control
// here, and nothing is written.
func TestPowerCapNeedsBothLabels(t *testing.T) {
	dgpu, apu := powerCapCards(t, 29, 30)
	if err := os.WriteFile(apu+"/power1_label", []byte("fastPPT\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if PowerCapAvailable() {
		t.Fatal("swapped labels accepted")
	}
	p := xboxAlly()
	if err := p.Apply(api.TDPState{PL1SPL: 15, FPPT: 18}); err == nil {
		t.Error("Apply with no slowPPT/fastPPT hwmon succeeded")
	}
	if _, err := p.Read(); err == nil {
		t.Error("Read with no slowPPT/fastPPT hwmon succeeded")
	}
	if s := readW(t, dgpu+"/power1_cap"); s != 10 {
		t.Errorf("the discrete card was written: %d", s)
	}
	if lines := p.PlanWrites(api.TDPState{PL1SPL: 15}); len(lines) != 2 || !strings.Contains(lines[0], "no amdgpu hwmon") {
		t.Errorf("PlanWrites = %q", lines)
	}
}
