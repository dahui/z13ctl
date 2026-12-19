package device

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

type fakeRumble struct{}

func (fakeRumble) Range() (lo, hi int, err error) { return 0, 100, nil }
func (fakeRumble) Get() (int, error)              { return 100, nil }
func (fakeRumble) Set(int) error                  { return nil }

// everyClass is a config with one block of every class, each naming method
// (a button's method too). Assemble does not validate, so only what the
// factories read matters.
func everyClass(method string) Config {
	return Config{
		Device:    Meta{ID: "every", Model: "E", Name: "Every"},
		Fans:      &FansConfig{Method: method},
		Power:     &PowerConfig{Method: method},
		Profiles:  &ProfilesConfig{Method: method},
		Lighting:  &LightingConfig{Method: method},
		Toggles:   &TogglesConfig{Method: method},
		Battery:   &BatteryConfig{Method: method},
		Undervolt: &UndervoltConfig{Method: method},
		CPU:       &CPUConfig{Boost: method},
		Rumble:    &RumbleConfig{Method: method},
		Telemetry: &TelemetryConfig{Method: method},
		Buttons:   []ButtonConfig{{ID: "b", Label: "B", Method: method}},
	}
}

// everyCapability is what Device.Unavailable names each class.
var everyCapability = []string{"fans", "power", "profiles", "lighting", "toggles", "battery",
	"undervolt", "cpu-boost", "rumble", "telemetry", "buttons"}

// answer is what every factory registerEveryClass installs returns as its
// error, read at call time so a test can change it between assemblies.
type answer struct{ err error }

// registerEveryClass registers method for every class, each factory
// answering a.err (nil for a working fake).
func registerEveryClass(t *testing.T, method string, a *answer) {
	t.Helper()
	fansFactories[method] = func(FansConfig) (driver.FanController, error) { return fakeFans{}, a.err }
	powerFactories[method] = func(PowerConfig) (driver.PowerLimiter, error) { return fakePower{}, a.err }
	profilesFactories[method] = func(ProfilesConfig) (driver.ProfileController, error) { return fakeProfiles{}, a.err }
	lightingFactories[method] = func(LightingConfig) (driver.Lighting, error) { return fakeLighting{}, a.err }
	togglesFactories[method] = func(TogglesConfig) (driver.Toggles, error) { return fakeToggles{}, a.err }
	batteryFactories[method] = func(BatteryConfig) (driver.Battery, error) { return fakeBattery{}, a.err }
	undervoltFactories[method] = func(UndervoltConfig) (driver.Undervolter, error) { return fakeUndervolt{}, a.err }
	cpuBoostFactories[method] = func(CPUConfig) (driver.CPUBoost, error) { return fakeCPUBoost{}, a.err }
	rumbleFactories[method] = func(RumbleConfig) (driver.Rumble, error) { return fakeRumble{}, a.err }
	telemetryFactories[method] = func(TelemetryConfig) (driver.Telemetry, error) { return fakeTelemetry{}, a.err }
	buttonsFactories[method] = func(ButtonConfig) (driver.Buttons, error) { return fakeButtons{}, a.err }
	t.Cleanup(func() {
		delete(fansFactories, method)
		delete(powerFactories, method)
		delete(profilesFactories, method)
		delete(lightingFactories, method)
		delete(togglesFactories, method)
		delete(batteryFactories, method)
		delete(undervoltFactories, method)
		delete(cpuBoostFactories, method)
		delete(rumbleFactories, method)
		delete(telemetryFactories, method)
		delete(buttonsFactories, method)
	})
}

// present lists the capability fields d has, by their Unavailable names.
func present(d *Device) []string {
	var have []string
	for name, ok := range map[string]bool{
		"fans": d.Fans != nil, "power": d.Power != nil, "profiles": d.Profiles != nil,
		"lighting": d.Lighting != nil, "toggles": d.Toggles != nil, "battery": d.Battery != nil,
		"undervolt": d.Undervolt != nil, "cpu-boost": d.CPUBoost != nil, "rumble": d.Rumble != nil,
		"telemetry": d.Telemetry != nil, "buttons": d.Buttons != nil || len(d.ButtonList) > 0,
	} {
		if ok {
			have = append(have, name)
		}
	}
	slices.Sort(have)
	return have
}

// TestEveryClassHonorsUnavailable: any factory may answer *UnavailableError,
// not only the three that did (power, lighting, undervolt): the capability is
// absent with the reason and the device still assembles. Any other factory
// error still fails the device, class by class.
func TestEveryClassHonorsUnavailable(t *testing.T) {
	var a answer
	registerEveryClass(t, "test-every", &a)
	c := everyClass("test-every")

	d, aerr := Assemble(c)
	if aerr != nil {
		t.Fatalf("working fakes: %v", aerr)
	}
	want := slices.Clone(everyCapability)
	slices.Sort(want)
	if got := present(d); !slices.Equal(got, want) {
		t.Fatalf("working fakes assembled %v, want %v", got, want)
	}

	a.err = &UnavailableError{Reason: "not installed"}
	if d, aerr = Assemble(c); aerr != nil {
		t.Fatalf("unavailable everywhere failed the device: %v", aerr)
	}
	if got := present(d); len(got) != 0 {
		t.Errorf("unavailable factories assembled %v", got)
	}
	if len(d.ButtonList) != 0 || d.DefaultButton != "" {
		t.Errorf("an unavailable button is offered: %+v", d.ButtonList)
	}
	for _, capability := range everyCapability {
		if got := d.Missing(capability, "none"); got != "not installed" {
			t.Errorf("Missing(%s) = %q, want the factory's reason", capability, got)
		}
	}

	a.err = errors.New("broken")
	registerEveryClass(t, "test-ok", &answer{})
	for _, capability := range everyCapability {
		// Every other class works; only this one breaks.
		one := everyClass("test-every")
		retarget(&one, capability, "test-ok", true)
		if _, aerr := Assemble(one); aerr == nil {
			t.Errorf("%s: a failing factory assembled a device", capability)
		}
	}
}

// retarget points every block of c except capability (or, with others false,
// only capability) at method.
func retarget(c *Config, capability, method string, others bool) {
	set := func(name string, m *string) {
		if (name == capability) != others {
			*m = method
		}
	}
	set("fans", &c.Fans.Method)
	set("power", &c.Power.Method)
	set("profiles", &c.Profiles.Method)
	set("lighting", &c.Lighting.Method)
	set("toggles", &c.Toggles.Method)
	set("battery", &c.Battery.Method)
	set("undervolt", &c.Undervolt.Method)
	set("cpu-boost", &c.CPU.Boost)
	set("rumble", &c.Rumble.Method)
	set("telemetry", &c.Telemetry.Method)
	set("buttons", &c.Buttons[0].Method)
}

// TestUnavailableFansKeepThePowerEngine: with the fan method unavailable the
// power limits are still offered, through an engine with no fan control
// (which then refuses any limit the floor covers), and nothing can release.
func TestUnavailableFansKeepThePowerEngine(t *testing.T) {
	var a answer
	registerEveryClass(t, "test-every", &a)
	fansFactories["test-nofans"] = func(FansConfig) (driver.FanController, error) {
		return nil, &UnavailableError{Reason: "no fan module"}
	}
	t.Cleanup(func() { delete(fansFactories, "test-nofans") })
	c := everyClass("test-every")
	c.Fans.Method = "test-nofans"
	d, aerr := Assemble(c)
	if aerr != nil {
		t.Fatal(aerr)
	}
	if d.Fans != nil || d.releaseFans != nil || d.Power == nil {
		t.Errorf("fans %v, release %v, power %v; want no fans and the engine", d.Fans != nil, d.releaseFans != nil, d.Power != nil)
	}
}

// fakeProvider is a PluginProvider serving every class with the fakes,
// recording which plugin each call named.
type fakeProvider struct{ asked *[]string }

func (p fakeProvider) note(class, id string) { *p.asked = append(*p.asked, class+"="+id) }

func (p fakeProvider) Fans(id string, _ FansConfig) (driver.FanController, error) {
	p.note("fans", id)
	return fakeFans{}, nil
}
func (p fakeProvider) Power(id string, _ PowerConfig) (driver.PowerLimiter, error) {
	p.note("power", id)
	return fakePower{}, nil
}
func (p fakeProvider) Profiles(id string, _ ProfilesConfig) (driver.ProfileController, error) {
	p.note("profiles", id)
	return fakeProfiles{}, nil
}
func (p fakeProvider) Lighting(id string, _ LightingConfig) (driver.Lighting, error) {
	p.note("lighting", id)
	return fakeLighting{}, nil
}
func (p fakeProvider) Toggles(id string, _ TogglesConfig) (driver.Toggles, error) {
	p.note("toggles", id)
	return fakeToggles{}, nil
}
func (p fakeProvider) Battery(id string, _ BatteryConfig) (driver.Battery, error) {
	p.note("battery", id)
	return fakeBattery{}, nil
}
func (p fakeProvider) Rumble(id string, _ RumbleConfig) (driver.Rumble, error) {
	p.note("rumble", id)
	return fakeRumble{}, nil
}
func (p fakeProvider) Telemetry(id string, _ TelemetryConfig) (driver.Telemetry, error) {
	p.note("telemetry", id)
	return fakeTelemetry{}, nil
}
func (p fakeProvider) Buttons(id string, _ ButtonConfig) (driver.Buttons, error) {
	p.note("buttons", id)
	return fakeButtons{}, nil
}

func (p fakeProvider) Features(id string) (driver.Toggles, error) {
	p.note("features", id)
	return newListToggles(id + ".glow"), nil
}

// pluginClasses is every class a plugin may serve.
var pluginClasses = []string{"fans", "power", "profiles", "lighting", "toggles", "battery",
	"rumble", "telemetry", "buttons"}

// TestPluginMethodsReachTheProvider: a "plugin:<id>" method goes to the
// provider, with the id less the prefix, for every class a plugin may serve.
func TestPluginMethodsReachTheProvider(t *testing.T) {
	var a answer
	registerEveryClass(t, "test-every", &a)
	c := everyClass("test-every")
	for _, class := range pluginClasses {
		retarget(&c, class, "plugin:fakehw", false)
	}
	var asked []string
	d, aerr := AssembleWith(c, fakeProvider{asked: &asked})
	if aerr != nil {
		t.Fatal(aerr)
	}
	want := make([]string, len(pluginClasses))
	for i, class := range pluginClasses {
		want[i] = class + "=fakehw"
	}
	slices.Sort(asked)
	slices.Sort(want)
	if !slices.Equal(asked, want) {
		t.Errorf("provider asked %v, want %v", asked, want)
	}
	if got := present(d); len(got) != len(everyCapability) {
		t.Errorf("assembled %v, want every class", got)
	}
}

// TestPluginMethodsWithoutAProvider: where no plugin can run (the CLI's own
// assembly, setup), a plugin-backed capability is unavailable with the reason
// that says so, and the device still assembles.
func TestPluginMethodsWithoutAProvider(t *testing.T) {
	var a answer
	registerEveryClass(t, "test-every", &a)
	c := everyClass("test-every")
	for _, class := range pluginClasses {
		retarget(&c, class, "plugin:fakehw", false)
	}
	d, aerr := Assemble(c)
	if aerr != nil {
		t.Fatal(aerr)
	}
	if got := present(d); !slices.Equal(got, []string{"cpu-boost", "undervolt"}) {
		t.Errorf("without a provider assembled %v, want only the compiled-in classes", got)
	}
	for _, class := range pluginClasses {
		if got := d.Missing(class, "none"); got != PluginReason("fakehw") {
			t.Errorf("Missing(%s) = %q, want PluginReason", class, got)
		}
	}
	if got := d.Missing("charge-limit", "none"); got != PluginReason("fakehw") {
		t.Errorf("the charge limit does not follow its battery: %q", got)
	}
}

// TestNoPluginServesUndervoltOrBoost: the two classes protocol v1 leaves out
// fail the device when a file gives them to a plugin, provider or not.
func TestNoPluginServesUndervoltOrBoost(t *testing.T) {
	var a answer
	registerEveryClass(t, "test-every", &a)
	for _, class := range []string{"undervolt", "cpu-boost"} {
		c := everyClass("test-every")
		retarget(&c, class, "plugin:fakehw", false)
		var asked []string
		for _, p := range []PluginProvider{nil, fakeProvider{asked: &asked}} {
			if _, aerr := AssembleWith(c, p); aerr == nil || !strings.Contains(aerr.Error(), "a plugin cannot serve") {
				t.Errorf("%s by plugin (provider %v): %v", class, p != nil, aerr)
			}
		}
	}
}

// listToggles is a Toggles over a fixed list, recording writes.
type listToggles struct {
	specs  []string
	values map[string]int
}

func newListToggles(ids ...string) *listToggles {
	return &listToggles{specs: ids, values: map[string]int{}}
}

func (l *listToggles) List() []driver.ToggleSpec {
	out := make([]driver.ToggleSpec, len(l.specs))
	for i, id := range l.specs {
		out[i] = driver.ToggleSpec{ID: id, Kind: driver.ToggleBool}
	}
	return out
}

func (l *listToggles) Get(id string) (int, error) { return l.values[id], nil }
func (l *listToggles) Set(id string, v int) error { l.values[id] = v; return nil }

// pendingToggles adds driver.RebootPending to a listToggles.
type pendingToggles struct {
	*listToggles
	pending bool
	err     error
}

func (p pendingToggles) PendingReboot() (bool, error) { return p.pending, p.err }

func TestMergeToggles(t *testing.T) {
	if MergeToggles(nil, nil) != nil {
		t.Error("no parts must merge to nil")
	}
	core := newListToggles("boot_sound", "panel_overdrive")
	if MergeToggles(nil, core) != driver.Toggles(core) {
		t.Error("one part must be returned as is, keeping its optional interfaces")
	}
	plugin := newListToggles("fakehw.glow", "boot_sound")
	m := MergeToggles(core, nil, plugin)
	var ids []string
	for _, s := range m.List() {
		ids = append(ids, s.ID)
	}
	if fmt.Sprint(ids) != "[boot_sound panel_overdrive fakehw.glow]" {
		t.Errorf("List = %v, want core first and each id once", ids)
	}
	if err := m.Set("fakehw.glow", 1); err != nil || plugin.values["fakehw.glow"] != 1 {
		t.Errorf("a plugin feature did not reach its plugin: %v", err)
	}
	if err := m.Set("boot_sound", 1); err != nil || core.values["boot_sound"] != 1 || plugin.values["boot_sound"] != 0 {
		t.Errorf("a shared id reached the plugin, not core: %v", err)
	}
	if v, err := m.Get("fakehw.glow"); err != nil || v != 1 {
		t.Errorf("Get(fakehw.glow) = %d, %v", v, err)
	}
	if err := m.Set("nope", 1); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("an unknown id: %v, want ErrUnsupported", err)
	}
	if _, err := m.Get("nope"); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("an unknown id: %v, want ErrUnsupported", err)
	}
}

// TestMergedPendingReboot: false only when every part can say and says so.
func TestMergedPendingReboot(t *testing.T) {
	say := func(pending bool, err error) driver.Toggles {
		return pendingToggles{listToggles: newListToggles(), pending: pending, err: err}
	}
	mute := newListToggles()
	for name, tc := range map[string]struct {
		parts   []driver.Toggles
		pending bool
		err     bool
	}{
		"every part says no":       {[]driver.Toggles{say(false, nil), say(false, nil)}, false, false},
		"one part says yes":        {[]driver.Toggles{say(false, nil), say(true, nil)}, true, false},
		"yes beside a mute part":   {[]driver.Toggles{mute, say(true, nil)}, true, false},
		"no beside a mute part":    {[]driver.Toggles{mute, say(false, nil)}, false, true},
		"no beside a failed read":  {[]driver.Toggles{say(false, errors.New("x")), say(false, nil)}, false, true},
		"no part can say anything": {[]driver.Toggles{mute, newListToggles()}, false, true},
	} {
		rp, ok := MergeToggles(tc.parts...).(driver.RebootPending)
		if !ok {
			t.Fatalf("%s: the merge does not offer RebootPending", name)
		}
		pending, err := rp.PendingReboot()
		if pending != tc.pending || (err != nil) != tc.err {
			t.Errorf("%s: PendingReboot = %v, %v; want %v, error %v", name, pending, err, tc.pending, tc.err)
		}
	}
}
