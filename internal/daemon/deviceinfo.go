package daemon

// deviceinfo.go — the device-get capability document, and the generic
// feature/feature-get commands over the device's firmware toggles.
//
// deviceInfoFor is a pure projection of the assembled device's constructor
// data — shapes, envelopes, zone/toggle/name lists — so it touches no hardware
// and its answer is static for the daemon's lifetime. That is also what makes
// it fully testable against the real Z13 assembly: nothing here can write the
// developer's machine.

import (
	"fmt"
	"log/slog"
	"slices"
	"strconv"

	"github.com/dahui/voltaire/api/v2"
	"github.com/dahui/voltaire/v2/internal/device"
	"github.com/dahui/voltaire/v2/internal/driver"
)

func (d *Daemon) handleDeviceGet() response {
	return response{OK: true, Device: deviceInfoForEnv(d.hw, d.env())}
}

// deviceInfoFor builds the capability/limits document clients render their
// controls from. Capability discovery is by absence: a nil driver produces an
// omitted section, never an error. The floor curve is copied so the wire
// document cannot alias the envelope's own slice.
func deviceInfoFor(hw *device.Device) *api.DeviceInfo {
	if hw == nil || hw.Power == nil {
		return deviceInfoForEnv(hw, driver.PowerEnvelope{})
	}
	return deviceInfoForEnv(hw, hw.Power.Envelope())
}

// deviceInfoForEnv is deviceInfoFor with the power envelope supplied, which is
// how the daemon serves it: through d.env(), so a request while the EC is not
// answering does not read the kernel's bounds.
func deviceInfoForEnv(hw *device.Device, env driver.PowerEnvelope) *api.DeviceInfo {
	if hw == nil {
		return &api.DeviceInfo{}
	}
	info := &api.DeviceInfo{ID: hw.ID, Model: hw.Model, Name: hw.Name, Quickbar: slices.Clone(hw.Quickbar),
		Source: hw.Source, Overrides: slices.Clone(hw.Overrides)}
	for _, u := range hw.Unavailable {
		info.Unavailable = append(info.Unavailable, api.UnavailableInfo{Capability: u.Capability, Reason: u.Reason})
	}
	if hw.Fans != nil {
		s := hw.Fans.Shape()
		info.Fans = &api.FanInfo{Points: s.Points, TempMin: s.TempMin, TempMax: s.TempMax, PWMMax: s.PWMMax,
			Labels: slices.Clone(s.Labels), RPMMax: s.RPMMax}
		// Copied, not aliased, for the same reason as the floor curve below:
		// each preset owns a points slice, so a per-preset copy is what a deep
		// copy means here — a new outer slice alone still shares every curve.
		for _, p := range s.Presets {
			p.Curve = append([]api.FanCurvePoint(nil), p.Curve...)
			info.Fans.Presets = append(info.Fans.Presets, p)
		}
	}
	if hw.Power != nil {
		info.Power = &api.PowerInfo{
			TDPMin:       env.TDPMin,
			TDPMaxSafe:   env.TDPMaxSafe,
			TDPMaxForced: env.TDPMaxForced,
			FloorCurve:   append([]api.FanCurvePoint(nil), env.FloorCurve...),
			Interface:    env.Interface,
			Slider:       hw.PowerSlider,
		}
		// The burst limits' own ranges, when the driver reports them (asus-armoury
		// does): a client bounding all three sliders by PL1's range offers values
		// the daemon then raises (PL3 below 45 W) or refuses (PL2 above 80 W).
		if !env.PL2.IsZero() {
			info.Power.PL2 = &api.PowerRange{Min: env.PL2.Min, Max: env.PL2.Max}
		}
		if !env.PL3.IsZero() {
			info.Power.PL3 = &api.PowerRange{Min: env.PL3.Min, Max: env.PL3.Max}
		}
		// Which limits a user may set, and their words — the power driver's
		// answer (kernel presence, device data, its own wording). Empty from a
		// driver that says nothing; a client then offers its built-in three.
		for _, l := range env.Limits {
			info.Power.Limits = append(info.Power.Limits, api.PowerLimit{ID: l.ID, Label: l.Label, Description: l.Description})
		}
		// Copied for the same reason as the floor curve: the wire document must
		// not alias the envelope's own map, or a client that mutated what it was
		// given would be editing the device definition every later caller reads.
		if len(env.StockProfilePPT) > 0 {
			ppt := make(map[string]api.TDPState, len(env.StockProfilePPT))
			for name, t := range env.StockProfilePPT {
				ppt[name] = t
			}
			info.Power.StockProfilePPT = ppt
		}
	}
	if hw.Profiles != nil {
		names := hw.Profiles.Names()
		entries := make([]api.ProfileEntry, len(names))
		for i, n := range names {
			entries[i] = api.ProfileEntry{Name: n, Label: hw.Profiles.Label(n)}
		}
		info.Profiles = &api.ProfileInfo{Names: names, Default: hw.Profiles.Default(), Entries: entries, Pin: hw.ProfilePin}
	}
	if hw.Lighting != nil {
		c := hw.Lighting.Caps()
		info.Lighting = &api.LightingInfo{Zones: hw.Lighting.Zones(), Speeds: c.Speeds, BrightnessMax: c.BrightnessMax}
		// Only a full set of names is served: a client indexes them by level,
		// and a short list would name the wrong level or none.
		if len(c.BrightnessNames) == c.BrightnessMax+1 {
			info.Lighting.BrightnessNames = slices.Clone(c.BrightnessNames)
		}
		for _, z := range c.Zones {
			info.Lighting.Labels = append(info.Lighting.Labels, z.Label)
		}
		for _, m := range c.Modes {
			info.Lighting.Modes = append(info.Lighting.Modes, api.LightingMode{
				Name: m.Name, Label: m.Label, Color: m.Color, Color2: m.Color2, Speed: m.Speed})
		}
	}
	if hw.Toggles != nil {
		for _, t := range hw.Toggles.List() {
			// A driver written before plugins existed leaves Source empty;
			// substituting here rather than in every driver keeps the wire
			// contract "always populated" true no matter which driver answered.
			source := t.Source
			if source == "" {
				source = api.ToggleSourceCore
			}
			info.Toggles = append(info.Toggles, api.ToggleInfo{
				ID: t.ID, Label: t.Label, Description: t.Description,
				Kind: string(t.Kind), Source: source, Values: t.Values,
			})
		}
	}
	if hw.CPUBoost != nil {
		info.CPU = &api.CPUInfo{Boost: true}
	}
	// Offered only while the controller is there to answer: the range is the
	// kernel's, and without it there is nothing to bound a control by.
	if hw.Rumble != nil {
		if lo, hi, err := hw.Rumble.Range(); err == nil {
			info.Rumble = &api.RumbleInfo{Min: lo, Max: hi}
		}
	}
	if hw.Undervolt != nil {
		lo, hi := hw.Undervolt.Range()
		info.Undervolt = &api.UndervoltInfo{Min: lo, Max: hi}
		if d, ok := hw.Undervolt.(driver.UndervoltDescriber); ok {
			t := d.Text()
			info.Undervolt.Label, info.Undervolt.ShortLabel = t.Label, t.ShortLabel
			info.Undervolt.Unit, info.Undervolt.Description = t.Unit, t.Description
		}
	}
	if hw.Battery != nil {
		caps := hw.Battery.Caps()
		info.Battery = &api.BatteryInfo{
			ChargeLimit:    caps.ChargeLimit,
			ChargeLimitMin: caps.ChargeLimitMin,
			ChargeLimitMax: caps.ChargeLimitMax,
			Health:         caps.Health,
		}
	}
	if hw.Telemetry != nil {
		t := hw.Telemetry.Info()
		info.Telemetry = &api.TelemetryInfo{
			PowerDraw:      t.PowerDraw,
			GPU:            t.GPU,
			CPUStats:       t.CPUStats,
			NPU:            t.NPU,
			Net:            t.Net,
			Fans:           t.Fans,
			HistorySeconds: t.HistorySeconds,
			ClockMaxMHz:    t.ClockMaxMHz,
			TempLimitC:     t.TempLimitC,
		}
	}
	info.Buttons = hw.Buttons != nil
	if info.Buttons {
		info.ButtonLabel = hw.ButtonLabel
		for _, b := range hw.ButtonList {
			info.HardwareButtons = append(info.HardwareButtons,
				api.ButtonInfo{ID: b.ID, Label: b.Label, Default: b.ID == hw.DefaultButton})
		}
	}
	return info
}

// tdpLimitsFrom projects the power envelope onto get-state's tdp_limits, the
// field z13ctl 1.4 clients read. It is the same envelope device-get's power
// section comes from, so the two cannot disagree about a range.
//
// nil when the envelope names no PPT interface: z13ctl reports nothing when it
// finds none, and a backend-less range would be device data presented as what
// the kernel accepts. A burst range the driver did not report falls back to
// PL1's, which is what api.PowerInfo documents absence as meaning — and what
// asus-nb-wmi, with no per-limit bounds, genuinely accepts.
func tdpLimitsFrom(env driver.PowerEnvelope) *api.TDPLimits {
	if env.Interface == "" {
		return nil
	}
	pl1 := api.TDPRange{Min: env.TDPMin, Max: env.TDPMaxForced}
	burst := func(r driver.PowerRange) api.TDPRange {
		if r.IsZero() {
			return pl1
		}
		return api.TDPRange{Min: r.Min, Max: r.Max}
	}
	return &api.TDPLimits{
		Backend: env.Interface,
		PL1:     pl1,
		PL2:     burst(env.PL2),
		PL3:     burst(env.PL3),
		SafeMax: env.TDPMaxSafe,
	}
}

// readFeatures reads the current value of every firmware toggle the device
// declares, keyed by id. It is what lets a client render toggle rows from the
// device document without a socket round trip per toggle per refresh.
//
// A toggle whose value cannot be read is left out of the map rather than
// recorded as zero, because zero is "off" — a claim about the hardware, and the
// wrong one to make about an attribute that could not be read at all. Callers
// that want the old always-a-number behaviour index the map and take Go's zero
// value, which is exactly what the named BootSound/PanelOverdrive fields do.
//
// Returns nil for a device with no toggles, which omitempty drops from the wire.
func (d *Daemon) readFeatures() map[string]int {
	if d.hw.Toggles == nil {
		return nil
	}
	specs := d.hw.Toggles.List()
	if len(specs) == 0 {
		return nil
	}
	out := make(map[string]int, len(specs))
	for _, t := range specs {
		if v, err := d.hw.Toggles.Get(t.ID); err == nil {
			out[t.ID] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// readPendingReboot reports whether a firmware setting is waiting on a restart,
// or nil when this device cannot say.
//
// Nil covers three cases that a client must treat alike: no toggles at all, a
// Toggles driver that does not implement driver.RebootPending, and a read that
// failed. None of them is evidence that nothing is pending.
func (d *Daemon) readPendingReboot() *bool {
	if d.hw.Toggles == nil {
		return nil
	}
	rp, ok := d.hw.Toggles.(driver.RebootPending)
	if !ok {
		return nil
	}
	pending, err := rp.PendingReboot()
	if err != nil {
		return nil
	}
	return &pending
}

// featureSpec resolves a request's toggle ID against the device's declared
// set, returning the spec or the rejection response. Resolving against List
// rather than passing the ID straight to Get/Set is what turns the driver's
// generic ErrUnsupported into a message that names the unknown feature.
func (d *Daemon) featureSpec(id string) (spec driver.ToggleSpec, rejection response) {
	if d.hw.Toggles == nil {
		return driver.ToggleSpec{}, response{OK: false, Error: "feature: no firmware toggles on this device"}
	}
	if id == "" {
		return driver.ToggleSpec{}, response{OK: false, Error: "feature: missing id"}
	}
	for _, t := range d.hw.Toggles.List() {
		if t.ID == id {
			return t, response{}
		}
	}
	return driver.ToggleSpec{}, response{OK: false, Error: fmt.Sprintf("feature: unknown feature %q on this device", id)}
}

// handleFeatureGet reads a firmware toggle by wire ID. Like every *-get it
// reads hardware directly — ground truth over cache, since another process may
// have changed the setting.
func (d *Daemon) handleFeatureGet(req request) response {
	spec, rej := d.featureSpec(req.ID)
	if spec.ID == "" {
		return rej
	}
	v, err := d.hw.Toggles.Get(spec.ID)
	if err != nil {
		return response{OK: false, Error: "feature " + spec.ID + ": " + err.Error()}
	}
	return response{OK: true, Value: strconv.Itoa(v)}
}

// handleFeature sets a firmware toggle by wire ID, validating the value
// against the toggle's declared kind. Firmware toggles live in the BIOS, not
// daemon state, so like the bootsound/paneloverdrive commands this neither
// persists nor broadcasts anything.
func (d *Daemon) handleFeature(req request) response {
	spec, rej := d.featureSpec(req.ID)
	if spec.ID == "" {
		return rej
	}
	value, err := strconv.Atoi(req.Set)
	if err != nil {
		return response{OK: false, Error: fmt.Sprintf("feature %s: value %q must be an integer", spec.ID, req.Set)}
	}
	if !spec.Accepts(value) {
		return response{OK: false, Error: fmt.Sprintf("feature %s: value must be %s", spec.ID, spec.ValuesText())}
	}
	if err := d.writeToggle(spec.ID, value); err != nil {
		return response{OK: false, Error: "feature " + spec.ID + ": " + err.Error()}
	}
	return response{OK: true}
}

// writeToggle is the one firmware-toggle write all three commands (feature,
// bootsound, paneloverdrive) go through, so each takes hwMu — a toggle write
// is a WMI call into the EC, which must not land inside the reconcile
// watcher's or a resume's sequence — and each notifies (notifyToggleChanged).
func (d *Daemon) writeToggle(id string, value int) error {
	d.hwMu.Lock()
	defer d.hwMu.Unlock()
	if err := d.hw.Toggles.Set(id, value); err != nil {
		return err
	}
	slog.Info("toggle", "id", id, "set", value)
	d.notifyToggleChanged(id, value)
	return nil
}

// notifyToggleChanged records a firmware toggle's new value and tells every
// subscriber the state moved.
//
// The notify is the load-bearing half. Toggle values reach clients through
// get-state — State.Features, plus the two named fields older clients read —
// so a client that re-reads sees truth; what it had no way to learn was that
// there was anything to re-read. Without this, a toggle changed by any other
// client leaves every open UI showing the old position until something else
// happens to refresh it, which is exactly the stale-value failure saveAndNotify
// exists to prevent. It became visible when the full window grew a settings
// page rendering these rows from State.Features: handlePanelOverdrive notified
// and its two siblings did not, so the same switch updated live or did not
// depending on which command wrote it.
//
// The state write is a projection, not persistence: these are BIOS settings the
// firmware owns, and readFeatures re-reads them from hardware on every
// get-state. It is kept because the two named fields are the vocabulary pre-2.0
// clients know, and leaving them behind after a write makes the saved state
// disagree with the machine for anyone reading the file directly.
func (d *Daemon) notifyToggleChanged(id string, value int) {
	d.mu.Lock()
	switch id {
	case "boot_sound":
		d.state.BootSound = value
	case "panel_overdrive":
		d.state.PanelOverdrive = value
	}
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
}
