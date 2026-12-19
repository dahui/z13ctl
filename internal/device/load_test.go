package device

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/driver"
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
	// ServedBy: the blocks a plugin drives, not a feature plugin's toggles.
	if got := fmt.Sprint(c.ServedBy()); got != "map[buttons:fakehw fans:fakehw power:fakehw]" {
		t.Errorf("ServedBy = %s", got)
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
		"a toggles block with nothing": {`plugins = ["glow"]`, `plugins = []`, "toggles.method is required"},
		"params for a plugin not listed": {`plugins = ["glow"]`, "plugins = [\"glow\"]\n[toggles.plugin_params.other]\nroot = \"/x\"",
			"not in toggles.plugins"},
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

// TestLoadAddsExtrasAfterTheEmbeddedFiles: new machines follow the embedded
// files, packaged before user whatever order they come in; a file with a
// known id replaces it in place; an extra using keyboard_node, giving an
// installed plugin a class it does not serve, or failing to parse is refused
// and reported; one naming a plugin that is not installed loads.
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
			{Path: writeExtra(t, dir, "again.toml", strings.Replace(pluginDevice, `"FH1"`, `"FH2"`, 1)), Plugin: "other"},
			{Path: writeExtra(t, dir, "kb.toml", strings.Replace(keyboard, "fake-handheld", "kb-handheld", 1)), Plugin: "fakehw"},
			{Path: writeExtra(t, dir, "classes.toml", rename("class-handheld")+"\n[lighting]\nmethod = \"plugin:fakehw\"\n"), Plugin: "fakehw"},
			{Path: writeExtra(t, dir, "broken.toml", "[device\n"), Plugin: "fakehw"},
		},
		Plugins: []PluginInfo{{ID: "fakehw", Classes: []string{"fans", "power", "buttons"}}},
	}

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
	fh := cat.Configs[len(embedded)]
	if fh.Device.Model != "FH2" || fh.Source() != filepath.Join(dir, "again.toml") ||
		!slices.Equal(fh.Overrides(), []string{filepath.Join(dir, "again.toml")}) ||
		!slices.Equal(fh.Changed(), []string{"device.model"}) {
		t.Errorf("the user plugin's file did not replace the packaged one: model %s, source %s, overrides %v, changed %v",
			fh.Device.Model, fh.Source(), fh.Overrides(), fh.Changed())
	}
	if got := cat.Configs[0].Source(); got != "embedded" || cat.Configs[0].Overrides() != nil {
		t.Errorf("an untouched embedded file: Source %s, Overrides %v", got, cat.Configs[0].Overrides())
	}
	want := []string{"kb.toml", "classes.toml", "broken.toml"}
	if len(cat.Problems) != len(want) {
		t.Fatalf("problems %v, want one each for %v", cat.Problems, want)
	}
	for _, name := range want {
		if !slices.ContainsFunc(cat.Problems, func(e error) bool { return strings.Contains(e.Error(), name) }) {
			t.Errorf("no problem reported for %s: %v", name, cat.Problems)
		}
	}
}

// TestANewMachineCannotTakeAKnownOnesMatch: a file with a new id that claims
// a machine voltaire describes matches after it, so never wins; changing a
// known machine takes its id (a replacement or an overlay).
func TestANewMachineCannotTakeAKnownOnesMatch(t *testing.T) {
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
	if c, merr := cat.Match(); merr != nil || c.Device.ID != z13ID {
		t.Errorf("the Z13 matched %q (%v), want its embedded file", c.Device.ID, merr)
	}
	fakeDMI(t, "FAKE", "Handheld One")
	c, err := cat.Match()
	if err != nil || c.Device.ID != "fake-handheld" {
		t.Errorf("the new machine matched %q (%v)", c.Device.ID, err)
	}
	fakeCPUVendor(t, "AuthenticAMD")
	if c, merr := MatchConfig(); merr != nil || c.Device.ID != "generic-amd" {
		t.Errorf("the embedded-only matcher found %q (%v), want only the generic file", c.Device.ID, merr)
	}
}

// loadUser loads the embedded files plus extras from the user's device
// directory, written from name → content in name order.
func loadUser(t *testing.T, files ...string) (cat Catalog, dir string) {
	t.Helper()
	dir = t.TempDir()
	for i := 0; i < len(files); i += 2 {
		writeExtra(t, dir, files[i], files[i+1])
	}
	extras, err := UserFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cat, err = Load(Sources{Extras: extras}); err != nil {
		t.Fatal(err)
	}
	return cat, dir
}

func mustByID(t *testing.T, cat Catalog, id string) Config {
	t.Helper()
	c, err := cat.ByID(id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const z13Overlay = `
[device]
extends = "asus-rog-flow-z13-2025"
name = "My Z13"

[power]
tdp_max_safe = 80

[toggles]
plugins = ["amd-pstate"]
`

// TestAnOverlayChangesOnlyWhatItSays: tables merge key by key, so the
// overlay's two power keys change and every other key of the base stays;
// the file keeps its place, its source and its embedded keyboard_node-free
// buttons; the override is recorded with the keys it changed; and an
// overlay may name a plugin, which the embedded file may not.
func TestAnOverlayChangesOnlyWhatItSays(t *testing.T) {
	base := mustByID(t, mustLoad(t), z13ID)
	cat, dir := loadUser(t, "z13.toml", z13Overlay)
	if len(cat.Problems) != 0 {
		t.Fatal(cat.Problems)
	}
	c := mustByID(t, cat, z13ID)
	at := func(cat Catalog) int {
		return slices.IndexFunc(cat.Configs, func(c Config) bool { return c.Device.ID == z13ID })
	}
	if at(cat) != at(mustLoad(t)) {
		t.Errorf("the overlaid file moved in match order: %d, was %d", at(cat), at(mustLoad(t)))
	}
	if c.Device.Name != "My Z13" || c.Device.Model != base.Device.Model || len(c.Device.Match) != len(base.Device.Match) {
		t.Errorf("device = %+v", c.Device)
	}
	if c.Power.TDPMaxSafe != 80 || c.Power.TDPMaxForced != base.Power.TDPMaxForced ||
		c.Power.Method != base.Power.Method || len(c.Power.StockPPT) != len(base.Power.StockPPT) {
		t.Errorf("power = %+v, want only tdp_max_safe changed", c.Power)
	}
	if c.Fans.Points != base.Fans.Points || len(c.Fans.Presets) != len(base.Fans.Presets) {
		t.Errorf("fans changed: %+v", c.Fans)
	}
	if c.Toggles.Method != base.Toggles.Method || !slices.Equal(c.Toggles.Plugins, []string{"amd-pstate"}) {
		t.Errorf("toggles = %+v", c.Toggles)
	}
	if c.Source() != "embedded" || !slices.Equal(c.Overrides(), []string{filepath.Join(dir, "z13.toml")}) {
		t.Errorf("Source %s, Overrides %v", c.Source(), c.Overrides())
	}
	if want := []string{"device.name", "power.tdp_max_safe", "toggles.plugins"}; !slices.Equal(c.Changed(), want) {
		t.Errorf("Changed = %v, want %v", c.Changed(), want)
	}
	if base.Power.TDPMaxSafe == 80 || base.Device.Name == "My Z13" {
		t.Error("the overlay changed the cached embedded config")
	}
	if again := mustByID(t, mustLoad(t), z13ID); again.Power.TDPMaxSafe != base.Power.TDPMaxSafe {
		t.Error("the overlay leaked into a later Load")
	}
}

func mustLoad(t *testing.T) Catalog {
	t.Helper()
	cat, err := Load(Sources{})
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// TestOverlayArraysReplace: an array (of values or of tables) in an overlay
// replaces the base's whole.
func TestOverlayArraysReplace(t *testing.T) {
	cat, _ := loadUser(t, "z13.toml", `
[device]
extends = "asus-rog-flow-z13-2025"
[[device.match]]
vendor = "ASUSTeK COMPUTER INC."
product = "Something Else"

[fans]
labels = ["Left", "Right"]
`)
	if len(cat.Problems) != 0 {
		t.Fatal(cat.Problems)
	}
	c := mustByID(t, cat, z13ID)
	if len(c.Device.Match) != 1 || c.Device.Match[0].Product != "Something Else" || c.Device.Match[0].ProductPrefix != "" {
		t.Errorf("match = %+v, want the overlay's one pattern", c.Device.Match)
	}
	if !slices.Equal(c.Fans.Labels, []string{"Left", "Right"}) {
		t.Errorf("labels = %v", c.Fans.Labels)
	}
}

// TestOverlaysAndReplacementsInPrecedence: packaged plugins, then user
// plugins, then the user's device directory, whatever order the extras come
// in; within a rank whole files go first, so an overlay can extend a machine
// a later-named file adds; and a replacement drops every earlier override.
func TestOverlaysAndReplacementsInPrecedence(t *testing.T) {
	dir := t.TempDir()
	safe := func(w int) string {
		return fmt.Sprintf("[device]\nextends = %q\n[power]\ntdp_max_safe = %d\n", z13ID, w)
	}
	user := writeExtra(t, dir, "user.toml", safe(70))
	userPlugin := writeExtra(t, dir, "userplugin.toml", safe(65))
	packaged := writeExtra(t, dir, "packaged.toml", safe(60))
	cat, err := Load(Sources{Extras: []Extra{
		{Path: user},
		{Path: userPlugin, Plugin: "b"},
		{Path: packaged, Plugin: "a", Packaged: true},
	}})
	if err != nil || len(cat.Problems) != 0 {
		t.Fatal(err, cat.Problems)
	}
	c := mustByID(t, cat, z13ID)
	if c.Power.TDPMaxSafe != 70 || !slices.Equal(c.Overrides(), []string{packaged, userPlugin, user}) {
		t.Errorf("tdp_max_safe %d, overrides %v; want the user's 70 last", c.Power.TDPMaxSafe, c.Overrides())
	}

	// An overlay named before the file it extends still finds it.
	cat, _ = loadUser(t, "a-overlay.toml", "[device]\nextends = \"fake-handheld\"\nname = \"Renamed\"\n",
		"b-new.toml", pluginDevice)
	if len(cat.Problems) != 0 || mustByID(t, cat, "fake-handheld").Device.Name != "Renamed" {
		t.Errorf("the overlay did not reach the new machine: %v", cat.Problems)
	}

	// A replacement after a plugin's overlay drops it: only the replacement
	// and what comes after it count.
	repl := strings.Replace(pluginDevice, `id = "fake-handheld"`, `id = "`+z13ID+`"`, 1)
	dir = t.TempDir()
	pluginOverlay := writeExtra(t, dir, "plugin.toml", safe(60))
	a := writeExtra(t, dir, "a.toml", repl)
	b := writeExtra(t, dir, "b.toml", "[device]\nextends = \""+z13ID+"\"\nname = \"Again\"\n")
	cat, err = Load(Sources{Extras: []Extra{{Path: a}, {Path: b}, {Path: pluginOverlay, Plugin: "a", Packaged: true}}})
	if err != nil {
		t.Fatal(err)
	}
	c = mustByID(t, cat, z13ID)
	if len(cat.Problems) != 0 || c.Device.Model != "FH1" || c.Device.Name != "Again" || c.Source() != a ||
		!slices.Equal(c.Overrides(), []string{a, b}) {
		t.Errorf("replaced then overlaid: %+v source %s overrides %v (%v)", c.Device, c.Source(), c.Overrides(), cat.Problems)
	}
	if len(cat.Configs) != len(mustLoad(t).Configs) {
		t.Error("a replacement added a file instead of taking the old one's place")
	}
}

// TestOverlaysRefuse: what an overlay may not do. Each leaves the base as
// it was.
func TestOverlaysRefuse(t *testing.T) {
	for _, tc := range []struct{ name, file, want string }{
		{"a misspelt key", "[power]\ntdp_max_sfae = 90\n", "unknown keys: power.tdp_max_sfae"},
		{"an invalid result", "[power]\ntdp_min = 200\n", "tdp"},
		{"an unknown base", "", "which no device file has"},
		{"its own id", "[device]\nid = \"x\"\n", "drop device.id"},
		{"a keyboard_node", "[[buttons]]\nid = \"b\"\nlabel = \"B\"\nmethod = \"evdev-key\"\ndevice = \"AT\"\nkeycode = 1\nkeyboard_node = \"x\"\n", "keyboard_node"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := z13ID
			if tc.name == "an unknown base" {
				base = "no-such-machine"
			}
			file := fmt.Sprintf("[device]\nextends = %q\n", base) + tc.file
			if tc.name == "its own id" {
				file = fmt.Sprintf("[device]\nextends = %q\nid = \"x\"\n", base)
			}
			cat, _ := loadUser(t, "o.toml", file)
			if len(cat.Problems) != 1 || !strings.Contains(cat.Problems[0].Error(), tc.want) {
				t.Fatalf("problems %v, want one mentioning %q", cat.Problems, tc.want)
			}
			if got, want := mustByID(t, cat, z13ID).Power.TDPMin, mustByID(t, mustLoad(t), z13ID).Power.TDPMin; got != want {
				t.Errorf("tdp_min %d after a refused overlay, want %d", got, want)
			}
		})
	}
	cat, _ := loadUser(t, "o.toml", "[device]\nextends = 3\n")
	if len(cat.Problems) != 1 || !strings.Contains(cat.Problems[0].Error(), "device.extends") {
		t.Errorf("a non-string extends: %v", cat.Problems)
	}
}

// TestAnOverlayKeepsAnEmbeddedKeyboardNode: an overlay that does not touch
// the buttons keeps the embedded file's reviewed keyboard_node buttons.
func TestAnOverlayKeepsAnEmbeddedKeyboardNode(t *testing.T) {
	cat, _ := loadUser(t, "oxp.toml", "[device]\nextends = \"onexplayer-x2-mini-pro\"\nname = \"Mine\"\n")
	if len(cat.Problems) != 0 {
		t.Fatal(cat.Problems)
	}
	c := mustByID(t, cat, "onexplayer-x2-mini-pro")
	if !slices.ContainsFunc(c.Buttons, func(b ButtonConfig) bool { return b.KeyboardNode != "" }) {
		t.Error("the embedded keyboard_node buttons were lost")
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

// TestAFeaturePluginsParams: [toggles.plugin_params.<id>] decodes beside the
// plugins it configures.
func TestAFeaturePluginsParams(t *testing.T) {
	c, err := parsePluginDevice(t, func(raw string) string {
		return strings.Replace(raw, `plugins = ["glow"]`, "plugins = [\"glow\"]\n[toggles.plugin_params.glow]\nroot = \"/tmp/glow\"", 1)
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Toggles.PluginParams["glow"]["root"] != "/tmp/glow" {
		t.Errorf("plugin_params = %v", c.Toggles.PluginParams)
	}
}

// TestAUserFileCanStartFromGenericAMD: an overlay on generic-amd adds what the
// user's machine has and stays the fallback; a file of the user's own, with
// its own id and DMI pattern, describes the machine and wins over it.
func TestAUserFileCanStartFromGenericAMD(t *testing.T) {
	fakeDMI(t, "FRAMEWORK", "Laptop 13")
	fakeCPUVendor(t, "AuthenticAMD")
	cat, _ := loadUser(t, "generic.toml", `
[device]
extends = "generic-amd"

[profiles]
labels = { low-power = "Eco" }
`)
	if len(cat.Problems) != 0 {
		t.Fatal(cat.Problems)
	}
	c, err := cat.Match()
	if err != nil || c.Device.ID != "generic-amd" || !c.Device.Fallback || c.Profiles.Labels["low-power"] != "Eco" {
		t.Fatalf("matched %q (%v), labels %v", c.Device.ID, err, c.Profiles.Labels)
	}
	if c.Profiles.Labels["balanced"] != "Balanced" {
		t.Error("the overlay dropped the base's other labels")
	}

	cat, _ = loadUser(t, "mine.toml", `
[device]
id    = "framework-13"
model = "Laptop 13"

[[device.match]]
vendor  = "FRAMEWORK"
product = "Laptop 13"

[cpu]
boost = "cpufreq"
`)
	if c, err := cat.Match(); err != nil || c.Device.ID != "framework-13" {
		t.Errorf("matched %q (%v), want the user's own file over the fallback", c.Device.ID, err)
	}
}
