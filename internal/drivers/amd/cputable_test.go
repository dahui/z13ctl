package amd

import (
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// TestCPUClassFor: model names as cpuinfo writes them, the longer name
// first, and the Strix Halo left out.
func TestCPUClassFor(t *testing.T) {
	for name, want := range map[string]string{
		"AMD Ryzen Z1 Extreme":                    "30 W",
		"AMD Ryzen Z1":                            "30 W",
		"AMD Ryzen 5 6600U with Radeon Graphics":  "30 W", // hhd keys it "Ryzen 7", which never matches
		"AMD Ryzen 7 5800U with Radeon Graphics":  "25 W",
		"AMD Ryzen 5 5560U with Radeon Graphics":  "18 W",
		"AMD Ryzen AI 9 HX 370 w/ Radeon 890M":    "30 W",
		"AMD RYZEN AI MAX+ 395 w/ Radeon 8060S":   "",
		"AMD Ryzen 9 7945HX with Radeon Graphics": "",
		"Intel(R) Core(TM) Ultra 7 155H":          "",
	} {
		c, ok := CPUClassFor(name)
		if ok != (want != "") || c.Name != want {
			t.Errorf("%q: class %q (%v), want %q", name, c.Name, ok, want)
		}
	}
	for _, e := range cpuTable {
		c := e.class
		if c.Min <= 0 || c.Min >= c.Max || c.STAPM < c.Min || c.STAPM > c.Max {
			t.Errorf("%s: range %d–%d with default %d", e.fragment, c.Min, c.Max, c.STAPM)
		}
	}
}

func TestCPUClassEnvelope(t *testing.T) {
	base := driver.PowerEnvelope{Limits: []driver.PowerLimitSpec{{ID: "pl1"}}}
	env := class30W.Envelope(base, "balanced")
	if env.TDPMin != 4 || env.TDPMaxSafe != 30 || env.TDPMaxForced != 30 || len(env.Limits) != 1 {
		t.Errorf("envelope %+v", env)
	}
	if env.StockProfilePPT["balanced"] != (api.TDPState{PL1SPL: 15, PL2SPPT: 20, FPPT: 25}) {
		t.Errorf("stock rows %+v", env.StockProfilePPT)
	}
}

func TestCPUModelName(t *testing.T) {
	f := newFakeSysfs(t)
	f.withCPU(t, "AuthenticAMD", 0x19, 116)
	if got, err := CPUModelName(); err != nil || got != "test" {
		t.Errorf("model name %q (%v)", got, err)
	}
	f.writeFile(t, procCPUInfoPath, "processor\t: 0\n")
	if _, err := CPUModelName(); err == nil {
		t.Error("cpuinfo without a model name read as one")
	}
}
