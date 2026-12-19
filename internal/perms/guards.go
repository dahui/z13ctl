package perms

// guards.go — what every grant must satisfy before it reaches the rules file
// (which udev runs as root, RUN lines included) or the boot pass (which
// chowns and chmods as root).
//
// Grants come from compiled-in constants, the device files, and the
// [[perms]] of the plugins a device file names, a user's own among them when
// the administrator opted in. A value that could close a quote, start a new
// line, name a path outside /sys or in a tree no grant may reach
// (plugin.DeniedSysfsTrees) is refused here, whatever produced it, and CheckRules re-reads the rendered file with
// the same rules TestRulesGuards pinned, so setup refuses to write a rules
// file it would not have passed in a test.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

var (
	// deviceIDRe is a device file id (and so a header field).
	deviceIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	// usbRe is "vvvv:pppp" in lowercase hex, as For writes it.
	usbRe = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)
	// nameRe is a value matched inside a udev string ("Asus WMI hotkeys",
	// "HID 1a86:fe00", a DMI vendor or product): no quote, backslash, $ or %
	// (udev substitutions), no glob characters (*?[ and |), no control
	// characters.
	nameRe = regexp.MustCompile(`^[A-Za-z0-9 _.:+()/,@&-]{1,96}$`)
	// sysPathRe is a sysfs directory or file glob: only /, *, and name
	// characters. ".." is refused separately.
	sysDirRe  = regexp.MustCompile(`^/sys(/[A-Za-z0-9_.:*-]+)+$`)
	sysFileRe = regexp.MustCompile(`^[A-Za-z0-9_.*-]+(/[A-Za-z0-9_.*-]+)*$`)
	// attrRe is a Where attribute (a file name) and its value.
	attrFileRe  = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	attrValueRe = regexp.MustCompile(`^[A-Za-z0-9 _.:+-]{1,64}$`)
	// udevKeyRe is one match key of a sysfs rule's Udev string: the only
	// keys allowed are matches (==), never an assignment or a RUN.
	udevKeyRe = regexp.MustCompile(`^(ACTION|SUBSYSTEM|KERNEL|DRIVER|ATTR\{[A-Za-z0-9_]+\})==("[A-Za-z0-9 _.:+|-]{1,64}")$`)
)

// groupRe is a POSIX-portable group name, the only kind setup puts in a
// GROUP= assignment or a chgrp.
var groupRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// ValidGroup reports whether name is safe to write into the rules file as
// the group to grant.
func ValidGroup(name string) bool { return groupRe.MatchString(name) }

// Validate reports every field of g that is unsafe to render into the rules
// file or to hand to the boot pass. Rules and Apply assume it passed.
func (g Grants) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if !deviceIDRe.MatchString(g.Device) {
		bad("device id %q", g.Device)
	}
	for _, h := range g.HIDRaw {
		if !usbRe.MatchString(h.USB) {
			bad("hidraw usb %q", h.USB)
		}
		if h.Interface < 0 || h.Interface > 255 {
			bad("hidraw %s: interface %d", h.USB, h.Interface)
		}
	}
	for _, in := range g.Input {
		if !nameRe.MatchString(in.Name) {
			bad("input name %q", in.Name)
		}
		if in.USB != "" {
			if !usbRe.MatchString(in.USB) {
				bad("input %q: usb %q", in.Name, in.USB)
			}
			if in.Interface < 0 || in.Interface > 255 {
				bad("input %q: interface %d", in.Name, in.Interface)
			}
		}
		for _, m := range in.DMI {
			if !nameRe.MatchString(m.Vendor) {
				bad("input %q: DMI vendor %q", in.Name, m.Vendor)
			}
			product := m.Product
			if product == "" {
				product = m.ProductPrefix
			}
			if !nameRe.MatchString(product) {
				bad("input %q: DMI product %q", in.Name, product)
			}
		}
	}
	for _, s := range g.Sysfs {
		if !sysDirRe.MatchString(s.Dir) || strings.Contains(s.Dir, "..") {
			bad("sysfs %s: directory %q", s.Capability, s.Dir)
		}
		if err := plugin.CheckSysfsTree(s.Dir); err != nil {
			bad("sysfs %s: directory %q: %v", s.Capability, s.Dir, err)
		}
		if len(s.Files) == 0 {
			bad("sysfs %s: no files", s.Capability)
		}
		for _, f := range s.Files {
			if !sysFileRe.MatchString(f) || strings.Contains(f, "..") {
				bad("sysfs %s: file %q", s.Capability, f)
			}
		}
		if s.Where != nil && (!attrFileRe.MatchString(s.Where.File) || !attrValueRe.MatchString(s.Where.Value)) {
			bad("sysfs %s: where %q=%q", s.Capability, s.Where.File, s.Where.Value)
		}
		if s.Udev != "" {
			for _, key := range strings.Split(s.Udev, ", ") {
				if !udevKeyRe.MatchString(key) {
					bad("sysfs %s: udev match %q", s.Capability, key)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// comment makes text safe for one "# …" line of the rules file: a newline
// in it would end the comment and start a rule.
func comment(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, text)
}

// CheckRules re-reads a rendered rules file and reports every line that is
// not one of the shapes Rules writes, or that breaks a rule one of those
// shapes must keep. setup refuses to write a file that fails it.
func CheckRules(rules string) error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if !strings.Contains(rules, Marker+"\n") {
		bad("no marker line")
	}
	if strings.Contains(rules, "%!") {
		bad("a format error in the rendered rules")
	}
	for _, l := range strings.Split(rules, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		switch {
		case strings.HasPrefix(l, `ACTION=="add", SUBSYSTEM=="input"`):
			// Read access to a typing keyboard is read access to every
			// keystroke: refuse one, or be pinned to one machine's DMI.
			if !strings.Contains(l, `MODE="0640"`) {
				bad("input grant is not read-only: %s", l)
			}
			guarded := strings.Contains(l, `ENV{ID_INPUT_KEYBOARD}!="1"`)
			scoped := strings.Contains(l, `ATTR{[dmi/id]sys_vendor}==`) && strings.Contains(l, `ATTR{[dmi/id]product_name}==`)
			if !guarded && !scoped {
				bad("input grant could match a typing keyboard on any machine: %s", l)
			}
			if strings.Contains(l, "ATTRS{id") {
				bad("USB identity as ATTRS cannot match beside ATTRS{name}: %s", l)
			}
			if strings.Contains(l, "RUN") {
				bad("input grant runs a program: %s", l)
			}
		case strings.HasPrefix(l, `SUBSYSTEM=="hidraw"`):
			// A keyboard's interfaces include the one it types through.
			if !strings.Contains(l, "ENV{ID_USB_INTERFACE_NUM}==") || strings.Contains(l, "bInterfaceNumber") {
				bad("hidraw grant does not name its interface as ENV: %s", l)
			}
			if strings.Contains(l, "RUN") {
				bad("hidraw grant runs a program: %s", l)
			}
		case strings.Contains(l, "RUN+="):
			if !strings.Contains(l, `, RUN+="/bin/sh -c 'for f in `) || !strings.HasSuffix(l, `; done'"`) {
				bad("RUN is not the grant loop: %s", l)
			}
			if !strings.Contains(l, `[ -e \"$$f\" ] || continue;`) {
				bad("loop does not skip a missing file: %s", l)
			}
			if strings.Contains(strings.ReplaceAll(l, "$$f", ""), "$f") {
				bad("a bare $f expands to nothing in udev: %s", l)
			}
			if strings.Count(l, "RUN+=") != 1 || strings.Count(l, "'") != 2 {
				bad("RUN line carries more than one command: %s", l)
			}
			// powercap holds the package power caps beside the counter.
			if strings.Contains(l, "energy_uj") && (!strings.Contains(l, "chmod g+r") || strings.Contains(l, "g+w")) {
				bad("the energy counter must be granted read only: %s", l)
			}
		default:
			bad("unrecognised rule line: %s", l)
		}
	}
	return errors.Join(errs...)
}
