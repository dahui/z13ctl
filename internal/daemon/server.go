package daemon

// server.go — incoming socket connection handler and command dispatch.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/aura"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/safety"
)

// request and response are the wire protocol's messages (api.Request and
// api.Response): one definition for the client and the daemon.
type (
	request  = api.Request
	response = api.Response
)

// requestReadTimeout bounds how long a connection may stay open without
// sending its request line. Declared as a var so tests can shorten it.
var requestReadTimeout = 30 * time.Second

// handleConn reads one JSON request, dispatches it, and writes one JSON response.
// For "subscribe" requests the connection is kept open for event streaming.
func (d *Daemon) handleConn(conn net.Conn) {
	// Bound how long a connection may sit without sending its request line.
	// handleConn runs in its own goroutine per connection with no cap, so a
	// client that connects and stays silent would otherwise pin a goroutine
	// (and, for a subscribe, a file descriptor) for the daemon's lifetime.
	_ = conn.SetReadDeadline(time.Now().Add(requestReadTimeout))

	scanner := bufio.NewScanner(conn)
	if !scanner.Scan() {
		_ = conn.Close()
		return
	}

	var req request
	if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
		writeResponse(conn, response{OK: false, Error: "invalid JSON: " + err.Error()})
		_ = conn.Close()
		return
	}

	if req.Cmd == api.CmdSubscribe {
		// Acknowledge and keep the connection open for event streaming. Clear
		// the deadline first: a subscription is idle by design between button
		// presses, and the daemon only ever writes on it from here on.
		_ = conn.SetReadDeadline(time.Time{})
		writeResponse(conn, response{OK: true})
		d.addSubscriber(conn, req.Events)
		return
	}

	if req.Cmd == api.CmdGamepadIntercept {
		// Kept open like a subscription: the intercept lasts as long as the
		// connection (intercept.go).
		_ = conn.SetReadDeadline(time.Time{})
		d.serveIntercept(conn)
		return
	}

	// The command is handled synchronously below; clear the read deadline so it
	// cannot expire mid-write on a slow hardware operation.
	_ = conn.SetReadDeadline(time.Time{})

	resp := d.dispatch(req)
	if !resp.OK {
		slog.Warn("command failed", "cmd", req.Cmd, "err", resp.Error)
	}
	writeResponse(conn, resp)
	_ = conn.Close()
}

// errECWedged is what a guarded command gets while the EC is not answering.
const errECWedged = api.ECWedgedMessage

// command is one entry of the daemon's command table.
type command struct {
	handle func(d *Daemon, req request) response
	// ec says the command reaches the embedded controller through asus-wmi or
	// asus-armoury, and so is refused while d.ecWedged is set. Writes are the
	// obvious half. The firmware toggles' gets are here because their
	// attributes are not driver caches: each read is a live WMI call, and into
	// a stalled EC a read holds the ACPI global mutex exactly as a write does;
	// tdp-get likewise (each asus-armoury read evaluates _PSR). Lighting is
	// hidraw, the profile CRUD commands touch only state, cpuboost is cpufreq,
	// rumble is the controller's HID driver, telemetry-history is the in-memory
	// ring, and undervolt is the SMU rather than the EC. get-state and
	// autoswitch-get decide per read inside the handler. Every entry states it,
	// so a new command cannot be added without deciding.
	ec bool
}

// noReq adapts a handler that takes no request.
func noReq(h func(*Daemon) response) func(*Daemon, request) response {
	return func(d *Daemon, _ request) response { return h(d) }
}

// commands is every command the daemon answers, keyed by its wire name.
// subscribe and gamepad-intercept are not here: handleConn keeps those
// connections open itself.
var commands = map[string]command{
	api.CmdApply:             {(*Daemon).handleApply, false},
	api.CmdOff:               {(*Daemon).handleOff, false},
	api.CmdBrightness:        {(*Daemon).handleBrightness, false},
	api.CmdProfile:           {(*Daemon).handleProfile, true},
	api.CmdProfileGet:        {noReq((*Daemon).handleProfileGet), false},
	api.CmdProfileCreate:     {(*Daemon).handleProfileCreate, false},
	api.CmdProfileSave:       {(*Daemon).handleProfileSave, false},
	api.CmdProfileDelete:     {(*Daemon).handleProfileDelete, false},
	api.CmdProfileList:       {noReq((*Daemon).handleProfileList), false},
	api.CmdAutoswitch:        {(*Daemon).handleAutoswitch, false},
	api.CmdAutoswitchGet:     {noReq((*Daemon).handleAutoswitchGet), false},
	api.CmdBatteryLimit:      {(*Daemon).handleBatteryLimit, true},
	api.CmdBatteryLimitGet:   {noReq((*Daemon).handleBatteryLimitGet), false},
	api.CmdChargeOnce:        {(*Daemon).handleChargeOnce, true},
	api.CmdDeviceGet:         {noReq((*Daemon).handleDeviceGet), false},
	api.CmdTelemetryHistory:  {(*Daemon).handleTelemetryHistory, false},
	api.CmdPluginStatus:      {noReq((*Daemon).handlePluginStatus), false},
	api.CmdReload:            {noReq((*Daemon).handleReload), false},
	api.CmdFeature:           {(*Daemon).handleFeature, true},
	api.CmdFeatureGet:        {(*Daemon).handleFeatureGet, true},
	api.CmdFeatureReset:      {(*Daemon).handleFeatureReset, true},
	api.CmdBootSound:         {(*Daemon).handleBootSound, true},
	api.CmdBootSoundGet:      {noReq((*Daemon).handleBootSoundGet), true},
	api.CmdButtonSet:         {(*Daemon).handleButtonSet, false},
	api.CmdCPUBoost:          {(*Daemon).handleCPUBoost, false},
	api.CmdCPUBoostGet:       {noReq((*Daemon).handleCPUBoostGet), false},
	api.CmdRumble:            {(*Daemon).handleRumble, false},
	api.CmdRumbleGet:         {noReq((*Daemon).handleRumbleGet), false},
	api.CmdPanelOverdrive:    {(*Daemon).handlePanelOverdrive, true},
	api.CmdPanelOverdriveGet: {noReq((*Daemon).handlePanelOverdriveGet), true},
	api.CmdFanCurve:          {(*Daemon).handleFanCurve, true},
	api.CmdFanCurveGet:       {noReq((*Daemon).handleFanCurveGet), false},
	api.CmdFanCurveReset:     {(*Daemon).handleFanCurveReset, true},
	api.CmdTDP:               {(*Daemon).handleTDP, true},
	api.CmdTDPGet:            {noReq((*Daemon).handleTDPGet), true},
	api.CmdTDPReset:          {(*Daemon).handleTDPReset, true},
	api.CmdTuningReset:       {(*Daemon).handleTuningReset, true},
	api.CmdUndervolt:         {(*Daemon).handleUndervolt, false},
	api.CmdUndervoltGet:      {noReq((*Daemon).handleUndervoltGet), false},
	api.CmdUndervoltReset:    {(*Daemon).handleUndervoltReset, false},
	api.CmdGetState:          {noReq((*Daemon).handleGetState), false},
}

func (d *Daemon) dispatch(req request) response {
	c, ok := commands[req.Cmd]
	if !ok {
		return response{OK: false, Error: "unknown command: " + req.Cmd}
	}
	// A user command into a stalled EC hard-locks the machine just as surely as
	// a watcher's does, and nobody asking for a TDP change wants that instead.
	// Refused up front, before any handler runs, so a click in the GUI during the
	// wedge costs an error message rather than a power-button reset.
	if c.ec {
		d.mu.Lock()
		wedged := d.ecWedged
		d.mu.Unlock()
		if wedged {
			return response{OK: false, Error: errECWedged}
		}
	}
	return c.handle(d, req)
}

// handleGetState answers get-state: daemon state, with the legacy projection,
// overlaid by live readings of everything a client displays. It is polled at
// 1 Hz by the GUI, so every read here is weighed against the EC wedge.
func (d *Daemon) handleGetState() response {
	d.mu.Lock()
	// The legacy FanCurve/TDP/Undervolt fields are projected here from the
	// active custom profile so clients written before named profiles existed
	// still see the settings that are in force. Two of the three are then
	// overwritten with live sysfs readings below.
	s := withLegacyProjection(cloneState(d.state))
	wedged := d.ecWedged
	d.mu.Unlock()
	// While the EC is not answering, skip the reads that are live ACPI/WMI
	// calls rather than driver caches — the battery and AC status, the
	// firmware toggles (asus-armoury), and the telemetry sample and fan RPM
	// (asus-wmi). A GUI polls this, so it would otherwise be the first thing to
	// walk into the stalled EC. Those fields keep the values in daemon state;
	// the reads left live below are cached or not the EC at all.
	var bat driver.BatteryStatus
	batOK := false
	if !wedged {
		bat, batOK = d.batteryStatus()
	}
	if batOK {
		if bat.ACKnown {
			s.OnAC = bat.OnAC
			// SourceKnown is what lets a client distinguish "on battery"
			// from "no Mains supply exists here" (a VM, a desktop): OnAC is
			// false in both. Left false, a client must claim nothing about
			// power.
			s.SourceKnown = true
		}
		// Zero unless the device declares battery.health, which is what
		// DeviceInfo.Battery.Health tells a client to expect.
		s.BatteryHealth = bat.HealthPercent
		// The level and what the pack is doing. Both were read here and
		// discarded, which left BatteryPowerW travelling with nothing that
		// makes it legible: a pack resting above its charge threshold
		// reports a correct 0 W that reads as a broken sensor.
		s.BatteryLevel = bat.Capacity
		s.BatteryState = string(bat.State)
		s.Charger = string(bat.Charger)
		// The pair a client divides the flow into for a time estimate;
		// zero when the pack reports neither energy form.
		s.BatteryEnergyWh = bat.EnergyWh
		s.BatteryEnergyFullWh = bat.EnergyFullWh
	}
	// A saved charge limit is reported only where the device can hold one:
	// the state may carry it from another device file (or a z13ctl
	// migration), and a client would show a limit nothing enforces. It stays
	// saved, for when the device data offers the limit again.
	if d.hw.Battery == nil || !d.hw.Battery.Caps().ChargeLimit {
		s.Battery = 0
	}
	// Populate firmware toggles from hardware (not cached in daemon state).
	// Read once, generically, over whatever the device declares — a device
	// with a different set of toggles is described by Features, while the
	// two named fields are the fixed vocabulary older clients know and are
	// filled from the same reads. A failed read reports zero in the named
	// fields, as it always has, but is *absent* from Features: zero there
	// would be a claim the toggle is off.
	if !wedged {
		s.BootSound, s.PanelOverdrive = 0, 0
		s.Features = d.readFeatures()
		s.BootSound = s.Features["boot_sound"]
		s.PanelOverdrive = s.Features["panel_overdrive"]
	}
	// Left nil when the device's firmware interface has no such flag or the
	// read fails — a client renders that as unknown, never as "nothing
	// pending", which would be a claim about the firmware.
	s.PendingReboot = d.readPendingReboot()
	// Boost from the kernel rather than from the state we just cloned:
	// cpufreq's switch is writable by anything with the grant and resets
	// across a reboot, so cached state is an instruction and not a reading.
	// Left nil when the read fails, which a client renders as unknown —
	// false would say the CPU is not boosting.
	s.CPUBoost = d.readCPUBoost()
	// The controller's vibration strength, live, on the same terms.
	s.Rumble = d.readRumble()
	// The button that opens voltaire, resolved, so a client never applies
	// the device default itself. Absent with no buttons to choose from.
	if len(d.hw.ButtonList) > 0 {
		choice := s.DrawerButton
		s.DrawerButton = api.DrawerButtonNone
		if id := d.resolveDrawerButton(choice); id != "" {
			s.DrawerButton = id
		}
	}
	// Populate fan curve from hardware for ground truth.
	s.FanCurve = d.readFanCurveHW()
	// Populate TDP: a firmware profile's stock row, a custom profile's
	// readback (displayTDP). Not while wedged: on asus-armoury each PPT read
	// evaluates the AC adapter's _PSR to pick the AC or battery table — a
	// live ACPI call, where asus-nb-wmi's ppt_* were caches. s.TDP keeps the
	// state projection.
	if !wedged && d.hw.Power != nil {
		switch tdp, err := d.displayTDP(); {
		case err == nil:
			s.TDP = &tdp
			if d.tdpIsCPUDefault() {
				s.TDPSource = api.TDPSourceCPUDefaults
			}
		case errors.Is(err, driver.ErrLimitsUnknown):
			// The firmware's own limits, which nothing reads: no number,
			// and a source that says so (a slider client keeps its control
			// usable rather than waiting for a value that never comes).
			s.TDP = nil
			s.TDPSource = api.TDPSourceFirmware
		}
		// The bounds the kernel accepts, for z13ctl 1.4 clients; device-get
		// carries the same ranges. Inside this gate for the same reason as
		// the read above — on armoury the bounds are _PSR calls too — and
		// through d.env(), whose cache keeps a 1 Hz poll from re-reading them.
		s.TDPLimits = tdpLimitsFrom(d.env())
	}
	// Whether undervolt is available, without probing: see uvAvailable.
	s.UndervoltAvailable = d.uvAvailable()
	// Populate live telemetry from hardware. A sample fails only when the
	// temperature is unreadable, so fall back to the fan controller for RPM
	// there — the two readings were always independent on the wire.
	sampled := false
	if !wedged && d.hw.Telemetry != nil {
		if sample, err := d.liveSample(); err == nil {
			sampled = true
			d.applyLiveTelemetry(&s, sample)
		}
	}
	if !wedged && !sampled && d.hw.Fans != nil {
		if rpms, err := d.hw.Fans.ReadRPM(); err == nil && len(rpms) > 0 {
			s.RPM = append([]int(nil), rpms...)
			s.FanRPM = rpms[0]
		}
	}
	return response{OK: true, State: &s}
}

// handleProfileGet reads the current performance profile from hardware.
// Reading hardware (not daemon state) ensures accurate values even if the
// profile was changed by another process.
func (d *Daemon) handleProfileGet() response {
	if d.hw.Profiles == nil {
		return response{OK: false, Error: "reading profile: no platform profile control on this device"}
	}
	p, err := d.hw.Profiles.Get()
	if err != nil {
		return response{OK: false, Error: "reading profile: " + err.Error()}
	}
	return response{OK: true, Value: p}
}

// handleBatteryLimitGet reads the current battery charge limit from hardware.
// It is refused wherever the set is (chargeLimitControl): a device whose
// battery has no charge limit, or one that yields it to Steam, has no limit
// of voltaire's to report.
func (d *Daemon) handleBatteryLimitGet() response {
	bat := d.chargeLimitControl()
	if bat == nil {
		return response{OK: false, Error: "reading battery limit: " + d.hw.Missing("charge-limit", "no battery charge control on this device")}
	}
	limit, err := bat.ChargeLimit()
	if err != nil {
		return response{OK: false, Error: "reading battery limit: " + err.Error()}
	}
	return response{OK: true, Value: strconv.Itoa(limit)}
}

// noLighting is the refusal when the device has no lighting capability: the
// reason it is unavailable when there is one (the Ally's rings while
// InputPlumber hides their node), else the protocol's established message.
func (d *Daemon) noLighting() string { return d.hw.Missing("lighting", "no HID device available") }

// lightingRequestError checks a lighting request's zone and brightness against
// the driver's capabilities. The driver checks them again; validating here keeps
// the wire protocol's field-specific errors, which its single return cannot
// distinguish, and refuses before d.mu is taken.
func (d *Daemon) lightingRequestError(req request) string {
	if d.hw.Lighting == nil {
		return d.noLighting()
	}
	c := d.hw.Lighting.Caps()
	if req.Device != "" && !strings.HasPrefix(req.Device, "/") && !c.HasZone(req.Device) {
		return fmt.Sprintf("device: %q is not a lighting zone (zones: %s)", req.Device, strings.Join(d.hw.Lighting.Zones(), ", "))
	}
	if req.Brightness < 0 || req.Brightness > c.BrightnessMax {
		return fmt.Sprintf("brightness %d out of range 0–%d", req.Brightness, c.BrightnessMax)
	}
	return ""
}

func (d *Daemon) handleApply(req request) response {
	if msg := d.lightingRequestError(req); msg != "" {
		return response{OK: false, Error: msg}
	}
	if e := d.hw.Lighting.Caps().CheckEffect(req.Mode, req.Speed); e != nil {
		return response{OK: false, Error: e.Error()}
	}
	if _, _, _, err := aura.ParseColor(req.Color); err != nil {
		return response{OK: false, Error: "color: " + err.Error()}
	}
	if _, _, _, err := aura.ParseColor(req.Color2); err != nil {
		return response{OK: false, Error: "color2: " + err.Error()}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.hw.Lighting == nil {
		return response{OK: false, Error: d.noLighting()}
	}
	ls := api.LightingState{
		Enabled:    true,
		Mode:       req.Mode,
		Color:      req.Color,
		Color2:     req.Color2,
		Speed:      req.Speed,
		Brightness: req.Brightness,
	}
	if err := d.hw.Lighting.Apply(req.Device, ls); err != nil {
		return response{OK: false, Error: err.Error()}
	}
	device := req.Device
	if device == "" {
		device = "all"
	}
	slog.Info("apply", "device", device, "mode", req.Mode, "color", req.Color, "brightness", req.Brightness)
	if req.Device == "" {
		// All-device apply: update canonical state and clear per-device overrides.
		d.state.Lighting = ls
		d.state.Devices = nil
	} else if !strings.HasPrefix(req.Device, "/") {
		// Named per-device apply (keyboard/lightbar): save as a per-device override.
		if d.state.Devices == nil {
			d.state.Devices = make(map[string]api.LightingState)
		}
		d.state.Devices[req.Device] = ls
	}
	// Raw /dev/hidrawN paths are transient; not persisted.
	if req.Device == "" || !strings.HasPrefix(req.Device, "/") {
		if err := saveState(cloneState(d.state)); err != nil {
			slog.Warn("failed to save state", "err", err)
		}
	}
	return response{OK: true}
}

func (d *Daemon) handleOff(req request) response {
	if msg := d.lightingRequestError(req); msg != "" {
		return response{OK: false, Error: msg}
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.hw.Lighting == nil {
		return response{OK: false, Error: d.noLighting()}
	}
	if err := d.hw.Lighting.Off(req.Device); err != nil {
		return response{OK: false, Error: err.Error()}
	}
	if req.Device != "" {
		slog.Info("off", "device", req.Device)
		if !strings.HasPrefix(req.Device, "/") {
			// Named per-device off: keep the zone's effect and flip Enabled,
			// as the all-device branch below does. Storing a bare
			// {Enabled: false} threw away mode, colours, speed and
			// brightness, so get-state served a zone with no effect (a client
			// re-enabling it at brightness 0 left the backlight dark while
			// reporting success) and `brightness --device` could only bring
			// the zone back on the all-device effect, never its own. A zone
			// with no entry of its own was showing the all-device state, so
			// that is what it keeps.
			if d.state.Devices == nil {
				d.state.Devices = make(map[string]api.LightingState)
			}
			ls, ok := d.state.Devices[req.Device]
			if !ok {
				ls = d.state.Lighting
			}
			ls = normalizeLightingState(ls, d.state.Lighting)
			ls.Enabled = false
			d.state.Devices[req.Device] = ls
			if err := saveState(cloneState(d.state)); err != nil {
				slog.Warn("failed to save state", "err", err)
			}
		}
	} else {
		slog.Info("off")
		d.state.Lighting.Enabled = false
		d.state.Devices = nil
		if err := saveState(cloneState(d.state)); err != nil {
			slog.Warn("failed to save state", "err", err)
		}
	}
	return response{OK: true}
}

func (d *Daemon) handleBrightness(req request) response {
	if msg := d.lightingRequestError(req); msg != "" {
		return response{OK: false, Error: msg}
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	if d.hw.Lighting == nil {
		return response{OK: false, Error: d.noLighting()}
	}
	on := req.Brightness > 0
	if err := d.hw.Lighting.SetBrightness(req.Device, req.Brightness); err != nil {
		return response{OK: false, Error: err.Error()}
	}
	logArgs := []any{"level", req.Brightness}
	if req.Device != "" {
		logArgs = append(logArgs, "device", req.Device)
	}
	slog.Info("brightness", logArgs...)
	if req.Device == "" {
		d.state.Lighting.Brightness = req.Brightness
		d.state.Lighting.Enabled = on
		if err := saveState(cloneState(d.state)); err != nil {
			slog.Warn("failed to save state", "err", err)
		}
	} else if !strings.HasPrefix(req.Device, "/") {
		// Named per-device brightness: update or create entry, preserving other fields.
		if d.state.Devices == nil {
			d.state.Devices = make(map[string]api.LightingState)
		}
		ls := d.state.Lighting // base: fall back to all-device state
		if existing, ok := d.state.Devices[req.Device]; ok {
			// Normalise: a zone turned off earlier is stored as
			// {Enabled: false} with no mode or colour, and reusing it verbatim
			// would persist an enabled state that cannot be re-applied.
			ls = normalizeLightingState(existing, d.state.Lighting)
		}
		ls.Brightness = req.Brightness
		ls.Enabled = on
		d.state.Devices[req.Device] = ls
		if err := saveState(cloneState(d.state)); err != nil {
			slog.Warn("failed to save state", "err", err)
		}
	}
	return response{OK: true}
}

// restoreStockPPT writes a stock profile's stock row to hardware and nothing
// else. The row is looser than the firmware's own limits, so it must not be how
// a stock profile is entered — device.HandBackToFirmware is, ending on the fan
// release that re-applies the firmware's limits. This is for the one place that
// may not release the fans (Run(), with a curve in force it does not own).
// Failures are logged and swallowed.
func (d *Daemon) restoreStockPPT(profile string) {
	// A profile with no row is a deliberate silent no-op here, as it was before
	// restoreStockPPTErr existed. applyCustomHW calls this with d.profileHW(),
	// which is "" whenever platform_profile cannot be read, so warning on the
	// missing row logged a failure on every curveless-profile apply, resume and
	// daemon start on a machine that had never run `setup`. Only
	// lowerLimitForRelease needs the miss to be an error.
	if _, ok := d.env().StockProfilePPT[profile]; !ok {
		return
	}
	if err := d.restoreStockPPTErr(profile); err != nil {
		slog.Warn("failed to restore stock PPT values", "profile", profile, "err", err)
	}
}

// restoreStockPPTErr is restoreStockPPT reporting failure, for the one caller
// that must not continue without it: releaseVolatileState decides whether
// releasing the fans is safe from "did the limits actually come down".
//
// A profile with no row in the envelope's stock table is an error here, not
// the silent no-op restoreStockPPT can afford. "There was nothing to write"
// and "the limits are now at a level the fans need no floor for" are different
// answers, and only the second one makes a release safe.
func (d *Daemon) restoreStockPPTErr(profile string) error {
	if d.hw.Power == nil {
		return fmt.Errorf("%s", d.hw.Missing("power", noPowerControl))
	}
	if err := d.hw.Power.RestoreStock(profile); err != nil {
		return err
	}
	stock := d.env().StockProfilePPT[profile]
	slog.Info("restored stock PPT", "profile", profile, "pl1", stock.PL1SPL, "pl2", stock.PL2SPPT)
	return nil
}

func (d *Daemon) handleBatteryLimit(req request) response {
	if d.chargeLimitControl() == nil {
		return response{OK: false, Error: "batterylimit: " + d.hw.Missing("charge-limit", "no battery charge control on this device")}
	}
	caps := d.hw.Battery.Caps()
	limit, err := strconv.Atoi(req.Set)
	if err != nil || limit < caps.ChargeLimitMin || limit > caps.ChargeLimitMax {
		return response{OK: false, Error: fmt.Sprintf("battery limit must be an integer %d–%d",
			caps.ChargeLimitMin, caps.ChargeLimitMax)}
	}
	d.hwMu.Lock()
	defer d.hwMu.Unlock()
	if err := d.hw.Battery.SetChargeLimit(limit); err != nil {
		return response{OK: false, Error: "batterylimit: " + err.Error()}
	}
	slog.Info("batterylimit", "set", limit)
	d.mu.Lock()
	if d.state.ChargeOnce {
		// A limit set by hand ends a one-time charge, as G-Helper's slider
		// does: the user has just said what the limit is.
		slog.Info("charge once: cancelled by a new limit", "limit", limit)
	}
	d.state.Battery = limit
	d.state.ChargeOnce = false
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

func (d *Daemon) handleBootSoundGet() response {
	if d.hw.Toggles == nil {
		return response{OK: false, Error: "reading boot sound: no firmware toggles on this device"}
	}
	v, err := d.hw.Toggles.Get("boot_sound")
	if err != nil {
		return response{OK: false, Error: "reading boot sound: " + err.Error()}
	}
	return response{OK: true, Value: strconv.Itoa(v)}
}

func (d *Daemon) handleBootSound(req request) response {
	if d.hw.Toggles == nil {
		return response{OK: false, Error: "bootsound: no firmware toggles on this device"}
	}
	// The legal values are the firmware's (ToggleSpec.Accepts), as for the
	// generic feature command; the wording stays this command's own.
	spec, rej := d.featureSpec("boot_sound")
	if spec.ID == "" {
		return rej
	}
	value, err := strconv.Atoi(req.Set)
	if err != nil || !spec.Accepts(value) {
		return response{OK: false, Error: "boot sound must be " + spec.ValuesText()}
	}
	if err := d.writeToggle("boot_sound", value); err != nil {
		return response{OK: false, Error: "bootsound: " + err.Error()}
	}
	return response{OK: true}
}

func (d *Daemon) handlePanelOverdriveGet() response {
	if d.hw.Toggles == nil {
		return response{OK: false, Error: "reading panel overdrive: no firmware toggles on this device"}
	}
	v, err := d.hw.Toggles.Get("panel_overdrive")
	if err != nil {
		return response{OK: false, Error: "reading panel overdrive: " + err.Error()}
	}
	return response{OK: true, Value: strconv.Itoa(v)}
}

func (d *Daemon) handlePanelOverdrive(req request) response {
	if d.hw.Toggles == nil {
		return response{OK: false, Error: "paneloverdrive: no firmware toggles on this device"}
	}
	// The legal values are the firmware's (ToggleSpec.Accepts), as for the
	// generic feature command; the wording stays this command's own.
	spec, rej := d.featureSpec("panel_overdrive")
	if spec.ID == "" {
		return rej
	}
	value, err := strconv.Atoi(req.Set)
	if err != nil || !spec.Accepts(value) {
		return response{OK: false, Error: "panel overdrive must be " + spec.ValuesText()}
	}
	if err := d.writeToggle("panel_overdrive", value); err != nil {
		return response{OK: false, Error: "paneloverdrive: " + err.Error()}
	}
	return response{OK: true}
}

// readCPUBoost reports the live boost state, or nil when the device has no
// boost control or the read failed. Deliberately not under hwMu, on the same
// grounds every *-get handler avoids it: blocking a dashboard read behind a
// fan write sequence is the regression, not the protection.
func (d *Daemon) readCPUBoost() *bool {
	if d.hw.CPUBoost == nil {
		return nil
	}
	on, err := d.hw.CPUBoost.Get()
	if err != nil {
		slog.Debug("cpu boost read failed", "err", err)
		return nil
	}
	return &on
}

// handleCPUBoostGet reads the boost state from the kernel, not from cached
// state — the same ground-truth rule every other *-get handler follows, and it
// matters more here than most: cpufreq's switch is writable by anything with
// the grant, and it resets itself across a reboot.
func (d *Daemon) handleCPUBoostGet() response {
	if d.hw.CPUBoost == nil {
		return response{OK: false, Error: "reading cpu boost: not supported on this device"}
	}
	on, err := d.hw.CPUBoost.Get()
	if err != nil {
		return response{OK: false, Error: "reading cpu boost: " + err.Error()}
	}
	return response{OK: true, Value: boolValue(on)}
}

// handleCPUBoost turns boost clocks on or off and records the choice.
//
// The state write is not a cache of the hardware — it is the *instruction* the
// daemon replays at startup, because cpufreq comes back boosting on every boot
// and a preference nobody restores is one the user has to set again every day.
// That is the same contract fan curves, PPT limits and the Curve Optimizer
// have, and it is why this is not a firmware toggle.
func (d *Daemon) handleCPUBoost(req request) response {
	value, err := strconv.Atoi(strings.TrimSpace(req.Set))
	if err != nil || (value != 0 && value != 1) {
		return response{OK: false, Error: "cpu boost must be 0 or 1"}
	}
	if d.hw.CPUBoost == nil {
		return response{OK: false, Error: "cpuboost: not supported on this device"}
	}
	d.hwMu.Lock()
	defer d.hwMu.Unlock()
	on := value == 1
	if err := d.hw.CPUBoost.Set(on); err != nil {
		return response{OK: false, Error: "cpuboost: " + err.Error()}
	}
	slog.Info("cpuboost", "set", on)

	d.mu.Lock()
	d.state.CPUBoost = &on
	snapshot := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(snapshot)
	return response{OK: true}
}

// boolValue is the wire form of a bool for a Value field, which is a string.
func boolValue(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// handleFanCurveGet reads the current fan curve from hardware (both fans).
func (d *Daemon) handleFanCurveGet() response {
	fc := d.readFanCurveHW()
	if fc == nil {
		return response{OK: false, Error: "failed to read fan curve from sysfs"}
	}
	data, _ := json.Marshal(fc)
	return response{OK: true, Value: string(data)}
}

// readFanCurveHW reads the fan curve and mode from hardware. Returns fan 1's
// curve (both fans share the same curve), with the mode folded across fans by
// the driver — custom only when every fan honours the curve, which is the same
// truth VerifyFanCurveActive and the reconcile watcher act on. nil when
// neither the mode nor the curve is readable, or the device has no fans.
func (d *Daemon) readFanCurveHW() *api.FanCurveState {
	if d.hw.Fans == nil {
		return nil
	}
	mode, modeErr := d.hw.Fans.ReadMode()
	points, curveErr := d.hw.Fans.LiveCurve()
	if modeErr != nil && curveErr != nil {
		return nil
	}
	if modeErr != nil || mode == driver.FanModeUnknown {
		mode = driver.FanModeFullSpeed // the wire's historical "unknown": 0
	}
	return &api.FanCurveState{Mode: int(mode), Points: points}
}

func (d *Daemon) handleFanCurve(req request) response {
	// Capability before parse: the parse is judged against this device's fan
	// shape, so there is no shape to parse against without fan control.
	if d.hw.Fans == nil {
		return response{OK: false, Error: "fancurve: no fan control on this device"}
	}
	points, err := safety.ParseFanCurve(d.hw.Fans.Shape(), req.Set)
	if err != nil {
		return response{OK: false, Error: "fancurve: " + err.Error()}
	}
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	if err != nil {
		d.mu.Unlock()
		return response{OK: false, Error: "fancurve: " + err.Error()}
	}
	d.mu.Unlock()
	// A bare edit from a firmware profile establishes only this curve: without
	// this, a TDP stored in "custom" long ago comes back with it — not through
	// this handler, but through the reconcile watcher, which restores the
	// active custom profile's TDP on any drift within two seconds.
	target = target.freshImplicit()

	// Enforce the minimum PWM floor when the sustained TDP that will accompany
	// this curve exceeds the safe max. For the live profile that limit comes
	// from hardware, which is ground truth and can disagree with cached state —
	// a TDP set while the daemon was down, or a reset state file. For any other
	// profile it comes from that profile's own saved TDP, so a profile can never
	// be stored in a state that would be unsafe the moment it is activated.
	if err := safety.CheckCurveAgainstTDP(d.env(), points, d.floorLimitFor(target)); err != nil {
		return response{OK: false, Error: "fancurve: " + err.Error()}
	}

	if target.Live {
		if err := d.hw.Fans.ApplyCurve(points); err != nil {
			return response{OK: false, Error: "fancurve: " + err.Error()}
		}
		slog.Info("fancurve", "fans", "both", "profile", target.Name)
	} else {
		slog.Info("fancurve", "profile", target.Name, "applied", false)
	}

	p := target.Profile
	p.FanCurve = &api.FanCurveState{Mode: 1, Points: points}
	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

func (d *Daemon) handleFanCurveReset(req request) response {
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	if err != nil {
		d.mu.Unlock()
		return response{OK: false, Error: "fancurve-reset: " + err.Error()}
	}
	d.mu.Unlock()

	// Firmware auto has no PWM floor, so releasing the fans while a high
	// sustained TDP is still in force removes the very protection the high-TDP
	// curve provides. "tdp --reset" is the way out — it lowers power first. The
	// same reasoning applies to clearing the curve from a profile that keeps a
	// high TDP: it would be unsafe the moment that profile is activated.
	if err := safety.CheckFanFloorReleaseAt(d.env(), d.floorLimitFor(target)); err != nil {
		return response{OK: false, Error: "fancurve-reset: " + err.Error()}
	}

	if target.Live {
		if d.hw.Fans == nil {
			return response{OK: false, Error: "fancurve-reset: no fan control on this device"}
		}
		// A running custom profile keeps its TDP through the release, which would
		// otherwise reset it to the firmware profile's. The implicit target — a bare
		// reset on a firmware profile — has no custom limit in force, so nil.
		var keep *api.TDPState
		if target.Active {
			keep = target.Profile.TDP
		}
		if err := d.hw.ReleaseFans(keep); err != nil {
			return response{OK: false, Error: "fancurve-reset: " + err.Error()}
		}
		slog.Info("fancurve-reset", "fans", "both", "profile", target.Name)
	} else {
		slog.Info("fancurve-reset", "profile", target.Name, "applied", false)
	}

	// A reset made while a firmware profile is active is a hardware-only
	// operation. Committing the resolved target would create-and-activate
	// "custom" — the right reading of `--set`, and the wrong one here: it deleted
	// the curve the user had saved in that profile and left the daemon reporting
	// "custom" for a machine running the firmware profile's own fan control.
	if target.implicit() {
		slog.Info("fancurve-reset: released the fans; no custom profile was active, so none was changed")
		return response{OK: true}
	}

	p := target.Profile
	p.FanCurve = nil
	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

// noPowerControl is the refusal on a device that declares no power control;
// one whose power method is unavailable here says why instead
// (device.Device.Missing).
const noPowerControl = "no power limit control on this device"

func (d *Daemon) handleTDPGet() response {
	if d.hw.Power == nil {
		return response{OK: false, Error: "reading TDP: " + d.hw.Missing("power", noPowerControl)}
	}
	tdp, err := d.displayTDP()
	if err != nil {
		return response{OK: false, Error: "reading TDP: " + err.Error()}
	}
	data, _ := json.Marshal(tdp)
	return response{OK: true, Value: string(data)}
}

// displayTDP is the power limits a client should show: on a firmware profile
// that profile's stock row, on a custom one the readback
// (safety.Engine.ReadDisplayed says why). The daemon's own profile decides
// which, since platform_profile never names a custom profile. On a firmware
// profile the row is keyed on platform_profile when that is a firmware profile
// too: Fn+F5 or another tool can switch it without telling the daemon, and the
// firmware runs the profile it was switched to. Only for display; a fan-floor
// decision reads through ReadEffective. Callers must not hold d.mu.
func (d *Daemon) displayTDP() (api.TDPState, error) {
	profile := d.effectiveProfile()
	// A slider device's limits are its own on a firmware profile: the
	// limiter's readback is the remembered value as applied (clamped to the
	// source's range), or the firmware's row for this source before anything
	// was set or after a charger edge the watcher has not yet repaired.
	if d.hw.PowerSlider && d.isFirmwareProfile(profile) {
		return d.hw.Power.Read()
	}
	if d.isFirmwareProfile(profile) {
		if hw := d.profileHW(); d.isFirmwareProfile(hw) {
			profile = hw
		}
	}
	return d.hw.Power.ReadDisplayed(d.env(), profile)
}

// tdpIsCPUDefault reports whether the limits a slider device shows are
// voltaire's default for its CPU rather than a firmware preset: a firmware
// profile, no TDP setting remembered, and stock rows that are defaults
// (driver.PowerEnvelope.StockIsDefault) — the state a reset leaves generic
// AMD in, since it writes the default row.
func (d *Daemon) tdpIsCPUDefault() bool {
	if !d.hw.PowerSlider || !d.isFirmwareProfile(d.effectiveProfile()) || !d.env().StockIsDefault {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state.DeviceTDP == nil
}

// effectiveProfile returns the profile to use when interpreting PPT values:
// the daemon's own state when set, falling back to platform_profile. The
// distinction matters because "custom" is a virtual profile that is never
// written to platform_profile, so sysfs alone cannot tell a legitimate custom
// TDP from the interface's untouched boot cache (5 W on asus-nb-wmi, the
// defaults on asus-armoury; safety.CacheStale).
func (d *Daemon) effectiveProfile() string {
	d.mu.Lock()
	p := d.state.Profile
	d.mu.Unlock()
	if p != "" {
		return p
	}
	return d.profileHW()
}

func (d *Daemon) handleTDP(req request) response {
	watts, err := strconv.Atoi(req.Set)
	if err != nil {
		return response{OK: false, Error: "TDP value must be an integer"}
	}

	pl1, pl2, pl3 := watts, watts, watts
	if req.PL1 != "" {
		if pl1, err = strconv.Atoi(req.PL1); err != nil {
			return response{OK: false, Error: "invalid pl1 value"}
		}
	}
	if req.PL2 != "" {
		if pl2, err = strconv.Atoi(req.PL2); err != nil {
			return response{OK: false, Error: "invalid pl2 value"}
		}
	}
	if req.PL3 != "" {
		if pl3, err = strconv.Atoi(req.PL3); err != nil {
			return response{OK: false, Error: "invalid pl3 value"}
		}
	}

	if d.hw.Power == nil {
		return response{OK: false, Error: "tdp: " + d.hw.Missing("power", noPowerControl)}
	}
	env := d.env()

	// The one validation the CLI shares: PL1 refused outside its range (and
	// above the safe maximum without force), PL2/PL3 above theirs refused and
	// below theirs raised — asus-armoury requires PL2 >= 32 and PL3 >= 45 on the
	// GZ302EA, so a unified 30 W stores 30/32/45.
	tdp, notes, err := safety.ResolveTDP(env, watts, pl1, pl2, pl3, req.Force)
	if err != nil {
		return response{OK: false, Error: "tdp: " + err.Error()}
	}
	for _, n := range notes {
		slog.Info("tdp: " + n)
	}
	pl1 = tdp.PL1SPL

	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	// The one-slider model (power.slider): a bare set is always the slider, a
	// remembered device setting and never a profile edit (Jeff, 2026-11-17: "A
	// user should actively update it if they want"). Made while a custom
	// profile runs, it leaves that profile. Editing a profile's TDP takes
	// --profile, which the GUI's editor always sends on such a device.
	if d.hw.PowerSlider && req.Profile == "" {
		d.mu.Lock()
		leaving := ""
		if d.state.InCustomProfile() {
			leaving = d.state.Profile
		}
		d.mu.Unlock()
		if leaving != "" {
			return d.leaveProfileForSlider(leaving, tdp)
		}
		return d.setDeviceTDP(tdp)
	}

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	if err != nil {
		d.mu.Unlock()
		return response{OK: false, Error: "tdp: " + err.Error()}
	}
	d.mu.Unlock()
	// A bare edit from a firmware profile establishes only this TDP. Emptying
	// the target here is also what keeps wantCurve below nil, so the fans stay
	// on firmware auto instead of adopting whatever curve "custom" stored last.
	target = target.freshImplicit()

	// A profile that is not running must still be storable only in a state that
	// is safe to activate: a high sustained limit alongside a curve that dips
	// below the floor would be refused at activation, so refuse it here where
	// the user can see why. The live profile needs no equivalent check —
	// ApplyTDPSafely raises the floor itself.
	if !target.Live && target.Profile.FanCurve != nil {
		if err := safety.CheckCurveAgainstTDP(env, target.Profile.FanCurve.Points, pl1); err != nil {
			return response{OK: false, Error: "tdp: " + err.Error() + " (stored in profile " + target.Name + ")"}
		}
	}

	fc := target.Profile.FanCurve
	var wantCurve []api.FanCurvePoint
	if d.hasApplicableCurve(fc) {
		wantCurve = fc.Points
	}
	if target.Live {
		// ApplyTDPSafely puts the fans into whatever state the limit requires
		// before raising power, and refuses to apply the TDP at all if that fails.
		// wantCurve is the profile's own curve: it is kept when it already
		// satisfies the floor, and only replaced when it does not.
		if err := d.hw.Power.ApplyTDPSafely(tdp, wantCurve); err != nil {
			return response{OK: false, Error: "tdp: " + err.Error()}
		}
		// Only worth saying when the floor actually changed something, and the three
		// outcomes are different: warning on pl1 alone told users their curve had
		// been altered when it had not, and warning on FloorAdjustsCurve alone said
		// "points were raised" for a profile with no curve, whose points were
		// substituted rather than raised. cmd/tdp.go and DryRunTdp split the same
		// three ways.
		switch {
		case pl1 <= env.TDPMaxSafe:
		case len(wantCurve) == 0:
			slog.Info("no custom fan curve to keep; wrote the built-in high-TDP curve", "pl1", pl1)
		case safety.FloorAdjustsCurve(env, pl1, wantCurve):
			slog.Warn("fan curve points below the high-TDP floor were raised to it", "pl1", pl1)
		}
		slog.Info("tdp", "pl1", tdp.PL1SPL, "pl2", tdp.PL2SPPT, "pl3", tdp.FPPT, "profile", target.Name)
	} else {
		slog.Info("tdp", "pl1", tdp.PL1SPL, "pl2", tdp.PL2SPPT, "pl3", tdp.FPPT, "profile", target.Name, "applied", false)
	}

	p := target.Profile
	p.TDP = &tdp
	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)

	// With the limit safe again, put the fans back to what the profile actually
	// describes: its own curve, or firmware auto when it has none. Releasing
	// them in the second case is the part that used to be missing — the
	// high-TDP floor stayed applied to a profile holding no curve, so the same
	// profile gave a different machine depending on whether it was reached by
	// lowering the TDP or by selecting it, which applyCustomHW does not do.
	if target.Live && pl1 <= env.TDPMaxSafe && d.hw.Fans != nil {
		if d.hasApplicableCurve(fc) {
			if err := d.hw.Fans.ApplyCurve(fc.Points); err != nil {
				slog.Warn("failed to restore fan curve after TDP change", "err", err)
			} else {
				slog.Info("fan curve restored after TDP reduced to safe levels")
			}
		} else if err := d.hw.ReleaseFans(&tdp); err != nil {
			// &tdp, not nil: the release resets the power limits to the firmware
			// profile's, so without the re-write every `tdp --set` at or below the
			// safe maximum on a curveless profile was undone on the spot (#22).
			slog.Warn("failed to release fans after TDP reduced to safe levels", "err", err)
		}
	}

	return response{OK: true}
}

// setDeviceTDP applies a TDP as the device setting of the one-slider model
// and remembers it (State.DeviceTDP), creating no profile. The caller holds
// hwMu. The value is stored as asked: the power driver clamps it to the
// current source's range (a 70 W setting runs at the battery cap unplugged
// and at 70 W again on AC). No fan step follows: a slider device's range ends
// at its safe maximum, so ApplyTDPSafely never needs the floor.
func (d *Daemon) setDeviceTDP(tdp api.TDPState) response {
	if err := d.hw.Power.ApplyTDPSafely(tdp, nil); err != nil {
		return response{OK: false, Error: "tdp: " + err.Error()}
	}
	slog.Info("tdp (device setting)", "pl1", tdp.PL1SPL, "pl2", tdp.PL2SPPT, "pl3", tdp.FPPT)
	d.mu.Lock()
	d.state.DeviceTDP = &tdp
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

// leaveProfileForSlider drops the running custom profile for the slider: the
// new value becomes the remembered TDP, and the device lands on its firmware
// profile (the pin, else the default) exactly as `profile --set` would take it
// there — undervolt cleared, fans handed back, and handBack applying the new
// value as its one power write. The profile itself is untouched, so loading it
// again recalls what it saved. The caller holds hwMu and must not hold d.mu.
func (d *Daemon) leaveProfileForSlider(from string, tdp api.TDPState) response {
	landing := d.hw.ProfilePin
	if landing == "" && d.hw.Profiles != nil {
		landing = d.hw.Profiles.Default()
	}
	if landing == "" {
		return response{OK: false, Error: "tdp: no firmware profile to leave " + from + " for"}
	}
	d.mu.Lock()
	prev := d.state.DeviceTDP
	set := tdp
	d.state.DeviceTDP = &set
	d.mu.Unlock()
	if err := d.applyStockHW(landing); err != nil {
		d.mu.Lock()
		d.state.DeviceTDP = prev
		d.mu.Unlock()
		return response{OK: false, Error: "tdp: leaving profile " + from + ": " + err.Error()}
	}
	slog.Info("tdp: left the custom profile for the TDP setting", "profile", from, "landing", landing)
	// handBack has written the value; applying it again is free when that
	// write took (the limiter skips a repeat) and reports the error when it
	// did not, which handBack can only log.
	return d.setDeviceTDP(tdp)
}

// applyDeviceTDP re-applies the remembered device TDP, if there is one, on a
// slider device running no custom profile. It reports whether it wrote (false:
// nothing remembered, or not a slider device). The caller holds hwMu and must
// not hold d.mu.
func (d *Daemon) applyDeviceTDP(why string) (bool, error) {
	if d.hw.Power == nil || !d.hw.PowerSlider {
		return false, nil
	}
	d.mu.Lock()
	want := cloneTDP(d.state.DeviceTDP)
	d.mu.Unlock()
	if want == nil {
		return false, nil
	}
	if err := d.hw.Power.ApplyTDPSafely(*want, nil); err != nil {
		return true, err
	}
	slog.Info("tdp (device setting) re-applied", "why", why, "pl1", want.PL1SPL)
	return true, nil
}

// handleTDPReset clears the custom power limits. When it targets the live
// profile it lands on the device's default firmware profile (balanced on the
// Z13); when it targets another it merely clears the stored limits.
func (d *Daemon) handleTDPReset(req request) response {
	return d.resetToStock(req, "tdp-reset", false)
}

// handleTuningReset clears every tuning override at once — fan curve, power
// limits and Curve Optimizer offset — in one command instead of three.
//
// Three separate resets are not equivalent to this one, and the reason is
// ordering: each has to lower power before releasing the fans, so issuing them
// by hand in the wrong order leaves a window at a high limit with no floor.
// Making the whole thing one daemon operation is what removes that from the
// caller's hands, which is also why the GUI button sends this rather than three
// requests.
func (d *Daemon) handleTuningReset(req request) response {
	return d.resetToStock(req, "tuning-reset", true)
}

// resetToStock is the one release sequence, shared by tdp-reset and
// tuning-reset. They differ in exactly one thing: whether the profile's *saved*
// fan curve and Curve Optimizer offset are cleared along with its power limits.
// tdp-reset keeps the saved offset so "profile --set custom" can recall it;
// tuning-reset is the command that says to forget all of it.
//
// The ordering below is the safety property and is not free to rearrange.
func (d *Daemon) resetToStock(req request, cmd string, clearAll bool) response {
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	if err != nil {
		d.mu.Unlock()
		return response{OK: false, Error: cmd + ": " + err.Error()}
	}
	d.mu.Unlock()

	// What a reset removes from a stored profile. tdp-reset drops the curve only
	// on the live path, because the hardware release that justifies dropping it
	// only happened there; tuning-reset drops everything by definition.
	cleared := func(p api.CustomProfile, live bool) api.CustomProfile {
		p.TDP = nil
		if live || clearAll {
			p.FanCurve = nil
		}
		if clearAll {
			p.Undervolt = nil
			p.Features = nil
		}
		return p
	}

	if !target.Live {
		// No fan-floor check is needed even though this can drop a stored curve:
		// it drops that profile's TDP in the same edit, so the profile cannot be
		// left in the "high limit, no floor" state CheckFanFloorReleaseAt exists
		// to refuse. handleFanCurveReset needs the check because it clears the
		// curve and leaves the limit.
		d.mu.Lock()
		s := d.commitEditLocked(target, cleared(target.Profile, false))
		d.mu.Unlock()
		d.saveAndNotify(s)
		slog.Info(cmd, "profile", target.Name, "applied", false)
		return response{OK: true}
	}

	// The landing profile is the device's default firmware profile — device data
	// guarantees its stock PL1 is within the safe max (Config.Validate), which is
	// what makes the order below fail closed. Resolved before anything is
	// touched: a device with no safe landing profile refuses the reset outright
	// rather than clearing the undervolt and then failing the switch.
	if d.hw.Profiles == nil {
		return response{OK: false, Error: cmd + ": no platform profile control on this device"}
	}
	landing := d.hw.Profiles.Default()
	if landing == "" {
		return response{OK: false, Error: cmd + ": this device names no default firmware profile to land on"}
	}

	// Lower power first, then release the fans: the landing profile's sustained
	// limit is below the safe max, so by the time the fans drop to firmware auto
	// the limit that required the floor is gone. Doing it the other way round
	// leaves a window at full power with no floor, and a failed profile switch
	// would leave it that way. HandBackToFirmware writes the landing profile's
	// stock row (which lowers the limit) and releases last, so its own limits
	// end in force.
	// Reset the undervolt too. This lands on a stock profile, and
	// every other route to a stock profile clears CO — leaving it applied here
	// would leak a custom setting into a stock profile (the defect class behind
	// #12) and leave undervolt --get reporting "active" on a stock profile.
	// tdp-reset keeps the saved value in state so "custom" stays re-selectable.
	//
	// Step markers, not decoration. The 2026-08-14 lockup left no evidence of how
	// far this sequence got, because it logged only on completion and the reset
	// paths log only on failure — so "no line" meant both "skipped" and "wrote to
	// the mailbox and survived". The SMU step is the one with a hard-hang mode,
	// so it says which branch it took either way. The daemon does not configure
	// slog, so this is Info or it is invisible; one line per explicit reset is
	// not a cadence worth economising on.
	// On a slider device tdp-reset leaves the undervolt setting in force (it
	// is a setting of its own, like the TDP it does forget); tuning-reset,
	// which discards everything, clears it.
	keepDeviceUV := false
	if _, _, want := d.wantDeviceUndervolt(); want && !clearAll {
		var uvErr error
		if keepDeviceUV, uvErr = d.applyDeviceUndervolt(cmd); uvErr != nil {
			slog.Warn("failed to apply the undervolt setting", "cmd", cmd, "err", uvErr)
		}
	} else if d.uvApplied() {
		slog.Info(cmd+": clearing the Curve Optimizer offset", "profile", target.Name)
		if err := d.hw.Undervolt.Reset(); err != nil {
			slog.Warn("failed to reset undervolt", "cmd", cmd, "err", err)
		}
	} else {
		slog.Info(cmd + ": no Curve Optimizer offset applied; skipping the SMU write")
	}
	// A firmware profile carries no tunables: hand them back before its
	// write, as applyStockHW does.
	d.applyFeatures(landing, nil)
	if err := d.setPlatformProfile(landing); err != nil {
		return response{OK: false, Error: cmd + ": switching to the " + landing + " profile: " + err.Error()}
	}
	if err := d.hw.HandBackToFirmware(landing); err != nil {
		slog.Warn("failed to hand the power limits back to the firmware", "cmd", cmd, "profile", landing, "err", err)
	}
	slog.Info(cmd, "profile", landing)
	d.mu.Lock()
	// Clear the limits and curve from the profile that was running, not from a
	// global slot: switching back to it later must not resurrect the TDP this
	// command just reset in hardware.
	//
	// Only when one actually *was* running. A firmware profile resolves the bare
	// target to "custom", and clearing that was silent data loss: `tdp --reset` on
	// balanced — a reasonable "put my power limits back to stock" — deleted the fan
	// curve and TDP saved in the custom profile the user had not selected, with
	// nothing in the output to say so. The hardware reset above is still right;
	// there is simply no profile here to edit.
	if !target.implicit() {
		if d.state.CustomProfiles == nil {
			d.state.CustomProfiles = make(map[string]api.CustomProfile, 1)
		}
		d.state.CustomProfiles[target.Name] = cleared(target.Profile, true)
	}
	d.state.Profile = landing
	// A reset on a slider device forgets the remembered TDP too: the firmware's
	// own limits are what was asked for, and keeping the value would put it
	// back at the next boot or charger edge.
	if d.hw.PowerSlider {
		d.state.DeviceTDP = nil
		if clearAll {
			d.state.DeviceUndervolt = nil
		}
	}
	setUndervoltActive(d.state, false)
	if keepDeviceUV && d.state.DeviceUndervolt != nil {
		d.state.DeviceUndervolt.Active = true
	}
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

func (d *Daemon) handleUndervoltGet() response {
	if !d.uvAvailable() {
		return response{OK: false, Error: "Curve Optimizer not available — ryzen_smu module missing or does not support this platform"}
	}
	d.mu.Lock()
	profile := d.state.Profile
	// Report the offset that "undervolt --set" with no profile would replace:
	// the active custom profile's, or the default one's when a firmware profile
	// is active. Values survive a switch to a stock profile so they can be
	// recalled; Active is what says whether they are in hardware right now.
	target, _ := d.resolveEditTargetLocked("")
	uv := target.Profile.Undervolt
	if d.deviceUndervoltModel() {
		// A slider device's bare set replaces the device setting instead.
		uv = cloneUndervolt(d.state.DeviceUndervolt)
	}
	d.mu.Unlock()

	uvState := api.UndervoltState{}
	if uv != nil {
		uvState = *uv
	}
	// Include the current profile so the client can tell whether CO is active.
	data, _ := json.Marshal(api.UndervoltReading{UndervoltState: uvState, Profile: profile})
	return response{OK: true, Value: string(data)}
}

func (d *Daemon) handleUndervolt(req request) response {
	// The probe, not uvAvailable: this is about to write an offset anyway.
	if !d.uvProbe() {
		return response{OK: false, Error: "Curve Optimizer not available — ryzen_smu module missing or does not support this platform"}
	}

	cpuOffset := 0
	if req.Set != "" {
		v, err := strconv.Atoi(req.Set)
		if err != nil {
			return response{OK: false, Error: "invalid CPU undervolt value: must be an integer"}
		}
		cpuOffset = v
	}

	// The same message the CLI-side validation produces, with the bounds coming
	// from device data rather than constants.
	if lo, hi := d.hw.Undervolt.Range(); cpuOffset < lo || cpuOffset > hi {
		return response{OK: false, Error: fmt.Sprintf("CPU undervolt %d out of range %d to %d", cpuOffset, lo, hi)}
	}

	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	// On a slider device a bare set is the device setting, like the TDP
	// slider's (deviceundervolt.go); a profile's own offset takes --profile.
	if d.deviceUndervoltModel() && req.Profile == "" {
		return d.setDeviceUndervolt("undervolt", cpuOffset)
	}

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	if err != nil {
		d.mu.Unlock()
		return response{OK: false, Error: "undervolt: " + err.Error()}
	}
	d.mu.Unlock()
	// A bare edit from a firmware profile establishes only this offset; the
	// stored TDP and curve would otherwise return via the reconcile watcher.
	target = target.freshImplicit()

	active := false
	if target.Live {
		if err := d.hw.Undervolt.Apply(cpuOffset); err != nil {
			return response{OK: false, Error: "undervolt: " + err.Error()}
		}
		active = true
		slog.Info("undervolt", "cpu", cpuOffset, "profile", target.Name)
	} else {
		slog.Info("undervolt", "cpu", cpuOffset, "profile", target.Name, "applied", false)
	}

	p := target.Profile
	p.Undervolt = &api.UndervoltState{CPUCO: cpuOffset, Active: active}
	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

func (d *Daemon) handleUndervoltReset(req request) response {
	// Not the probe: with nothing applied this command writes nothing (see the
	// switch below), and probing here would be that write by another route.
	if !d.uvAvailable() {
		return response{OK: false, Error: "Curve Optimizer not available — ryzen_smu module missing or does not support this platform"}
	}

	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	// A bare reset on a slider device forgets the device setting; the
	// hardware half still goes through uvApplied.
	if d.deviceUndervoltModel() && req.Profile == "" {
		return d.setDeviceUndervolt("undervolt-reset", 0)
	}

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	if err != nil {
		d.mu.Unlock()
		return response{OK: false, Error: "undervolt-reset: " + err.Error()}
	}
	d.mu.Unlock()

	switch {
	case target.Live && d.uvApplied():
		if err := d.hw.Undervolt.Reset(); err != nil {
			return response{OK: false, Error: "undervolt-reset: " + err.Error()}
		}
		slog.Info("undervolt-reset", "profile", target.Name)
	case target.Live:
		// Asked for explicitly, but nothing is applied, so there is nothing to
		// clear in hardware and the SMU write would be the speculative one that
		// hard-locked this machine (see uvApplied). "No offset applied" is
		// already the requested end state, so this succeeds; the stored value
		// below is still cleared, which is the half the user can observe.
		slog.Info("undervolt-reset", "profile", target.Name, "hardware", "skipped: no offset applied")
	default:
		slog.Info("undervolt-reset", "profile", target.Name, "applied", false)
	}

	// Hardware only when no custom profile is active — see handleFanCurveReset.
	// Committing here deleted the saved offset the user expects to recall with
	// "profile --set custom".
	if target.implicit() {
		// The hardware half, cleared or skipped, was logged by the switch above.
		slog.Info("undervolt-reset: no custom profile was active, so none was changed")
		return response{OK: true}
	}

	p := target.Profile
	p.Undervolt = nil
	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

func writeResponse(conn net.Conn, r response) {
	data, _ := json.Marshal(r)
	_, _ = fmt.Fprintf(conn, "%s\n", data)
}
