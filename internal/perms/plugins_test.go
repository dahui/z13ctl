package perms

// plugins_test.go — a plugin's [[perms]] as grants: the rules they render
// (a golden), the guards every entry meets whoever wrote it, and the boot
// pass refusing a file whose symlinks lead out of what may be granted.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

func iface(n int) *int { return &n }

// samplePlugin asks for one of everything: a hidraw interface, a read-only
// input node, a named sysfs class, and the free form over cpufreq.
func samplePlugin() plugin.Manifest {
	return plugin.Manifest{ID: "amd-pstate", Perms: []plugin.PermSpec{
		{Kind: plugin.PermHIDRaw, Why: "RGB controller", USB: "1a86:fe00", Interface: iface(2), Write: true},
		{Kind: plugin.PermInput, Why: "a back button", Name: "Some Gamepad", USB: "1a86:fe00", Interface: iface(0)},
		{Kind: plugin.PermSysfs, Why: "fan readings", Class: plugin.SysfsHwmon, Match: "oxpec", Files: []string{"fan1_input"}},
		{Kind: plugin.PermSysfs, Why: "energy preference and frequency limits",
			Dir: "/sys/devices/system/cpu/cpufreq/policy*", Write: true,
			Files: []string{"energy_performance_preference", "scaling_min_freq", "scaling_max_freq"}},
	}}
}

func TestPluginGrantsGolden(t *testing.T) {
	z13 := mustFor(t, configByID(t, "asus-rog-flow-z13-2025"))
	pg, err := ForPlugin(samplePlugin())
	if err != nil {
		t.Fatal(err)
	}
	g, err := z13.With(pg)
	if err != nil {
		t.Fatal(err)
	}
	got := g.Rules(testHeader(g.Device))
	if bad := CheckRules(got); bad != nil {
		t.Fatalf("rules with a plugin's grants fail their own checks: %v", bad)
	}
	path := filepath.Join("testdata", "plugin-amd-pstate.golden")
	if *update {
		if werr := os.WriteFile(path, []byte(got), 0o644); werr != nil {
			t.Fatal(werr)
		}
		return
	}
	golden, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no golden (run with -update and review it): %v", err)
	}
	if string(golden) != got {
		t.Errorf("rules differ from %s (run with -update and review the diff)\n--- got ---\n%s", path, got)
	}
	if back, ok := ParseGrants(got); !ok || len(back.Sysfs) != len(g.Sysfs) {
		t.Error("the grant record does not carry the plugin's grants, so setup could not take them back")
	}
}

// TestPluginGrantsRefuse: what no manifest gets, whoever installed it.
func TestPluginGrantsRefuse(t *testing.T) {
	sysfs := func(dir string, files ...string) plugin.PermSpec {
		return plugin.PermSpec{Kind: plugin.PermSysfs, Why: "x", Dir: dir, Files: files, Write: true}
	}
	for name, p := range map[string]plugin.PermSpec{
		"a dir outside /sys":        sysfs("/etc/udev", "rules"),
		"a dir climbing out":        sysfs("/sys/devices/../../etc", "passwd"),
		"debugfs":                   sysfs("/sys/kernel/debug/x", "y"),
		"tracing":                   sysfs("/sys/kernel/tracing/events", "enable_x"),
		"the ACPI tables":           sysfs("/sys/firmware/acpi/tables", "MSDM"),
		"system sleep":              sysfs("/sys/power/x", "state"),
		"module parameters":         sysfs("/sys/module/ryzen_smu/parameters", "x"),
		"a glob in the first level": sysfs("/sys/*/system", "x"),
		"a glob in the second":      sysfs("/sys/devices/*/cpu", "x"),
		"a quote in the dir":        sysfs(`/sys/class/hwmon/a"b`, "x"),
		"bind":                      sysfs("/sys/bus/hid/drivers/hid-generic", "bind"),
		"a glob reaching bind":      sysfs("/sys/bus/hid/drivers/hid-generic", "bi*"),
		"a file below the dir":      sysfs("/sys/class/hwmon/hwmon0", "device/x"),
		"a dir and a class": {Kind: plugin.PermSysfs, Why: "x", Dir: "/sys/class/hwmon/hwmon0",
			Class: plugin.SysfsHwmon, Match: "x", Files: []string{"x1"}},
		"a writable input node": {Kind: plugin.PermInput, Why: "x", Name: "Pad", Write: true},
		"a whole hidraw device": {Kind: plugin.PermHIDRaw, Why: "x", USB: "1a86:fe00"},
		"a udev substitution":   {Kind: plugin.PermInput, Why: "x", Name: "Pad$kernel"},
		"a newline in why":      {Kind: plugin.PermHIDRaw, Why: "x\nRUN+=\"/bin/sh\"", USB: "1a86:fe00", Interface: iface(1)},
	} {
		if _, err := ForPlugin(plugin.Manifest{ID: "bad", Perms: []plugin.PermSpec{p}}); err == nil {
			t.Errorf("%s: granted", name)
		}
	}
}

// TestADeniedTreeIsRefusedForEveryGrant: Validate holds voltaire's own
// grants to the same trees, so no path into one reaches the rules file.
func TestADeniedTreeIsRefusedForEveryGrant(t *testing.T) {
	g := Grants{Device: "x", Sysfs: []Sysfs{{Capability: "x", Dir: "/sys/kernel/security/apparmor", Files: []string{"x"}}}}
	if err := g.Validate(); err == nil {
		t.Error("a grant into securityfs validated")
	}
}

// TestTheBootPassFollowsNoLinkOutOfSysfs: a file the glob finds that is a
// link out of /sys, or into a denied tree, is left alone.
func TestTheBootPassFollowsNoLinkOutOfSysfs(t *testing.T) {
	tr := newTree(t)
	secret := tr.file("/etc/secret", "x", 0o600)
	debug := tr.file("/sys/kernel/debug/knob", "0", 0o600)
	ok := tr.file("/sys/devices/system/cpu/cpufreq/policy0/scaling_min_freq", "400000", 0o644)
	dir := root + "/sys/devices/system/cpu/cpufreq/policy0"
	for name, target := range map[string]string{"leak": secret, "dbg": debug} {
		if err := os.Symlink(target, dir+"/"+name); err != nil {
			t.Fatal(err)
		}
	}
	g := Grants{Device: "x", Sysfs: []Sysfs{{Capability: "plugin x", Dir: "/sys/devices/system/cpu/cpufreq/policy*",
		Files: []string{"scaling_min_freq", "leak", "dbg"}, Write: true}}}
	var out strings.Builder
	res := Apply(g, nil, Options{Group: "g", GID: tr.gid + 1, Out: &out})
	if res.Skipped != 2 || !strings.Contains(out.String(), "outside /sys") || !strings.Contains(out.String(), "never granted") {
		t.Errorf("result %+v, output:\n%s", res, out.String())
	}
	for _, p := range []string{"/etc/secret", "/sys/kernel/debug/knob"} {
		if m := tr.mode(p); m != 0o600 {
			t.Errorf("%s mode %04o: the link was followed", p, m)
		}
	}
	_ = ok
}
