package perms

// unit.go — voltaire-perms.service, the boot pass. It used to be a list of
// shell loops kept in step with setup's Go code by hand (and by a drift test);
// it now runs that Go code, so there is one implementation.

import (
	"fmt"
	"strings"
)

// UnitArgs are the choices setup was given that the boot pass must be given
// too.
type UnitArgs struct {
	// Machine is set only when setup was told which device file to use
	// rather than matching DMI (--machine).
	Machine string
	// UserPlugins names the user whose plugins the administrator opted in to
	// granting (--user-plugins), "" for none.
	UserPlugins string
	// GenericTDP is the opt-in to generic-amd's TDP (--generic-tdp): the
	// ryzen_smu mailbox, granted on the administrator's word.
	GenericTDP bool
	// BeforeInputPlumber is set when the user opted into the InputPlumber
	// passthrough override: the boot pass remakes it from InputPlumber's
	// current config, which must happen before InputPlumber reads its configs.
	BeforeInputPlumber bool
}

// Unit renders voltaire-perms.service. exe is the voltaire binary setup was
// run as (a package install's /usr/bin, a source install's /usr/local/bin).
//
// The unit is a oneshot that stays active (RemainAfterExit), so an upgrade
// must restart it, not merely enable it, for a changed grant to apply before
// the next boot; setup does. ConditionPathExists makes a removed binary skip
// the unit rather than fail it at every boot.
//
// ExecStartPre waits for udev's queue to drain. Ordering after
// systemd-udev-trigger only means coldplug was queued, and a driver rebind
// still in that queue renumbers hidraw nodes while udev applies GROUP by
// node name, so a late event can grant an interface no rule matches (seen
// on the Z13's lightbar: docs/decisions/0006). The pass must run after that
// to reset it. Bounded, and "-" so a slow queue delays the pass, never
// fails it; only this unit waits, and InputPlumber when BeforeInputPlumber.
func Unit(exe string, h Header, a UnitArgs) string {
	args := []string{exe, "setup", "--perms-only", "--group", h.Group}
	if a.Machine != "" {
		args = append(args, "--machine", a.Machine)
	}
	if a.UserPlugins != "" {
		args = append(args, "--user-plugins="+a.UserPlugins)
	}
	if a.GenericTDP {
		args = append(args, "--generic-tdp")
	}
	before := ""
	if a.BeforeInputPlumber {
		before = "# Remakes the InputPlumber passthrough override from its current config\n" +
			"# before InputPlumber reads it (voltaire setup --inputplumber-passthrough).\n" +
			"Before=inputplumber.service\n"
	}
	return fmt.Sprintf(`[Unit]
Description=voltaire device permissions (the boot pass of voltaire setup)
%s# Grants voltaire's group the attributes this machine's device file needs that
# appear after their udev event, or have none (cpufreq boost, ryzen_smu).
After=systemd-udev-trigger.service systemd-modules-load.service
%sConditionPathExists=%s

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStartPre=-udevadm settle --timeout=30
ExecStart=%s

[Install]
WantedBy=multi-user.target
`, h.lines(), before, exe, strings.Join(args, " "))
}

// ParseUnit reads back the group and the UnitArgs a unit setup wrote was
// written with (BeforeInputPlumber aside, which setup works out afresh); the
// zero values when content is not such a unit. A later plain "voltaire
// setup" (every package upgrade runs one) keeps them rather than falling back
// to the defaults.
func ParseUnit(content string) (group string, a UnitArgs) {
	if !strings.Contains(content, Marker) {
		return "", UnitArgs{}
	}
	for _, line := range strings.Split(content, "\n") {
		rest, ok := strings.CutPrefix(line, "ExecStart=")
		if !ok {
			continue
		}
		f := strings.Fields(rest)
		for _, arg := range f {
			if u, ok := strings.CutPrefix(arg, "--user-plugins="); ok {
				a.UserPlugins = u
			}
			if arg == "--generic-tdp" {
				a.GenericTDP = true
			}
		}
		for i := 0; i+1 < len(f); i++ {
			switch f[i] {
			case "--group":
				group = f[i+1]
			case "--machine":
				a.Machine = f[i+1]
			}
		}
	}
	return group, a
}
