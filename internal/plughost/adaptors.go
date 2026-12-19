package plughost

// adaptors.go — device.PluginProvider: one adaptor per class, each an
// internal/driver interface over a plugin's ops. Static methods answer from
// the device file and the plugin's first description, never by calling it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	api "github.com/voltaire-app/voltaire/api/v2"
	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// Remote is implemented by every driver a plugin serves, so the daemon can
// tell one from a compiled-in driver where it matters (a plugin's battery is
// not an EC probe).
type Remote interface {
	PluginID() string
}

// remote is the part every adaptor shares.
type remote struct{ in *instance }

// PluginID names the plugin serving the driver.
func (r remote) PluginID() string { return r.in.id }

// do calls op and decodes its result into out (nil for none).
func (r remote) do(op string, args, out any) error {
	raw, err := r.in.call(op, args)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if len(raw) == 0 {
		return fmt.Errorf("plugin %s: %s answered no result", r.in.id, op)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("plugin %s: %s: %w", r.in.id, op, err)
	}
	return nil
}

var _ device.PluginProvider = (*Host)(nil)

// Fans serves [fans] method = "plugin:<id>". The shape is the device file's;
// a plugin reporting another point count is refused, as a compiled-in
// driver's mismatch fails closed.
func (h *Host) Fans(id string, c device.FansConfig) (driver.FanController, error) {
	in, d, err := h.bound(id, apiplugin.ClassFans)
	if err != nil {
		return nil, err
	}
	if d.Fans == nil {
		return nil, &device.UnavailableError{Reason: fmt.Sprintf("the %s plugin %v about fans", id, errNoDescription)}
	}
	if d.Fans.Points != c.Points {
		return nil, &device.UnavailableError{Reason: fmt.Sprintf(
			"the %s plugin reports %d fan curve points, and the device file %d", id, d.Fans.Points, c.Points)}
	}
	shape := c.Shape()
	if d.Fans.PWMMax > 0 {
		shape.PWMMax = d.Fans.PWMMax
	}
	if len(shape.Labels) == 0 {
		shape.Labels = d.Fans.Labels
	}
	if shape.RPMMax == 0 {
		shape.RPMMax = d.Fans.RPMMax
	}
	if len(shape.Presets) == 0 {
		shape.Presets = d.Fans.Presets
	}
	if shape.SleepReleaseSettle == 0 {
		shape.SleepReleaseSettle = time.Duration(d.Fans.SleepReleaseSettleMS) * time.Millisecond
	}
	return fans{remote{in}, shape}, nil
}

type fans struct {
	remote
	shape driver.FanShape
}

func (f fans) Shape() driver.FanShape { return f.shape }

func (f fans) ReadRPM() ([]int, error) {
	var r apiplugin.RPM
	err := f.do(apiplugin.OpFansRPM, nil, &r)
	return r.RPM, err
}

func (f fans) ReadMode() (driver.FanMode, error) {
	var m apiplugin.Mode
	if err := f.do(apiplugin.OpFansMode, nil, &m); err != nil {
		return driver.FanModeUnknown, err
	}
	switch driver.FanMode(m.Mode) {
	case driver.FanModeFullSpeed, driver.FanModeCustom, driver.FanModeAuto:
		return driver.FanMode(m.Mode), nil
	}
	return driver.FanModeUnknown, nil
}

func (f fans) ApplyCurve(pts []api.FanCurvePoint) error {
	return f.do(apiplugin.OpFansApply, apiplugin.Curve{Points: pts}, nil)
}

func (f fans) LiveCurve() ([]api.FanCurvePoint, error) {
	var c apiplugin.Curve
	err := f.do(apiplugin.OpFansLive, nil, &c)
	return c.Points, err
}

func (f fans) Release() error { return f.do(apiplugin.OpFansRelease, nil, nil) }

// Power serves [power] method = "plugin:<id>". The envelope is the device
// file's, per power source; the plugin names its interface and, where the
// file has no boot cache, what the limits read at boot.
func (h *Host) Power(id string, c device.PowerConfig) (driver.PowerLimiter, error) {
	in, d, err := h.bound(id, apiplugin.ClassPower)
	if err != nil {
		return nil, err
	}
	ac, battery := c.Envelope(), c.EnvelopeBattery()
	iface := "plugin:" + id
	if d.Power != nil && d.Power.Interface != "" {
		iface = d.Power.Interface
	}
	for _, env := range []*driver.PowerEnvelope{&ac, &battery} {
		env.Interface = iface
		if d.Power != nil && d.Power.Initial != nil && env.Initial == (api.TDPState{}) {
			env.Initial = *d.Power.Initial
		}
	}
	return power{remote{in}, ac, battery, h.opts.OnAC}, nil
}

type power struct {
	remote
	ac, battery driver.PowerEnvelope
	onAC        func() (bool, error)
}

// Envelope is the current source's: the battery cap applies the moment the
// charger is unplugged, and an unknown source counts as battery.
func (p power) Envelope() driver.PowerEnvelope {
	if p.onAC == nil {
		return p.ac
	}
	if on, err := p.onAC(); err == nil && on {
		return p.ac
	}
	return p.battery
}

// DeviceEnvelope is the AC envelope, touching nothing (driver.DeviceEnvelope).
func (p power) DeviceEnvelope() driver.PowerEnvelope { return p.ac }

func (p power) Read() (api.TDPState, error) {
	var s api.TDPState
	err := p.do(apiplugin.OpPowerRead, nil, &s)
	return s, err
}

func (p power) Apply(s api.TDPState) error { return p.do(apiplugin.OpPowerApply, s, nil) }

// Profiles serves [profiles] method = "plugin:<id>". The names offered are
// the device file's.
func (h *Host) Profiles(id string, c device.ProfilesConfig) (driver.ProfileController, error) {
	in, d, err := h.bound(id, apiplugin.ClassProfiles)
	if err != nil {
		return nil, err
	}
	pr := profiles{remote: remote{in}, names: c.Names, def: c.Default, labels: map[string]string{}}
	if d.Profiles != nil {
		for n, l := range d.Profiles.Labels {
			pr.labels[n] = l
		}
		if pr.def == "" {
			pr.def = d.Profiles.Default
		}
	}
	for n, l := range c.Labels {
		pr.labels[n] = l
	}
	if pr.def == "" && len(pr.names) > 0 {
		pr.def = pr.names[0]
	}
	return pr, nil
}

type profiles struct {
	remote
	names  []string
	def    string
	labels map[string]string
}

func (p profiles) Names() []string { return p.names }
func (p profiles) Default() string { return p.def }

func (p profiles) Label(name string) string {
	if l := p.labels[name]; l != "" {
		return l
	}
	return api.ProfileLabel(name)
}

func (p profiles) Get() (string, error) {
	var n apiplugin.Name
	err := p.do(apiplugin.OpProfilesGet, nil, &n)
	return n.Name, err
}

func (p profiles) Set(name string) error {
	return p.do(apiplugin.OpProfilesSet, apiplugin.Name{Name: name}, nil)
}

// Lighting serves [lighting] method = "plugin:<id>": what it can do is the
// plugin's description.
func (h *Host) Lighting(id string, _ device.LightingConfig) (driver.Lighting, error) {
	in, d, err := h.bound(id, apiplugin.ClassLighting)
	if err != nil {
		return nil, err
	}
	if d.Lighting == nil || len(d.Lighting.Zones) == 0 {
		return nil, &device.UnavailableError{Reason: fmt.Sprintf("the %s plugin %v about lighting", id, errNoDescription)}
	}
	return lighting{remote{in}, lightingCaps(*d.Lighting)}, nil
}

type lighting struct {
	remote
	caps driver.LightingCaps
}

func (l lighting) Caps() driver.LightingCaps { return l.caps }

func (l lighting) Zones() []string {
	names := make([]string, len(l.caps.Zones))
	for i, z := range l.caps.Zones {
		names[i] = z.Name
	}
	return names
}

func (l lighting) Apply(zone string, s api.LightingState) error {
	return l.do(apiplugin.OpLightingApply, apiplugin.LightingApply{Zone: zone, State: s}, nil)
}

func (l lighting) Off(zone string) error {
	return l.do(apiplugin.OpLightingOff, apiplugin.Zone{Zone: zone}, nil)
}

func (l lighting) SetBrightness(zone string, level int) error {
	return l.do(apiplugin.OpLightingBrightness, apiplugin.Brightness{Zone: zone, Level: level}, nil)
}

// PresentZones is the plugin's answer, or none when it cannot be asked: a
// zone whose hardware cannot be confirmed is not offered as present.
func (l lighting) PresentZones() []string {
	var z apiplugin.Zones
	if err := l.do(apiplugin.OpLightingPresent, nil, &z); err != nil {
		return nil
	}
	return z.Zones
}

func (l lighting) Reopen() error { return l.do(apiplugin.OpLightingReopen, nil, nil) }

// Toggles serves [toggles] method = "plugin:<id>": the plugin's toggles under
// their own ids.
func (h *Host) Toggles(id string, _ device.TogglesConfig) (driver.Toggles, error) {
	return h.toggles(id, "")
}

// Features serves [toggles] plugins: the plugin's toggles as "<id>.<name>".
func (h *Host) Features(id string) (driver.Toggles, error) {
	return h.toggles(id, id+".")
}

func (h *Host) toggles(id, prefix string) (driver.Toggles, error) {
	in, d, err := h.bound(id, apiplugin.ClassToggles)
	if err != nil {
		return nil, err
	}
	t := toggles{remote: remote{in}, prefix: prefix}
	for _, s := range d.Toggles {
		spec := toggleSpec(s, prefix, id)
		if err := spec.Check(); err != nil {
			return nil, &device.UnavailableError{Reason: fmt.Sprintf("the %s plugin described a toggle no client can draw: %v", id, err)}
		}
		t.specs = append(t.specs, spec)
	}
	return t, nil
}

// toggleSpec is a described toggle as the daemon serves it.
func toggleSpec(s apiplugin.ToggleSpec, prefix, id string) driver.ToggleSpec {
	spec := driver.ToggleSpec{
		ID: prefix + s.ID, Label: s.Label, Kind: driver.ToggleKind(s.Kind),
		Description: s.Description, Values: s.Values,
		Min: s.Min, Max: s.Max, Step: s.Step, Unit: s.Unit,
		ReadOnly: s.ReadOnly, Group: s.Group, Tunable: s.Tunable,
		Slot: s.Slot, Replace: s.Replace, Quick: s.Quick,
		Source: device.PluginMethodPrefix + id,
	}
	for _, c := range s.Choices {
		spec.Choices = append(spec.Choices, driver.ToggleChoiceValue{Value: c.Value, Label: c.Label})
	}
	return spec
}

type toggles struct {
	remote
	prefix string
	specs  []driver.ToggleSpec
}

func (t toggles) List() []driver.ToggleSpec { return t.specs }

// own maps a served id to the plugin's, false for one it does not offer.
func (t toggles) own(id string) (string, bool) {
	for _, s := range t.specs {
		if s.ID == id {
			return strings.TrimPrefix(id, t.prefix), true
		}
	}
	return "", false
}

func (t toggles) Get(id string) (int, error) {
	bare, ok := t.own(id)
	if !ok {
		return 0, driver.ErrUnsupported
	}
	var v apiplugin.Value
	err := t.do(apiplugin.OpTogglesGet, apiplugin.ID{ID: bare}, &v)
	return v.Value, err
}

func (t toggles) Set(id string, value int) error {
	bare, ok := t.own(id)
	if !ok {
		return driver.ErrUnsupported
	}
	return t.do(apiplugin.OpTogglesSet, apiplugin.ToggleSet{ID: bare, Value: value}, nil)
}

// Release asks the plugin to hand id back; one that does not implement it
// answers unsupported.
func (t toggles) Release(id string) error {
	bare, ok := t.own(id)
	if !ok {
		return driver.ErrUnsupported
	}
	return t.do(apiplugin.OpTogglesRelease, apiplugin.ID{ID: bare}, nil)
}

// PendingReboot asks the plugin; one that does not implement it answers
// unsupported, which the daemon reads as "cannot say".
func (t toggles) PendingReboot() (bool, error) {
	var p apiplugin.Pending
	err := t.do(apiplugin.OpTogglesPending, nil, &p)
	return p.Pending, err
}

// Battery serves [battery] method = "plugin:<id>". What it offers, and the
// charge limit's range, are the device file's.
func (h *Host) Battery(id string, c device.BatteryConfig) (driver.Battery, error) {
	in, _, err := h.bound(id, apiplugin.ClassBattery)
	if err != nil {
		return nil, err
	}
	return battery{remote{in}, c.Caps()}, nil
}

type battery struct {
	remote
	caps driver.BatteryCaps
}

func (b battery) Caps() driver.BatteryCaps { return b.caps }

func (b battery) ChargeLimit() (int, error) {
	var v apiplugin.Value
	err := b.do(apiplugin.OpBatteryLimit, nil, &v)
	return v.Value, err
}

func (b battery) SetChargeLimit(percent int) error {
	return b.do(apiplugin.OpBatterySetLimit, apiplugin.Value{Value: percent}, nil)
}

func (b battery) Status() (driver.BatteryStatus, error) {
	var s apiplugin.BatteryStatus
	if err := b.do(apiplugin.OpBatteryStatus, nil, &s); err != nil {
		return driver.BatteryStatus{}, err
	}
	return batteryStatus(s), nil
}

// Rumble serves [rumble] method = "plugin:<id>".
func (h *Host) Rumble(id string, _ device.RumbleConfig) (driver.Rumble, error) {
	in, d, err := h.bound(id, apiplugin.ClassRumble)
	if err != nil {
		return nil, err
	}
	if d.Rumble == nil || d.Rumble.Min >= d.Rumble.Max {
		return nil, &device.UnavailableError{Reason: fmt.Sprintf("the %s plugin %v about rumble", id, errNoDescription)}
	}
	return rumble{remote{in}, *d.Rumble}, nil
}

type rumble struct {
	remote
	r apiplugin.RumbleRange
}

func (r rumble) Range() (lo, hi int, err error) { return r.r.Min, r.r.Max, nil }

func (r rumble) Get() (int, error) {
	var v apiplugin.Value
	err := r.do(apiplugin.OpRumbleGet, nil, &v)
	return v.Value, err
}

func (r rumble) Set(v int) error {
	if v < r.r.Min || v > r.r.Max {
		return fmt.Errorf("rumble strength %d outside %d..%d", v, r.r.Min, r.r.Max)
	}
	return r.do(apiplugin.OpRumbleSet, apiplugin.Value{Value: v}, nil)
}

// Telemetry serves [telemetry] method = "plugin:<id>": the sources are the
// plugin's, the history length the device file's.
func (h *Host) Telemetry(id string, c device.TelemetryConfig) (driver.Telemetry, error) {
	in, d, err := h.bound(id, apiplugin.ClassTelemetry)
	if err != nil {
		return nil, err
	}
	info := c.Info()
	if d.Telemetry != nil {
		t := d.Telemetry
		info.PowerDraw, info.GPU, info.CPUStats, info.NPU, info.Net, info.Fans =
			t.PowerDraw, t.GPU, t.CPUStats, t.NPU, t.Net, t.Fans
		info.ClockMaxMHz, info.TempLimitC = t.ClockMaxMHz, t.TempLimitC
	}
	return telemetry{remote{in}, info}, nil
}

type telemetry struct {
	remote
	info driver.TelemetryInfo
}

func (t telemetry) Info() driver.TelemetryInfo { return t.info }

func (t telemetry) Sample() (driver.Sample, error) {
	var s apiplugin.Sample
	if err := t.do(apiplugin.OpTelemetrySample, nil, &s); err != nil {
		return driver.Sample{}, err
	}
	return declaredOnly(sample(s), t.info), nil
}

// Buttons serves one [[buttons]] block with method = "plugin:<id>": presses
// of that button's id.
func (h *Host) Buttons(id string, c device.ButtonConfig) (driver.Buttons, error) {
	in, d, err := h.bound(id, apiplugin.ClassButtons)
	if err != nil {
		return nil, err
	}
	found := false
	for _, b := range d.Buttons {
		found = found || b == c.ID
	}
	if !found {
		return nil, &device.UnavailableError{Reason: fmt.Sprintf("the %s plugin does not press %s", id, c.Label)}
	}
	return button{remote{in}, c.ID}, nil
}

type button struct {
	remote
	id string
}

// Watch delivers the button's presses until ctx is done. A restarted plugin
// keeps delivering: the watch is the instance's, not one process's.
func (b button) Watch(ctx context.Context, ch chan<- driver.ButtonEvent) error {
	stop := b.in.watch(b.id, ch)
	defer stop()
	<-ctx.Done()
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	return ctx.Err()
}
