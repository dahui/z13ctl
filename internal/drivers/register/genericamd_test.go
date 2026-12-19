package register

// genericamd_test.go — amd-smu-cpu, generic-amd's opt-in TDP: what it needs
// (a CPU in the table, ryzen_smu, the administrator's grant), what it says
// when one is missing, and the envelope it serves when all three are there.

import (
	"errors"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
)

func genericAMD(t *testing.T, model string, writable bool) *device.Device {
	t.Helper()
	prevName, prevW := cpuModelName, smuWritable
	cpuModelName = func() (string, error) {
		if model == "" {
			return "", errors.New("no cpuinfo")
		}
		return model, nil
	}
	smuWritable = func() bool { return writable }
	t.Cleanup(func() { cpuModelName, smuWritable = prevName, prevW })
	c, err := device.ConfigByID("generic-amd")
	if err != nil {
		t.Fatal(err)
	}
	d, err := device.Assemble(c)
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	return d
}

func TestGenericTDPSaysWhatIsMissing(t *testing.T) {
	for _, c := range []struct {
		name, model string
		writable    bool
		want        string
	}{
		{"a CPU the table lacks", "AMD RYZEN AI MAX+ 395 w/ Radeon 8060S", true, "no power-limit range for this CPU (AMD RYZEN AI MAX+ 395"},
		{"no cpuinfo", "", true, "no power-limit range"},
		{"not opted in", "AMD Ryzen Z1 Extreme", false, "sudo voltaire setup --generic-tdp"},
	} {
		d := genericAMD(t, c.model, c.writable)
		if d.Power != nil {
			t.Errorf("%s: power assembled", c.name)
		}
		if got := d.Missing("power", ""); !strings.Contains(got, c.want) {
			t.Errorf("%s: reason %q, want it to contain %q", c.name, got, c.want)
		}
		if d.ProfilePin != "" {
			t.Errorf("%s: the firmware profile is pinned with no power control to protect", c.name)
		}
	}

	prev := smuMissing
	smuMissing = func(what string) string { return what + " needs the ryzen_smu kernel module" }
	t.Cleanup(func() { smuMissing = prev })
	if got := genericAMD(t, "AMD Ryzen Z1 Extreme", true).Missing("power", ""); !strings.Contains(got, "ryzen_smu") {
		t.Errorf("without the module: %q", got)
	}
}

func TestGenericTDPServesTheCPUsRange(t *testing.T) {
	d := genericAMD(t, "AMD Ryzen 7 7840U w/ Radeon 780M Graphics", true)
	if d.Power == nil {
		t.Fatalf("no power control: %q", d.Missing("power", ""))
	}
	env := d.Power.Envelope()
	if env.TDPMin != 4 || env.TDPMaxSafe != 30 || env.TDPMaxForced != 30 {
		t.Errorf("envelope %d/%d/%d, want the 30 W class's 4/30/30", env.TDPMin, env.TDPMaxSafe, env.TDPMaxForced)
	}
	if env.PL2.Max != 30 || env.PL3.Max != 30 {
		t.Errorf("slow/fast max %d/%d: held to the sustained range", env.PL2.Max, env.PL3.Max)
	}
	if row := env.StockProfilePPT["balanced"]; row != (api.TDPState{PL1SPL: 15, PL2SPPT: 20, FPPT: 25}) {
		t.Errorf("held profile's row %+v, want the table's defaults under balanced", row)
	}
	if d.ProfilePin != "balanced" || !d.PowerSlider {
		t.Errorf("pin %q slider %v, want balanced held and the one slider", d.ProfilePin, d.PowerSlider)
	}
}
