package plugin

// perms.go — [[perms]]: what a plugin asks setup for access to. Each kind
// maps onto a grant internal/perms already knows how to write safely (one
// hidraw interface; a read-only input node that cannot be a keyboard; named
// attribute files of sysfs devices), so a manifest can say what it needs but
// never what udev runs, or a path outside the parts of /sys a plugin may be
// given.
//
// The vocabulary is open on purpose (Jeff, 2026-12-18: limiting plugins to
// what voltaire itself does defeats their point): a sysfs grant may name any
// directory under /sys outside DeniedSysfsTrees, cpufreq, powercap,
// firmware-attributes and the ryzen_smu mailbox included. What a plugin
// writes there bypasses voltaire's safety engine; the guards here are about
// what can never be granted, not about what is wise.

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Perm kinds.
const (
	PermHIDRaw = "hidraw" // a USB interface's hidraw node
	PermInput  = "input"  // an evdev node, read-only
	PermSysfs  = "sysfs"  // attribute files of a sysfs device
)

// Sysfs classes a plugin may ask for files of by name, and what Match names
// in each: these get a udev rule, so a device that appears later (a
// controller plugged in) is granted when it does. Anything else is the free
// form, Dir, granted by the boot pass alone.
const (
	SysfsHwmon       = "hwmon"        // Match: the hwmon's name attribute
	SysfsLeds        = "leds"         // Match: the LED device's name
	SysfsPowerSupply = "power_supply" // Match: the supply's name (BAT0)
	SysfsPlatform    = "platform"     // Match: the platform device's name
	SysfsHIDDriver   = "hid-driver"   // Match: the HID driver's name; files of each device it binds
)

// SysfsClasses is every sysfs class a plugin may ask for.
var SysfsClasses = []string{SysfsHwmon, SysfsLeds, SysfsPowerSupply, SysfsPlatform, SysfsHIDDriver}

// PermSpec is one [[perms]] entry. Which fields apply depends on Kind; one
// that does not apply must be absent.
type PermSpec struct {
	Kind string `toml:"kind"`
	Why  string `toml:"why"` // what it is for, written beside the grant

	// hidraw and input: the USB device, "vvvv:pppp" in lower-case hex, and
	// its interface number (required for hidraw).
	USB       string `toml:"usb"`
	Interface *int   `toml:"interface"`
	// Write is read-write rather than read-only (hidraw and sysfs; input is
	// always read-only).
	Write bool `toml:"write"`

	// input: the input device's name.
	Name string `toml:"name"`

	// sysfs: the class and the device in it, or a directory glob (Dir),
	// and the attribute files.
	Class string   `toml:"class"`
	Match string   `toml:"match"`
	Dir   string   `toml:"dir"`
	Files []string `toml:"files"`
}

// DeniedSysfsTrees are the parts of /sys no grant may reach, whoever asks:
// kernel debugging and tracing, security modules, configfs, raw firmware
// tables (the ACPI tables among them), system sleep, filesystems, and
// module parameters.
var DeniedSysfsTrees = []string{
	"/sys/kernel/debug", "/sys/kernel/tracing", "/sys/kernel/security", "/sys/kernel/config",
	"/sys/firmware", "/sys/power", "/sys/fs", "/sys/module",
}

// sysDirRe is a sysfs directory glob: name characters and *, no other glob.
var sysDirRe = regexp.MustCompile(`^/sys(/[A-Za-z0-9_.:*-]{1,64}){2,8}$`)

// CheckSysfsDir reports why dir may not be granted, or nil: it must be
// under /sys, outside DeniedSysfsTrees, without "..", and name its first two
// levels literally (/sys/devices/system/…, /sys/class/hwmon/…), so no glob
// can sweep across /sys.
func CheckSysfsDir(dir string) error {
	if !sysDirRe.MatchString(dir) || strings.Contains(dir, "..") {
		return fmt.Errorf("dir %q: a directory under /sys, its name characters and * only", dir)
	}
	parts := strings.Split(dir, "/") // "", "sys", first, second, ...
	if strings.Contains(parts[2], "*") || strings.Contains(parts[3], "*") {
		return fmt.Errorf("dir %q: the first two levels under /sys are named, not globbed", dir)
	}
	if strings.Count(dir, "*") > 3 {
		return fmt.Errorf("dir %q: at most three globs", dir)
	}
	return CheckSysfsTree(dir)
}

// CheckSysfsTree reports whether p is in a denied tree. The boot pass
// asks it again of every file after resolving symlinks.
func CheckSysfsTree(p string) error {
	for _, t := range DeniedSysfsTrees {
		if p == t || strings.HasPrefix(p, t+"/") {
			return fmt.Errorf("%s is never granted", t)
		}
	}
	return nil
}

var (
	usbRe = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)
	// inputNameRe is an input device name, which a udev rule matches inside
	// a quoted string: no quote, backslash, $, % or glob character.
	inputNameRe = regexp.MustCompile(`^[A-Za-z0-9 _.:+()/,@&-]{1,96}$`)
	// matchRe names a device in a sysfs class, matched by udev as a quoted
	// value: no glob, no quote, no substitution.
	matchRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)
	// fileRe is an attribute file name, or a glob of one, directly in the
	// device's directory: no slash, so nothing below or above it.
	fileRe = regexp.MustCompile(`^[A-Za-z0-9_.*-]{1,64}$`)
)

// deniedFiles are attribute names no plugin may be granted, by name or by a
// glob that matches one: they rebind drivers, remove or reset devices, load
// firmware or reach PCI resources, or are links out of the device.
var deniedFiles = []string{
	"uevent", "bind", "unbind", "new_id", "remove_id", "driver_override", "remove", "rescan",
	"reset", "reset_method", "enable", "authorized", "config", "rom", "modalias", "subsystem",
	"driver", "device", "firmware_node", "of_node", "module", "power", "link", "loading", "data",
	"resource", "resource0", "resource1", "resource2", "resource3", "resource4", "resource5",
}

// Validate reports every field of p that is missing, malformed, or does not
// belong to its kind.
func (p PermSpec) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	none := func(field string, set bool) {
		if set {
			bad("%s does not apply to a %s grant", field, p.Kind)
		}
	}

	if !textRe.MatchString(p.Why) {
		bad("why %q: 1 to 80 printable characters", p.Why)
	}
	if p.Interface != nil && (*p.Interface < 0 || *p.Interface > 255) {
		bad("interface %d: 0 to 255", *p.Interface)
	}
	if p.USB != "" && !usbRe.MatchString(p.USB) {
		bad("usb %q: vvvv:pppp in lower-case hex", p.USB)
	}

	switch p.Kind {
	case PermHIDRaw:
		if p.USB == "" || p.Interface == nil {
			bad("a hidraw grant needs usb and interface: a device's other interfaces may be a keyboard's")
		}
		none("name", p.Name != "")
		none("class", p.Class != "")
		none("match", p.Match != "")
		none("dir", p.Dir != "")
		none("files", len(p.Files) > 0)
	case PermInput:
		if !inputNameRe.MatchString(p.Name) {
			bad("name %q: the input device's name, without quotes, $, %% or glob characters", p.Name)
		}
		if (p.USB == "") != (p.Interface == nil) {
			bad("usb and interface go together")
		}
		if p.Write {
			bad("an input grant is read-only: a writable input node accepts injected events")
		}
		none("class", p.Class != "")
		none("match", p.Match != "")
		none("dir", p.Dir != "")
		none("files", len(p.Files) > 0)
	case PermSysfs:
		switch {
		case p.Dir != "":
			none("class", p.Class != "")
			none("match", p.Match != "")
			if err := CheckSysfsDir(p.Dir); err != nil {
				errs = append(errs, err)
			}
		case !slices.Contains(SysfsClasses, p.Class):
			bad("class %q: one of %s, or a dir", p.Class, strings.Join(SysfsClasses, ", "))
		case !matchRe.MatchString(p.Match):
			bad("match %q: the device's name, without quotes or glob characters", p.Match)
		}
		if len(p.Files) == 0 || len(p.Files) > 16 {
			bad("files: 1 to 16")
		}
		for _, f := range p.Files {
			if err := checkFile(f); err != nil {
				errs = append(errs, err)
			}
		}
		none("usb", p.USB != "")
		none("interface", p.Interface != nil)
		none("name", p.Name != "")
	default:
		bad("kind %q: one of %s, %s, %s", p.Kind, PermHIDRaw, PermInput, PermSysfs)
	}
	return errors.Join(errs...)
}

// checkFile refuses an attribute file a plugin may not be granted.
func checkFile(f string) error {
	if !fileRe.MatchString(f) || strings.HasPrefix(f, ".") {
		return fmt.Errorf("file %q: one attribute name in the device's directory", f)
	}
	if len(strings.ReplaceAll(f, "*", "")) < 2 {
		return fmt.Errorf("file %q: a glob must name at least two characters", f)
	}
	for _, d := range deniedFiles {
		if ok, _ := path.Match(f, d); ok {
			return fmt.Errorf("file %q: %s is never granted", f, d)
		}
	}
	return nil
}
