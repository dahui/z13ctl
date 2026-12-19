package daemon

import (
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/safety"
)

// Plugin-served stand-ins: the in-memory drivers, marked as the fakehw
// plugin's (plughost.Remote).
type (
	pluginFans    struct{ *memFans }
	pluginBattery struct{ *memBattery }
	// brokenRemoteBattery is a plugin battery whose read fails as a wedged
	// EC's would.
	brokenRemoteBattery struct{ *memBattery }
	brokenBattery       struct{ *memBattery }
)

func (pluginFans) PluginID() string          { return "fakehw" }
func (pluginBattery) PluginID() string       { return "fakehw" }
func (brokenRemoteBattery) PluginID() string { return "fakehw" }
func (b brokenRemoteBattery) Status() (driver.BatteryStatus, error) {
	return driver.BatteryStatus{}, syscall.ENODEV
}
func (b brokenBattery) Status() (driver.BatteryStatus, error) {
	return driver.BatteryStatus{}, syscall.ENODEV
}

// pluginFanDaemon is fakeDaemon with its fans served by the fakehw plugin and
// the power limits at pl1.
func pluginFanDaemon(t *testing.T, pl1 int) (*Daemon, *hwLog, *memPower) {
	t.Helper()
	d, log := fakeDaemon(t)
	fans := pluginFans{d.hw.Fans.(*memFans)}
	env := d.hw.Power.Envelope()
	power := &memPower{log: log, env: env, state: api.TDPState{PL1SPL: pl1, PL2SPPT: pl1, FPPT: pl1}}
	d.hw.Fans, d.hw.Power = fans, safety.NewEngine(fans, power)
	return d, log, power
}

// TestAFanPluginGoingDownLowersAHighLimit: with the fans' plugin gone nothing
// holds the floor, so a sustained limit above the safe maximum comes down;
// one at or below it, or another plugin going down, changes nothing.
func TestAFanPluginGoingDownLowersAHighLimit(t *testing.T) {
	d, log, power := pluginFanDaemon(t, 0)
	safe := d.env().TDPMaxSafe

	power.state.PL1SPL = safe + 10
	d.onPluginDown("fakehw")
	if power.state.PL1SPL > safe {
		t.Errorf("PL1 left at %d, above the safe %d", power.state.PL1SPL, safe)
	}
	if !slices.ContainsFunc(log.all(), func(w string) bool { return strings.HasPrefix(w, "power.apply") }) {
		t.Errorf("no power write: %v", log.all())
	}

	for name, tc := range map[string]struct {
		pl1    int
		plugin string
	}{
		"a limit at the safe maximum": {safe, "fakehw"},
		"another plugin":              {safe + 10, "other"},
	} {
		d, log, power := pluginFanDaemon(t, tc.pl1)
		d.onPluginDown(tc.plugin)
		if w := log.all(); len(w) != 0 || power.state.PL1SPL != tc.pl1 {
			t.Errorf("%s: wrote %v", name, w)
		}
	}
}

// TestAPluginRestartReappliesTheChargeLimit: the daemon owns the limit, and
// a battery plugin that restarted has forgotten it.
func TestAPluginRestartReappliesTheChargeLimit(t *testing.T) {
	d, log := fakeDaemon(t)
	d.hw.Battery = pluginBattery{d.hw.Battery.(*memBattery)}
	d.state.Battery = 80
	d.onPluginRestart("other")
	if len(log.all()) != 0 {
		t.Errorf("another plugin's restart wrote %v", log.all())
	}
	d.onPluginRestart("fakehw")
	if w := log.all(); !slices.Equal(w, []string{"battery.limit 80"}) {
		t.Errorf("writes %v", w)
	}
}

// TestAPluginBatteryIsNotTheEC: a plugin battery's failed read is the
// plugin's problem, never an EC wedge latched against every other driver.
func TestAPluginBatteryIsNotTheEC(t *testing.T) {
	d, _ := fakeDaemon(t)
	mem := d.hw.Battery.(*memBattery)
	d.hw.Battery = brokenRemoteBattery{mem}
	if s := d.probeEC(); s != ecReady {
		t.Errorf("a failing plugin battery probed as %v", s)
	}
	d.hw.Battery = brokenBattery{mem}
	if s := d.probeEC(); s != ecWedged {
		t.Errorf("a failing compiled-in battery probed as %v, want wedged", s)
	}
}

func TestPluginStatusWithNoPlugins(t *testing.T) {
	d, _ := fakeDaemon(t)
	resp := d.dispatch(request{Cmd: api.CmdPluginStatus})
	if !resp.OK || len(resp.Plugins) != 0 {
		t.Errorf("plugin-status = %+v", resp)
	}
}

// TestBoostOffIsPutBack: power-profiles-daemon turns per-policy boost back on
// with every profile change; a stored off is re-applied, and nothing else is
// touched.
func TestBoostOffIsPutBack(t *testing.T) {
	for name, tc := range map[string]struct {
		want   *bool
		hwOn   bool
		writes []string
	}{
		"a stored off, boost on":    {ptr(false), true, []string{"boost false"}},
		"a stored off, boost off":   {ptr(false), false, nil},
		"a stored on, boost off":    {ptr(true), false, nil},
		"a stored on, boost on":     {ptr(true), true, nil},
		"no stored choice, off":     {nil, false, nil},
		"no stored choice, it's on": {nil, true, nil},
	} {
		d, log := fakeDaemon(t)
		d.hw.CPUBoost.(*memBoost).on = tc.hwOn
		d.state.CPUBoost = tc.want
		d.reassertBoost()
		if w := log.all(); !slices.Equal(w, tc.writes) {
			t.Errorf("%s: writes %v, want %v", name, w, tc.writes)
		}
	}
}

func ptr[T any](v T) *T { return &v }
