package perms

import (
	"reflect"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/device"
)

// TestCheckRulesRefuses is CheckRules' negative control: each line is one a
// rules file must never carry, appended to a file that passes, and each must
// be refused.
func TestCheckRulesRefuses(t *testing.T) {
	good := mustFor(t, configByID(t, "asus-rog-flow-z13-2025")).Rules(testHeader("asus-rog-flow-z13-2025"))
	if err := CheckRules(good); err != nil {
		t.Fatalf("the Z13's own rules fail: %v", err)
	}
	for name, line := range map[string]string{
		"an assignment that is not a grant":        `KERNEL=="sda", MODE="0666"`,
		"an input grant with no keyboard guard":    `ACTION=="add", SUBSYSTEM=="input", KERNEL=="event*", ATTRS{name}=="x", MODE="0640", GROUP="users"`,
		"a writable input grant":                   `ACTION=="add", SUBSYSTEM=="input", KERNEL=="event*", ATTRS{name}=="x", ENV{ID_INPUT_KEYBOARD}!="1", MODE="0660", GROUP="users"`,
		"a hidraw grant for a whole device":        `SUBSYSTEM=="hidraw", ATTRS{idVendor}=="0b05", ATTRS{idProduct}=="1a30", MODE="0660", GROUP="users"`,
		"a hidraw grant that runs something":       `SUBSYSTEM=="hidraw", ATTRS{idVendor}=="0b05", ATTRS{idProduct}=="1a30", ENV{ID_USB_INTERFACE_NUM}=="00", MODE="0660", RUN+="/bin/true"`,
		"a RUN that is not the grant loop":         `ACTION=="add", SUBSYSTEM=="hwmon", RUN+="/bin/sh -c 'rm -rf /'"`,
		"a loop with a second command":             `ACTION=="add", SUBSYSTEM=="hwmon", RUN+="/bin/sh -c 'for f in /sys%p/pwm1; do [ -e \"$$f\" ] || continue; chgrp users \"$$f\" && chmod g+w \"$$f\"; done'", RUN+="/bin/sh -c 'for f in x; done'"`,
		"a loop that does not skip a missing file": `ACTION=="add", SUBSYSTEM=="hwmon", RUN+="/bin/sh -c 'for f in /sys%p/pwm1; do [ -e \"$$f\" ] && chgrp users \"$$f\" && chmod g+w \"$$f\"; done'"`,
		"a bare $f":                 `ACTION=="add", SUBSYSTEM=="hwmon", RUN+="/bin/sh -c 'for f in /sys%p/pwm1; do [ -e \"$$f\" ] || continue; chgrp users \"$f\" && chmod g+w \"$$f\"; done'"`,
		"a writable energy counter": `ACTION=="add", SUBSYSTEM=="powercap", RUN+="/bin/sh -c 'for f in /sys%p/energy_uj; do [ -e \"$$f\" ] || continue; chgrp users \"$$f\" && chmod g+w \"$$f\"; done'"`,
	} {
		if err := CheckRules(good + line + "\n"); err == nil {
			t.Errorf("%s: accepted:\n  %s", name, line)
		}
	}
	if err := CheckRules(strings.Replace(good, Marker, "# not ours", 1)); err == nil {
		t.Error("accepted a file with no marker")
	}
}

// TestValidateRefuses is Validate's negative control: each mutation of a good
// grant set is a value that could break out of a udev string or reach a file
// outside /sys, and each must be refused.
func TestValidateRefuses(t *testing.T) {
	base := mustFor(t, configByID(t, "asus-rog-flow-z13-2025"))
	if err := base.Validate(); err != nil {
		t.Fatalf("the Z13's own grants fail: %v", err)
	}
	clone := func() Grants {
		g := base
		g.HIDRaw = append([]HIDRaw(nil), base.HIDRaw...)
		g.Input = append([]Input(nil), base.Input...)
		g.Sysfs = append([]Sysfs(nil), base.Sysfs...)
		return g
	}
	for name, mutate := range map[string]func(*Grants){
		"a quote in an input name":   func(g *Grants) { g.Input[0].Name = `x", MODE="0666` },
		"a newline in an input name": func(g *Grants) { g.Input[0].Name = "x\nKERNEL==\"sda\"" },
		"a glob in an input name":    func(g *Grants) { g.Input[0].Name = "Asus*" },
		"a $ in an input name":       func(g *Grants) { g.Input[0].Name = "$kernel" },
		"a glob in a DMI vendor": func(g *Grants) {
			g.Input[0].DMI = []device.Match{{Vendor: "ASUS*", Product: "x"}}
		},
		"an uppercase usb id":         func(g *Grants) { g.HIDRaw[0].USB = "0B05:1A30" },
		"a usb id with a quote":       func(g *Grants) { g.HIDRaw[0].USB = `0b05:1a3"` },
		"an interface out of range":   func(g *Grants) { g.HIDRaw[0].Interface = 256 },
		"a directory outside /sys":    func(g *Grants) { g.Sysfs[0].Dir = "/etc" },
		"a directory climbing out":    func(g *Grants) { g.Sysfs[0].Dir = "/sys/../etc" },
		"a file climbing out":         func(g *Grants) { g.Sysfs[0].Files = []string{"../../etc/shadow"} },
		"a file with a quote":         func(g *Grants) { g.Sysfs[0].Files = []string{"pwm1'; rm -rf /; '"} },
		"a file with a space":         func(g *Grants) { g.Sysfs[0].Files = []string{"pwm1 /etc/shadow"} },
		"no files":                    func(g *Grants) { g.Sysfs[0].Files = nil },
		"a RUN in the udev match":     func(g *Grants) { g.Sysfs[0].Udev = `SUBSYSTEM=="hwmon", RUN+="/bin/true"` },
		"an assignment in the match":  func(g *Grants) { g.Sysfs[0].Udev = `SUBSYSTEM="hwmon"` },
		"a quote in a where value":    func(g *Grants) { g.Sysfs[0].Where = &Attr{File: "name", Value: `x"`} },
		"a path in a where attribute": func(g *Grants) { g.Sysfs[0].Where = &Attr{File: "../name", Value: "x"} },
		"a bad device id":             func(g *Grants) { g.Device = "Z13\n" },
	} {
		g := clone()
		mutate(&g)
		if err := g.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestACommentCannotStartARule: a description with a newline in it would end
// its comment line and put the rest of it in the rules file as a rule.
func TestACommentCannotStartARule(t *testing.T) {
	g := mustFor(t, configByID(t, "asus-rog-flow-z13-2025"))
	g.HIDRaw = append([]HIDRaw(nil), g.HIDRaw...)
	g.HIDRaw[0].Why = "lighting\nKERNEL==\"sda\", MODE=\"0666\""
	h := testHeader("asus-rog-flow-z13-2025")
	h.Version = "1.0\nKERNEL==\"sdb\", MODE=\"0666\""
	rules := g.Rules(h)
	if err := CheckRules(rules); err != nil {
		t.Fatalf("a description reached the rules as a rule: %v", err)
	}
	for _, l := range ruleLines(rules) {
		if strings.HasPrefix(l, "KERNEL==") {
			t.Errorf("a description became a rule: %s", l)
		}
	}
}

// TestParseGrantsRoundTrips: the record a rules file carries reads back as
// exactly the grants it was rendered from, and a missing or tampered record
// reads as nothing (the caller then revokes nothing it cannot name).
func TestParseGrantsRoundTrips(t *testing.T) {
	for _, c := range configs(t) {
		want := mustFor(t, c)
		got, ok := ParseGrants(want.Rules(testHeader(c.Device.ID)))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: record reads back as %+v (ok %v), want %+v", c.Device.ID, got, ok, want)
		}
	}
	rules := mustFor(t, configByID(t, "asus-rog-flow-z13-2025")).Rules(testHeader("asus-rog-flow-z13-2025"))
	for name, content := range map[string]string{
		"no record":     strings.ReplaceAll(rules, grantsPrefix, "# "),
		"broken JSON":   strings.Replace(rules, grantsPrefix+"{", grantsPrefix+"{{", 1),
		"unsafe values": strings.Replace(rules, `"Dir":"/sys/class/platform-profile/*"`, `"Dir":"/etc"`, 1),
	} {
		if g, ok := ParseGrants(content); ok || !g.Empty() {
			t.Errorf("%s: read back %+v", name, g)
		}
	}
}

// TestMinus: what a new run no longer grants, compared by what is granted,
// not by description.
func TestMinus(t *testing.T) {
	z13 := mustFor(t, configByID(t, "asus-rog-flow-z13-2025"))
	if gone := z13.Minus(z13); !gone.Empty() {
		t.Errorf("a set minus itself left %+v", gone)
	}
	reworded := z13
	reworded.HIDRaw = append([]HIDRaw(nil), z13.HIDRaw...)
	reworded.HIDRaw[0].Why = "said differently"
	if gone := z13.Minus(reworded); !gone.Empty() {
		t.Errorf("a description change counted as a dropped grant: %+v", gone)
	}
	oxp := mustFor(t, configByID(t, "onexplayer-x2-mini-pro"))
	gone := z13.Minus(oxp)
	if len(gone.HIDRaw) != len(z13.HIDRaw) {
		t.Errorf("the Z13's lighting grants survive a move to the OXP: %+v", gone.HIDRaw)
	}
	for _, s := range gone.Sysfs {
		if s.Capability == "profiles" {
			t.Error("a grant both machines make counted as dropped")
		}
	}
}

// TestApplyLeavesAHiddenSysfsFileAlone: a sysfs file another tool set to
// 0000 is not loosened, as a hidden device node is not (decision 0032).
func TestApplyLeavesAHiddenSysfsFileAlone(t *testing.T) {
	tr := newTree(t)
	g := mustFor(t, configByID(t, "asus-rog-flow-z13-2025"))
	tr.file("/sys/class/platform-profile/platform-profile-0/profile", "balanced", 0)
	res := Apply(g, nil, Options{Group: "test", GID: tr.gid})
	if m := tr.mode("/sys/class/platform-profile/platform-profile-0/profile"); m != 0 {
		t.Errorf("a hidden file was loosened to %04o", m)
	}
	if res.Skipped == 0 {
		t.Errorf("the skip was not counted: %s", res)
	}
}
