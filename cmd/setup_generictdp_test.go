package cmd

import (
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/device"
)

// TestGenericTDPGrant: --generic-tdp grants the SMU only on a machine running
// generic-amd. Given on a machine with its own file it is refused; kept from
// an earlier setup that no longer applies, it is dropped, so an upgrade's
// plain setup never fails on it.
func TestGenericTDPGrant(t *testing.T) {
	generic, err := device.ConfigByID("generic-amd")
	if err != nil {
		t.Fatal(err)
	}
	z13, err := device.ConfigByID(z13ID)
	if err != nil {
		t.Fatal(err)
	}
	prev, prevSet, prevCPU := setupGenericTDP, setupGenericTDPSet, genericTDPCPU
	t.Cleanup(func() { setupGenericTDP, setupGenericTDPSet, genericTDPCPU = prev, prevSet, prevCPU })
	genericTDPCPU = func() (string, bool) { return "AMD Ryzen Z1 Extreme", true }

	for _, c := range []struct {
		name       string
		on, given  bool
		cfg        device.Config
		want       bool
		wantErrHas string
	}{
		{"not asked", false, false, generic, false, ""},
		{"asked, generic", true, true, generic, true, ""},
		{"kept, generic", true, false, generic, true, ""},
		{"asked, a machine's own file", true, true, z13, false, "generic AMD support"},
		{"kept, a machine's own file now", true, false, z13, false, ""},
	} {
		setupGenericTDP, setupGenericTDPSet = c.on, c.given
		got, err := genericTDPGrant(c.cfg)
		if got != c.want || (err != nil) != (c.wantErrHas != "") ||
			(err != nil && !strings.Contains(err.Error(), c.wantErrHas)) {
			t.Errorf("%s: %v, %v; want %v, error containing %q", c.name, got, err, c.want, c.wantErrHas)
		}
	}

	// A CPU without a range: nothing the mailbox would serve.
	genericTDPCPU = func() (string, bool) { return "AMD RYZEN AI MAX+ 395", false }
	setupGenericTDP, setupGenericTDPSet = true, true
	if got, err := genericTDPGrant(generic); got || err == nil || !strings.Contains(err.Error(), "MAX+ 395") {
		t.Errorf("asked on a CPU without a range: %v, %v", got, err)
	}
	setupGenericTDPSet = false
	if got, err := genericTDPGrant(generic); got || err != nil {
		t.Errorf("kept on a CPU without a range: %v, %v; want dropped", got, err)
	}
}
