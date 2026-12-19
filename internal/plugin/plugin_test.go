package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const goodManifest = `
id = "fakehw"
name = "Fake hardware"
version = "0.1.0"
protocol = 1
exec = ["bin/fakehw", "--verbose"]
classes = ["fans", "toggles", "buttons"]

[[perms]]
kind = "hidraw"
usb = "1a86:fe00"
interface = 2
write = true
why = "joystick lighting"

[[perms]]
kind = "input"
name = "OneXPlayer buttons"
why = "the side buttons"

[[perms]]
kind = "sysfs"
class = "hwmon"
match = "oxp_ec"
files = ["pwm1", "pwm*_enable"]
write = true
why = "fan curve"
`

func TestParseAGoodManifest(t *testing.T) {
	m, err := Parse([]byte(goodManifest))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "fakehw" || len(m.Perms) != 3 || !m.Serves("toggles") || m.Serves("power") {
		t.Errorf("parsed %+v", m)
	}
	m.Dir = "/usr/share/voltaire/plugins/fakehw"
	prog, args := m.Command()
	if prog != "/usr/share/voltaire/plugins/fakehw/bin/fakehw" || !slices.Equal(args, []string{"--verbose"}) {
		t.Errorf("Command = %s %v", prog, args)
	}
	m.Exec = []string{"/usr/lib/fakehw/fakehw"}
	if prog, _ := m.Command(); prog != "/usr/lib/fakehw/fakehw" {
		t.Errorf("an absolute program moved: %s", prog)
	}
}

// TestManifestRefuses: each mutation of a good manifest is refused, naming
// what is wrong.
func TestManifestRefuses(t *testing.T) {
	for name, tc := range map[string]struct{ from, to, says string }{
		"an unknown key":           {`protocol = 1`, "protocol = 1\nprovides = [\"fans\"]", "unknown keys: provides"},
		"an id with a dot":         {`id = "fakehw"`, `id = "fake.hw"`, `id "fake.hw"`},
		"an upper-case id":         {`id = "fakehw"`, `id = "FakeHW"`, `id "FakeHW"`},
		"an id too long":           {`id = "fakehw"`, `id = "` + strings.Repeat("a", 33) + `"`, "at most 32"},
		"no name":                  {`name = "Fake hardware"`, ``, "name"},
		"a newline in the name":    {`name = "Fake hardware"`, `name = "Fake\nhardware"`, "name"},
		"another protocol":         {`protocol = 1`, `protocol = 2`, "protocol 2"},
		"no program":               {`exec = ["bin/fakehw", "--verbose"]`, `exec = []`, "no program"},
		"a program outside it":     {`exec = ["bin/fakehw", "--verbose"]`, `exec = ["../other/x"]`, "inside the plugin's directory"},
		"an unclean absolute path": {`exec = ["bin/fakehw", "--verbose"]`, `exec = ["/usr/lib/../bin/sh"]`, "not a clean path"},
		"no classes":               {`classes = ["fans", "toggles", "buttons"]`, `classes = []`, "classes: none"},
		"undervolt":                {`classes = ["fans", "toggles", "buttons"]`, `classes = ["undervolt"]`, `"undervolt" is not one`},
		"a class twice":            {`classes = ["fans", "toggles", "buttons"]`, `classes = ["fans", "fans"]`, "twice"},
		"a bad perm":               {`kind = "input"`, `kind = "net"`, "perms[1]"},
	} {
		raw := strings.Replace(goodManifest, tc.from, tc.to, 1)
		if raw == goodManifest {
			t.Fatalf("%s: the mutation did not apply", name)
		}
		_, err := Parse([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want an error saying %q", name, err, tc.says)
		}
	}
}

func intp(n int) *int { return &n }

// TestPermSpecRefuses is the vocabulary's negative control: each spec asks
// for something no plugin may have, or names it in a way udev or root could
// be steered by.
func TestPermSpecRefuses(t *testing.T) {
	hid := PermSpec{Kind: PermHIDRaw, USB: "1a86:fe00", Interface: intp(2), Write: true, Why: "lighting"}
	in := PermSpec{Kind: PermInput, Name: "OneXPlayer buttons", Why: "buttons"}
	sys := PermSpec{Kind: PermSysfs, Class: SysfsHwmon, Match: "oxp_ec", Files: []string{"pwm1"}, Write: true, Why: "fans"}
	for _, ok := range []PermSpec{hid, in, sys} {
		if err := ok.Validate(); err != nil {
			t.Fatalf("a good %s spec: %v", ok.Kind, err)
		}
	}
	with := func(p PermSpec, f func(*PermSpec)) PermSpec { f(&p); return p }
	for name, p := range map[string]PermSpec{
		"an unknown kind":             with(hid, func(p *PermSpec) { p.Kind = "block" }),
		"no why":                      with(hid, func(p *PermSpec) { p.Why = "" }),
		"a newline in why":            with(hid, func(p *PermSpec) { p.Why = "x\nKERNEL==\"sda\"" }),
		"hidraw for a whole device":   with(hid, func(p *PermSpec) { p.Interface = nil }),
		"hidraw with no usb":          with(hid, func(p *PermSpec) { p.USB = "" }),
		"an upper-case usb id":        with(hid, func(p *PermSpec) { p.USB = "1A86:FE00" }),
		"a quote in a usb id":         with(hid, func(p *PermSpec) { p.USB = `1a86:fe0"` }),
		"interface out of range":      with(hid, func(p *PermSpec) { p.Interface = intp(256) }),
		"hidraw with files":           with(hid, func(p *PermSpec) { p.Files = []string{"x"} }),
		"a writable input node":       with(in, func(p *PermSpec) { p.Write = true }),
		"a quote in an input name":    with(in, func(p *PermSpec) { p.Name = `x", MODE="0666` }),
		"a glob in an input name":     with(in, func(p *PermSpec) { p.Name = "Asus*" }),
		"a $ in an input name":        with(in, func(p *PermSpec) { p.Name = "$kernel" }),
		"usb without interface":       with(in, func(p *PermSpec) { p.USB = "1a86:fe00" }),
		"input with a class":          with(in, func(p *PermSpec) { p.Class = SysfsHwmon }),
		"firmware-attributes":         with(sys, func(p *PermSpec) { p.Class = "firmware-attributes" }),
		"powercap":                    with(sys, func(p *PermSpec) { p.Class = "powercap" }),
		"a glob in the match":         with(sys, func(p *PermSpec) { p.Match = "oxp*" }),
		"a quote in the match":        with(sys, func(p *PermSpec) { p.Match = `oxp"` }),
		"a path in the match":         with(sys, func(p *PermSpec) { p.Match = "../platform" }),
		"no files":                    with(sys, func(p *PermSpec) { p.Files = nil }),
		"a file below the device":     with(sys, func(p *PermSpec) { p.Files = []string{"device/pwm1"} }),
		"a file above the device":     with(sys, func(p *PermSpec) { p.Files = []string{"../pwm1"} }),
		"a hidden file":               with(sys, func(p *PermSpec) { p.Files = []string{".pwm1"} }),
		"every file":                  with(sys, func(p *PermSpec) { p.Files = []string{"*"} }),
		"a one-letter glob":           with(sys, func(p *PermSpec) { p.Files = []string{"*z"} }),
		"uevent":                      with(sys, func(p *PermSpec) { p.Files = []string{"uevent"} }),
		"a glob reaching unbind":      with(sys, func(p *PermSpec) { p.Files = []string{"un*nd"} }),
		"a glob reaching driver_over": with(sys, func(p *PermSpec) { p.Files = []string{"driver*"} }),
		"remove":                      with(sys, func(p *PermSpec) { p.Files = []string{"remove"} }),
		"a PCI resource":              with(sys, func(p *PermSpec) { p.Files = []string{"resource0"} }),
		"a quote in a file":           with(sys, func(p *PermSpec) { p.Files = []string{"pwm1'; rm -rf /; '"} }),
		"sysfs with a usb id":         with(sys, func(p *PermSpec) { p.USB = "1a86:fe00" }),
		"seventeen files": with(sys, func(p *PermSpec) {
			p.Files = slices.Repeat([]string{"pwm1"}, 17)
		}),
	} {
		if err := p.Validate(); err == nil {
			t.Errorf("%s: accepted %+v", name, p)
		}
	}
}

// writePlugin makes a plugin directory under root holding manifest (with
// its id replaced by id) and the program it names.
func writePlugin(t *testing.T, root, id, manifest string) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest = strings.Replace(manifest, `id = "fakehw"`, `id = "`+id+`"`, 1)
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "fakehw"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestDiscover: plugins in both places are found; a user plugin replaces a
// packaged one with its id; a bad plugin is reported and the rest still load;
// what is not a plugin directory is passed over.
func TestDiscover(t *testing.T) {
	packaged, user := t.TempDir(), t.TempDir()
	writePlugin(t, packaged, "fakehw", goodManifest)
	writePlugin(t, packaged, "only-packaged", goodManifest)
	writePlugin(t, user, "fakehw", strings.Replace(goodManifest, `version = "0.1.0"`, `version = "9.9"`, 1))
	writePlugin(t, user, "broken", strings.Replace(goodManifest, `protocol = 1`, `protocol = 7`, 1))
	writePlugin(t, user, "misnamed", strings.Replace(goodManifest, `id = "fakehw"`, `id = "elsewhere"`, 1))
	if err := os.WriteFile(filepath.Join(user, "README"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(user, ".cache"), 0o755); err != nil {
		t.Fatal(err)
	}

	plugins, problems := Discover(packaged, user)
	var ids []string
	for _, m := range plugins {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"fakehw", "only-packaged"}) {
		t.Fatalf("found %v", ids)
	}
	if m := plugins[0]; m.Version != "9.9" || m.Packaged || m.Dir != filepath.Join(user, "fakehw") {
		t.Errorf("the user plugin did not replace the packaged one: %+v", m)
	}
	if !plugins[1].Packaged {
		t.Error("a packaged plugin is not marked packaged")
	}
	if len(problems) != 2 {
		t.Errorf("problems %v, want the broken and the misnamed plugin", problems)
	}
	if p, bad := Discover("", filepath.Join(user, "missing")); len(p) != 0 || len(bad) != 0 {
		t.Errorf("no directories: %v %v", p, bad)
	}
}

// trustAsMe makes the trust check accept files the test owns, and stop its
// upward walk at top, for the test's duration.
func trustAsMe(t *testing.T, top string) {
	t.Helper()
	uid, top0 := trustedUID, trustTop
	trustedUID, trustTop = uint32(os.Getuid()), top
	t.Cleanup(func() { trustedUID, trustTop = uid, top0 })
}

// TestCheckRootTrusted: a plugin tree nobody but its owner can write is
// trusted; any file setup would read, the program, or a directory above
// them that someone else can write is not, through a symlink too.
func TestCheckRootTrusted(t *testing.T) {
	top := t.TempDir()
	trustAsMe(t, top)
	root := filepath.Join(top, "plugins")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := writePlugin(t, root, "fakehw", goodManifest)
	if err := os.Mkdir(filepath.Join(dir, DevicesDir), 0o755); err != nil {
		t.Fatal(err)
	}
	devFile := filepath.Join(dir, DevicesDir, "fake.toml")
	if err := os.WriteFile(devFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckRootTrusted(m); err != nil {
		t.Fatalf("a clean tree: %v", err)
	}

	loosen := func(p string, mode os.FileMode) func() {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
		return func() { _ = os.Chmod(p, fi.Mode().Perm()) }
	}
	for name, p := range map[string]struct {
		path string
		mode os.FileMode
	}{
		"a group-writable manifest":   {filepath.Join(dir, ManifestFile), 0o664},
		"a world-writable program":    {filepath.Join(dir, "bin", "fakehw"), 0o757},
		"a writable device file":      {devFile, 0o666},
		"a writable devices dir":      {filepath.Join(dir, DevicesDir), 0o775},
		"a writable plugin directory": {dir, 0o775},
		"a writable directory above":  {root, 0o777},
	} {
		restore := loosen(p.path, p.mode)
		if err := CheckRootTrusted(m); err == nil {
			t.Errorf("%s: trusted", name)
		}
		restore()
	}

	// A program reached through a symlink into a writable directory.
	loose := filepath.Join(top, "loose")
	if err := os.Mkdir(loose, 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(loose, 0o777); err != nil { // past the umask
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(loose, "fakehw"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	prog := filepath.Join(dir, "bin", "fakehw")
	if err := os.Remove(prog); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(loose, "fakehw"), prog); err != nil {
		t.Fatal(err)
	}
	if err := CheckRootTrusted(m); err == nil {
		t.Error("a program symlinked into a writable directory is trusted")
	}
	if err := os.Remove(prog); err != nil {
		t.Fatal(err)
	}
	if err := CheckRootTrusted(m); err == nil {
		t.Error("a missing program is trusted")
	}

	// Another owner: as the real root check, which these files fail.
	trustedUID = 0
	if os.Getuid() != 0 {
		if err := os.WriteFile(prog, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := CheckRootTrusted(m); err == nil || !strings.Contains(err.Error(), "not root") {
			t.Errorf("files the test owns pass the root check: %v", err)
		}
	}
}

// handheld is a device file the fakehw plugin ships.
const handheld = `
[device]
id = "fake-handheld"
model = "FH1"
[[device.match]]
vendor = "FAKE"
product = "Handheld One"

[fans]
method = "plugin:fakehw"
points = 8
temp_min = 30
temp_max = 100
`

// TestCatalogLoadsThePluginsDeviceFiles: the device files a plugin ships
// join the catalog after the embedded ones, a broken one is reported, and a
// file giving the plugin a class its manifest does not list is refused.
func TestCatalogLoadsThePluginsDeviceFiles(t *testing.T) {
	packaged := t.TempDir()
	dir := writePlugin(t, packaged, "fakehw", goodManifest)
	devices := filepath.Join(dir, DevicesDir)
	if err := os.Mkdir(devices, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"handheld.toml": handheld,
		"broken.toml":   "[device\n",
		"power.toml": strings.Replace(handheld, `id = "fake-handheld"`, `id = "power-handheld"`, 1) +
			"\n[power]\nmethod = \"plugin:fakehw\"\ntdp_min = 5\ntdp_max_safe = 20\ntdp_max_forced = 25\n",
	} {
		if err := os.WriteFile(filepath.Join(devices, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cat, plugins, problems, err := Catalog(packaged, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(plugins) != 1 {
		t.Fatalf("plugins %v", plugins)
	}
	last := cat.Configs[len(cat.Configs)-1]
	if last.Device.ID != "fake-handheld" || last.Source() != filepath.Join(devices, "handheld.toml") {
		t.Errorf("last config %s from %s", last.Device.ID, last.Source())
	}
	if len(problems) != 2 || !strings.Contains(fmt.Sprint(problems), "broken.toml") ||
		!strings.Contains(fmt.Sprint(problems), "does not list") {
		t.Errorf("problems %v, want the broken file and the power the manifest does not list", problems)
	}
}

// TestCheckSysfsDir: the free form's directory rules, at the manifest.
func TestCheckSysfsDir(t *testing.T) {
	for dir, ok := range map[string]bool{
		"/sys/devices/system/cpu/cpufreq/policy*":                            true,
		"/sys/class/firmware-attributes/asus-armoury/attributes/ppt_pl1_spl": true,
		"/sys/kernel/ryzen_smu_drv":                                          true,
		"/sys/class/powercap/intel-rapl:0":                                   true,
		"/sys/kernel/debug/dri":                                              false,
		"/sys/firmware/acpi/tables":                                          false,
		"/sys/module/x/parameters":                                           false,
		"/sys/*/system/cpu":                                                  false,
		"/sys/devices/*/cpu":                                                 false,
		"/sys/devices":                                                       false, // one level: a glob below would sweep it
		"/sys/devices/system/../../../etc":                                   false,
		"/sys/a/b/*/*/*/*":                                                   false,
		"/etc/x/y":                                                           false,
	} {
		if err := CheckSysfsDir(dir); (err == nil) != ok {
			t.Errorf("CheckSysfsDir(%q) = %v, want ok %v", dir, err, ok)
		}
	}
}

// TestLoadAcceptsARelativeDirectory: `voltaire plugins check .` from inside a
// plugin's directory named it ".", whose base never matched the id.
func TestLoadAcceptsARelativeDirectory(t *testing.T) {
	dir := writePlugin(t, t.TempDir(), "fakehw", goodManifest)
	t.Chdir(dir)
	m, err := Load(".", false)
	if err != nil {
		t.Fatalf("Load(\".\") inside the plugin: %v", err)
	}
	if m.Dir != dir {
		t.Errorf("Dir = %q, want the absolute %q", m.Dir, dir)
	}
}
