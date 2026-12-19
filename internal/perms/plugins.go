package perms

// plugins.go — the grants a plugin's [[perms]] ask for. The manifest's
// vocabulary (internal/plugin) is checked there; this maps each entry onto
// the same grant kinds voltaire's own drivers get, so the rules file and the
// boot pass treat them alike, and Validate and CheckRules hold them to the
// same guards.

import (
	"fmt"

	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

// sysfsClass is where a plugin's named sysfs class lives, and the udev match
// that grants a device of it when it appears.
func sysfsClass(class, match string) (dir string, where *Attr, udev string, eventDir bool) {
	switch class {
	case plugin.SysfsHwmon:
		return hwmonDirs, &Attr{"name", match}, fmt.Sprintf(`ACTION=="add", SUBSYSTEM=="hwmon", ATTR{name}==%q`, match), true
	case plugin.SysfsLeds:
		return "/sys/class/leds/" + match, nil, fmt.Sprintf(`ACTION=="add", SUBSYSTEM=="leds", KERNEL==%q`, match), true
	case plugin.SysfsPowerSupply:
		return "/sys/class/power_supply/" + match, nil,
			fmt.Sprintf(`ACTION=="add|change", SUBSYSTEM=="power_supply", KERNEL==%q`, match), true
	case plugin.SysfsPlatform:
		return "/sys/devices/platform/" + match, nil, fmt.Sprintf(`ACTION=="add", SUBSYSTEM=="platform", KERNEL==%q`, match), true
	case plugin.SysfsHIDDriver:
		return "/sys/bus/hid/drivers/" + match + "/*", nil, fmt.Sprintf(`ACTION=="bind", SUBSYSTEM=="hid", DRIVER==%q`, match), true
	}
	return "", nil, "", false
}

// ForPlugin is the grants m's [[perms]] ask for, each described as the
// plugin's. An entry that fails the manifest's checks is an error: a
// manifest is checked when it loads, so one reaching here was changed since
// or did not come from a manifest at all (setup's report from a user's
// session).
func ForPlugin(m plugin.Manifest) (Grants, error) {
	g := Grants{Device: "plugin-" + m.ID}
	capability := "plugin " + m.ID
	for i, p := range m.Perms {
		if err := p.Validate(); err != nil {
			return Grants{}, fmt.Errorf("perms: plugin %s: perms[%d]: %w", m.ID, i, err)
		}
		why := capability + ": " + p.Why
		switch p.Kind {
		case plugin.PermHIDRaw:
			g.HIDRaw = append(g.HIDRaw, HIDRaw{USB: p.USB, Interface: *p.Interface, Write: p.Write, Why: why})
		case plugin.PermInput:
			in := Input{Name: p.Name, Why: why}
			if p.Interface != nil {
				in.USB, in.Interface = p.USB, *p.Interface
			}
			g.Input = append(g.Input, in)
		case plugin.PermSysfs:
			s := Sysfs{Capability: capability, Why: p.Why, Dir: p.Dir, Files: p.Files, Write: p.Write}
			if p.Dir == "" {
				s.Dir, s.Where, s.Udev, s.EventDir = sysfsClass(p.Class, p.Match)
			}
			g.Sysfs = append(g.Sysfs, s)
		}
	}
	if err := g.Validate(); err != nil {
		return Grants{}, fmt.Errorf("perms: plugin %s: unsafe grant: %w", m.ID, err)
	}
	return g, nil
}

// With is g with each of more added, normalized and validated as a whole:
// a machine's grants and those of the plugins its device file names.
func (g Grants) With(more ...Grants) (Grants, error) {
	for _, o := range more {
		g.HIDRaw = append(g.HIDRaw, o.HIDRaw...)
		g.Input = append(g.Input, o.Input...)
		g.Sysfs = append(g.Sysfs, o.Sysfs...)
	}
	g.normalize()
	if err := g.Validate(); err != nil {
		return Grants{}, err
	}
	return g, nil
}
