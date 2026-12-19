package amd

// cputable.go — power-limit ranges per CPU, for a machine with no device file
// of its own (the "amd-smu-cpu" power method, generic-amd's opt-in TDP).
//
// A safe power limit belongs to a chassis, not a chip: these are the ranges
// the CPU is specified for, and a thin laptop may not cool the top of them.
// That is why the method is opt-in (setup --generic-tdp) and the device page
// says so. The numbers are Handheld Daemon's (hhd-dev/hhd 960ebb2,
// src/adjustor/core/const.py, CPU_DATA and its DEV_PARAMS_* tables): the "smin",
// "default" and "smax" columns, never its overclock "max". The 30 W class is
// AMD's 15–30 W cTDP range for those parts.
//
// Left out on purpose: the Ryzen AI MAX (Strix Halo). hhd gives it 4–120 W,
// the chip's ceiling; the machines it ships in run from about 55 W (the
// ROG Flow Z13, measured safe to 75 W with its fan floor) to 120 W, so no one
// range is safe for an unknown one. Such a machine needs a device file.

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// CPUClass is a CPU's power-limit range and defaults, in watts. Only the
// sustained (STAPM) range is kept: NewSMUPower holds the slow and fast limits
// to it as well, which is tighter than hhd's own slow/fast maxima (32 and
// 41 W in the 30 W class). The defaults are what voltaire holds on the
// firmware profile it pins, as hhd applies them when its TDP is enabled.
type CPUClass struct {
	Name     string // for logs and the reason a range was chosen ("30 W")
	Min, Max int    // the sustained limit's range (hhd's smin and smax)
	// The defaults: STAPM, slow and fast PPT.
	STAPM, Slow, Fast int
}

// Envelope is the class as a power envelope: TDPMin..TDPMax, with no
// separate safe maximum (there is no fan control for a floor to use), and
// the defaults as the stock row of the firmware profile held. The row is a
// default to write on a reset, not this machine's firmware limits, which
// nothing measured (StockIsDefault).
func (c CPUClass) Envelope(base driver.PowerEnvelope, profile string) driver.PowerEnvelope {
	base.TDPMin, base.TDPMaxSafe, base.TDPMaxForced = c.Min, c.Max, c.Max
	base.StockProfilePPT = map[string]api.TDPState{profile: {PL1SPL: c.STAPM, PL2SPPT: c.Slow, FPPT: c.Fast}}
	base.StockIsDefault = true
	return base
}

var (
	class30W = CPUClass{Name: "30 W", Min: 4, Max: 30, STAPM: 15, Slow: 20, Fast: 25}
	class25W = CPUClass{Name: "25 W", Min: 4, Max: 25, STAPM: 15, Slow: 20, Fast: 25}
	class18W = CPUClass{Name: "18 W", Min: 5, Max: 18, STAPM: 15, Slow: 15, Fast: 15}
)

// cpuTable maps a fragment of cpuinfo's model name to its class. The first
// fragment found wins, so a longer name comes before one it contains
// ("Ryzen Z1 Extreme" before "Ryzen Z1"). Model numbers are matched without
// the series digit, which hhd's own table gets wrong for the 6600U.
var cpuTable = []struct {
	fragment string
	class    CPUClass
}{
	{"Ryzen Z1 Extreme", class30W},
	{"Ryzen Z1", class30W},
	{"5560U", class18W},
	{"5700U", class25W},
	{"5800U", class25W},
	{"6600U", class30W},
	{"6800U", class30W},
	{"7840U", class30W},
	{"8840U", class30W},
	{"HX 370", class30W},
	{"HX 360", class30W},
}

// CPUClassFor returns the class for a cpuinfo model name, false when the
// table has none.
func CPUClassFor(modelName string) (CPUClass, bool) {
	for _, e := range cpuTable {
		if strings.Contains(modelName, e.fragment) {
			return e.class, true
		}
	}
	return CPUClass{}, false
}

// CPUModelName is the first CPU's model name from cpuinfo ("AMD Ryzen Z1
// Extreme").
func CPUModelName() (string, error) {
	data, err := os.ReadFile(procCPUInfoPath)
	if err != nil {
		return "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(key) == "model name" {
			return strings.TrimSpace(val), nil
		}
	}
	return "", fmt.Errorf("%s: no model name", procCPUInfoPath)
}
