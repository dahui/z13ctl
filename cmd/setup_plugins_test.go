package cmd

// setup_plugins_test.go — what setup grants for plugins: a packaged one the
// device file names; a user's only with --user-plugins, from the report run
// as that user; never one whose [[perms]] fail their checks.

import (
	"errors"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/perms"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

func cpufreqPerm(why string) plugin.PermSpec {
	return plugin.PermSpec{Kind: plugin.PermSysfs, Why: why, Dir: "/sys/devices/system/cpu/cpufreq/policy*",
		Files: []string{"energy_performance_preference"}, Write: true}
}

// z13With is the Z13's device file naming feature plugins.
func z13With(t *testing.T, ids ...string) func() (device.Config, error) {
	t.Helper()
	return func() (device.Config, error) {
		c, err := device.ConfigByID(z13ID)
		if err != nil {
			return c, err
		}
		tg := *c.Toggles
		tg.Plugins = ids
		c.Toggles = &tg
		return c, nil
	}
}

func TestSetupGrantsANamedPackagedPlugin(t *testing.T) {
	r := newSetupRig(t)
	matchConfig = z13With(t, "pstate")
	r.trusted = []plugin.Manifest{
		{ID: "pstate", Packaged: true, Perms: []plugin.PermSpec{cpufreqPerm("energy preference")}},
		{ID: "unnamed", Packaged: true, Perms: []plugin.PermSpec{cpufreqPerm("unnamed")}},
	}
	if err := runSetup(); err != nil {
		t.Fatal(err)
	}
	rules := r.read(t, rulesPath)
	if !strings.Contains(rules, "plugin pstate: energy preference") || strings.Contains(rules, "unnamed") {
		t.Errorf("rules:\n%s", rules)
	}
	if len(r.reportedFor) != 0 {
		t.Errorf("a user's plugins were read without --user-plugins: %v", r.reportedFor)
	}
}

func TestUserPluginsNeedTheOptIn(t *testing.T) {
	r := newSetupRig(t)
	matchConfig = z13With(t)
	r.report = plugin.Report{Device: z13ID, Plugins: []plugin.ReportPlugin{
		{ID: "mine", Perms: []plugin.PermSpec{cpufreqPerm("my energy preference")}},
		{ID: "bad", Perms: []plugin.PermSpec{{Kind: plugin.PermSysfs, Why: "x", Dir: "/sys/kernel/debug/x", Files: []string{"y"}}}},
	}}
	if err := runSetup(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.read(t, rulesPath), "my energy preference") {
		t.Fatal("a user's plugin was granted without --user-plugins")
	}

	setupUserPlugins = "jeff"
	if err := runSetup(); err != nil {
		t.Fatal(err)
	}
	rules := r.read(t, rulesPath)
	if !strings.Contains(rules, "plugin mine: my energy preference") || strings.Contains(rules, "debug") {
		t.Errorf("rules with --user-plugins:\n%s", rules)
	}
	if unit := r.read(t, servicePath); !strings.Contains(unit, "--user-plugins=jeff\n") {
		t.Errorf("the boot pass is not told whose plugins:\n%s", unit)
	}

	// A plain run (a package upgrade's) keeps the choice; =none drops it,
	// and the next run takes the grant back.
	setupUserPlugins, setupUserPluginsSet = "", false
	r.reportedFor = nil
	if err := runSetup(); err != nil || len(r.reportedFor) != 1 {
		t.Fatalf("a plain run did not keep --user-plugins (%v, read %v)", err, r.reportedFor)
	}
	setupUserPlugins, setupUserPluginsSet = "none", true
	r.revertedSets = nil
	if err := runSetup(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.read(t, rulesPath), "my energy preference") || len(r.revertedSets) == 0 ||
		!strings.Contains(strings.Join(sysfsWhys(r.revertedSets[0][0].Sysfs), ","), "my energy preference") {
		t.Errorf("=none left the grant or did not take it back (reverted %+v)", r.revertedSets)
	}
}

func sysfsWhys(s []perms.Sysfs) []string {
	var out []string
	for _, x := range s {
		out = append(out, x.Why)
	}
	return out
}

// TestAUserReportForAnotherDeviceGrantsNothing: the user's files describe
// the machine as something else, so their plugins are not this device's.
func TestAUserReportForAnotherDeviceGrantsNothing(t *testing.T) {
	r := newSetupRig(t)
	setupUserPlugins = "jeff"
	r.report = plugin.Report{Device: "fake-handheld", Plugins: []plugin.ReportPlugin{{ID: "mine", Perms: []plugin.PermSpec{cpufreqPerm("mine")}}}}
	if err := runSetup(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.read(t, rulesPath), "plugin mine") {
		t.Error("granted a plugin of another device's file")
	}
}

// TestUserPluginsReportFailure: a full run refuses (it would otherwise take
// the grants back); the boot pass goes on with the rest.
func TestUserPluginsReportFailure(t *testing.T) {
	r := newSetupRig(t)
	setupUserPlugins, r.reportErr = "jeff", errors.New("home not mounted")
	if err := runSetup(); err == nil {
		t.Error("a full run went on without the user's report")
	}
	permsOnlyFlag = true
	if err := runSetup(); err != nil || len(r.applied) != 1 {
		t.Errorf("the boot pass: %v, applied %d", err, len(r.applied))
	}
}

func TestBareUserPluginsNeedsSudo(t *testing.T) {
	newSetupRig(t)
	t.Setenv("SUDO_USER", "")
	setupUserPlugins = sudoUser
	if err := runSetup(); err == nil || !strings.Contains(err.Error(), "ran sudo") {
		t.Errorf("err = %v", err)
	}
	t.Setenv("SUDO_USER", "jeff")
	if owner, err := userPluginsOwner(); err != nil || owner != "jeff" {
		t.Errorf("owner %q, %v", owner, err)
	}
	for _, bad := range []string{"root", "a b", "x\n", "--group"} {
		setupUserPlugins = bad
		if _, err := userPluginsOwner(); err == nil {
			t.Errorf("--user-plugins=%q accepted", bad)
		}
	}
}

// z13ID is the Z13's device file.
const z13ID = "asus-rog-flow-z13-2025"
