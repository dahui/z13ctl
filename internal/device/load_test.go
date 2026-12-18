package device

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dahui/voltaire/v2/internal/driver"
)

// pluginDevice is a device file for a machine voltaire does not carry,
// served by the fakehw plugin: fans and power are its, profiles are core,
// and a feature plugin adds toggles.
const pluginDevice = `
[device]
id = "fake-handheld"
model = "FH1"
name = "Fake Handheld"
[[device.match]]
vendor = "FAKE"
product = "Handheld One"

[fans]
method = "plugin:fakehw"
points = 8
temp_min = 30
temp_max = 100
[fans.params]
root = "/tmp/fakehw"

[power]
method = "plugin:fakehw"
tdp_min = 5
tdp_max_safe = 25
tdp_max_forced = 30

[toggles]
plugins = ["glow"]

[[buttons]]
id = "home"
label = "Home button"
method = "plugin:fakehw"
`

func parsePluginDevice(t *testing.T, mutate func(string) string) (Config, error) {
	t.Helper()
	raw := pluginDevice
	if mutate != nil {
		raw = mutate(raw)
		if raw == pluginDevice {
			t.Fatal("the mutation did not apply")
		}
	}
	return ParseConfig([]byte(raw))
}

func TestAPluginDeviceFileValidates(t *testing.T) {
	c, err := parsePluginDevice(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(c.PluginClasses())
	if got != "map[fakehw:[fans power buttons] glow:[toggles]]" {
		t.Errorf("PluginClasses = %s", got)
	}
	if c.Fans.Params["root"] != "/tmp/fakehw" {
		t.Errorf("params did not decode: %v", c.Fans.Params)
	}
	if err := checkEmbedded(c); err == nil {
		t.Error("an embedded file naming a plugin would be accepted")
	}
}

// TestPluginBlocksRefuse: what a plugin-backed block may not say, and the
// plugin keys a compiled-in block may not carry.
func TestPluginBlocksRefuse(t *testing.T) {
	for name, tc := range map[string]struct{ from, to, says string }{
		"params on a core method": {`[toggles]`, "[profiles]\nmethod = \"platform-profile\"\nnames = [\"balanced\"]\n[profiles.params]\nx = 1\n[toggles]",
			"profiles.params applies only to a plugin method"},
		"an upper-case plugin id": {`[fans]` + "\n" + `method = "plugin:fakehw"`, `[fans]` + "\n" + `method = "plugin:FakeHW"`, "a plugin id is"},
		"an undervolt plugin":     {`[toggles]`, "[undervolt]\nmethod = \"plugin:fakehw\"\nmin = -20\nmax = 0\n[toggles]", "a plugin cannot serve undervolt"},
		"a boost plugin":          {`[toggles]`, "[cpu]\nboost = \"plugin:fakehw\"\n[toggles]", "a plugin cannot serve cpu-boost"},
		"plugin lighting zones": {`[toggles]`, "[lighting]\nmethod = \"plugin:fakehw\"\n[[lighting.zones]]\nname = \"a\"\nlabel = \"A\"\nusb = \"1a86:fe00\"\ninterface = 0\n[toggles]",
			"only method and params apply"},
		"plugin toggles with entries": {`plugins = ["glow"]`, "method = \"plugin:fakehw\"\n[[toggles.entries]]\nid = \"x\"\nlabel = \"X\"",
			"toggles.entries applies only"},
		"a toggles block with nothing":   {`plugins = ["glow"]`, `plugins = []`, "toggles.method is required"},
		"a feature plugin twice":         {`plugins = ["glow"]`, `plugins = ["glow", "glow"]`, "twice"},
		"a feature plugin that is core":  {`plugins = ["glow"]`, "method = \"plugin:glow\"\nplugins = [\"glow\"]", "already serves toggles.method"},
		"a bad feature plugin id":        {`plugins = ["glow"]`, `plugins = ["Glow"]`, "is not a plugin id"},
		"a plugin button with a keycode": {`method = "plugin:fakehw"` + "\n", `method = "plugin:fakehw"` + "\nkeycode = 202\n", "takes only id, label"},
		"a plugin button keyboard node":  {`label = "Home button"`, `label = "Home button"` + "\nkeyboard_node = \"x\"", "takes only id, label"},
	} {
		_, err := parsePluginDevice(t, func(s string) string {
			if strings.Count(s, tc.from) == 0 {
				return s
			}
			// The last occurrence: the button's method, the toggles header.
			i := strings.LastIndex(s, tc.from)
			return s[:i] + tc.to + s[i+len(tc.from):]
		})
		if err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v, want an error saying %q", name, err, tc.says)
		}
	}
	// A plugin rumble needs no usb; a core one still does.
	if _, err := parsePluginDevice(t, func(s string) string {
		return s + "\n[rumble]\nmethod = \"plugin:fakehw\"\n"
	}); err != nil {
		t.Errorf("a plugin rumble without usb: %v", err)
	}
}

// writeExtra writes a device file into dir and returns its path.
func writeExtra(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestLoadAddsExtrasAfterTheEmbeddedFiles: extras follow the embedded files,
// packaged before user whatever order they come in; an extra taking a known
// id, using keyboard_node, giving an installed plugin a class it does not
// serve, or failing to parse is refused and reported; one naming a plugin
// that is not installed loads.
func TestLoadAddsExtrasAfterTheEmbeddedFiles(t *testing.T) {
	dir := t.TempDir()
	rename := func(id string) string {
		return strings.Replace(pluginDevice, `id = "fake-handheld"`, `id = "`+id+`"`, 1)
	}
	keyboard := strings.Replace(pluginDevice, "[[buttons]]",
		"[[buttons]]\nid = \"kb\"\nlabel = \"KB\"\nmethod = \"evdev-key\"\ndevice = \"AT\"\nkeycode = 1\nkeyboard_node = \"x\"\n[[buttons]]", 1)
	src := Sources{
		Extras: []Extra{
			{Path: writeExtra(t, dir, "user.toml", rename("user-handheld")), Plugin: "fakehw"},
			{Path: writeExtra(t, dir, "packaged.toml", pluginDevice), Plugin: "fakehw", Packaged: true},
			{Path: writeExtra(t, dir, "again.toml", pluginDevice), Plugin: "other"},
			{Path: writeExtra(t, dir, "z13.toml", rename(FallbackID)), Plugin: "fakehw", Packaged: true},
			{Path: writeExtra(t, dir, "kb.toml", strings.Replace(keyboard, "fake-handheld", "kb-handheld", 1)), Plugin: "fakehw"},
			{Path: writeExtra(t, dir, "classes.toml", rename("class-handheld")), Plugin: "fakehw"},
			{Path: writeExtra(t, dir, "broken.toml", "[device\n"), Plugin: "fakehw"},
		},
		Plugins: []PluginInfo{{ID: "fakehw", Classes: []string{"fans", "power", "buttons"}}},
	}
	// classes.toml gives fakehw lighting, which it does not serve.
	src.Extras[5].Path = writeExtra(t, dir, "classes.toml",
		rename("class-handheld")+"\n[lighting]\nmethod = \"plugin:fakehw\"\n")

	cat, err := Load(src)
	if err != nil {
		t.Fatal(err)
	}
	embedded, _ := Configs()
	var ids []string
	for _, c := range cat.Configs[len(embedded):] {
		ids = append(ids, c.Device.ID)
	}
	if !slices.Equal(ids, []string{"fake-handheld", "user-handheld"}) {
		t.Errorf("extras loaded: %v, want the packaged then the user file", ids)
	}
	if got := cat.Configs[len(embedded)].Source(); got != filepath.Join(dir, "packaged.toml") {
		t.Errorf("Source = %s", got)
	}
	if got := cat.Configs[0].Source(); got != "embedded" {
		t.Errorf("an embedded Source = %s", got)
	}
	want := []string{"again.toml", "z13.toml", "kb.toml", "classes.toml", "broken.toml"}
	if len(cat.Problems) != len(want) {
		t.Fatalf("problems %v, want one each for %v", cat.Problems, want)
	}
	for _, name := range want {
		if !slices.ContainsFunc(cat.Problems, func(e error) bool { return strings.Contains(e.Error(), name) }) {
			t.Errorf("no problem reported for %s: %v", name, cat.Problems)
		}
	}
}

// TestEmbeddedFilesWinTheMatch: an extra file can describe a new machine,
// never take one voltaire already describes.
func TestEmbeddedFilesWinTheMatch(t *testing.T) {
	dir := t.TempDir()
	shadow := strings.NewReplacer(`id = "fake-handheld"`, `id = "shadow"`,
		`vendor = "FAKE"`, `vendor = "`+z13Vendor+`"`,
		`product = "Handheld One"`, `product_prefix = "ROG Flow Z13"`).Replace(pluginDevice)
	cat, err := Load(Sources{Extras: []Extra{
		{Path: writeExtra(t, dir, "shadow.toml", shadow), Plugin: "fakehw", Packaged: true},
		{Path: writeExtra(t, dir, "new.toml", pluginDevice), Plugin: "fakehw", Packaged: true},
	}})
	if err != nil || len(cat.Problems) != 0 {
		t.Fatal(err, cat.Problems)
	}
	fakeDMI(t, z13Vendor, z13Product)
	if c, merr := cat.Match(); merr != nil || c.Device.ID != FallbackID {
		t.Errorf("the Z13 matched %q (%v), want its embedded file", c.Device.ID, merr)
	}
	fakeDMI(t, "FAKE", "Handheld One")
	c, unmatched, err := cat.MatchOrFallback()
	if err != nil || unmatched != nil || c.Device.ID != "fake-handheld" {
		t.Errorf("the new machine matched %q (%v, %v)", c.Device.ID, unmatched, err)
	}
	if c, merr := MatchConfig(); merr == nil {
		t.Errorf("the embedded-only matcher found %q", c.Device.ID)
	}
}

// TestFeaturePluginsJoinTheToggles: [toggles] plugins merge after the core
// toggles; with no provider each is unavailable under its own name and the
// core toggles stay.
func TestFeaturePluginsJoinTheToggles(t *testing.T) {
	var a answer
	registerEveryClass(t, "test-every", &a)
	togglesFactories["test-list"] = func(TogglesConfig) (driver.Toggles, error) { return newListToggles("boot_sound"), nil }
	t.Cleanup(func() { delete(togglesFactories, "test-list") })
	c := everyClass("test-every")
	c.Toggles = &TogglesConfig{Method: "test-list", Plugins: []string{"glow"}}

	var asked []string
	d, err := AssembleWith(c, fakeProvider{asked: &asked})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range d.Toggles.List() {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"boot_sound", "glow.glow"}) || !slices.Contains(asked, "features=glow") {
		t.Errorf("toggles %v (asked %v)", ids, asked)
	}

	d, err = Assemble(c)
	if err != nil {
		t.Fatal(err)
	}
	if d.Toggles == nil || len(d.Toggles.List()) != 1 {
		t.Errorf("without a provider the core toggles went too: %v", d.Toggles)
	}
	if got := d.Missing("features:glow", "none"); got != PluginReason("glow") {
		t.Errorf("Missing(features:glow) = %q", got)
	}
}
