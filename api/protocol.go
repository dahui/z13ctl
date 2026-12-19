package api

// protocol.go — the wire protocol's messages and command names, shared by the
// client functions here and the daemon (which aliases Request and Response),
// so there is one definition of what crosses the socket.

// Command names: the "cmd" field of a Request. The daemon's command table
// (internal/daemon) is keyed by these, and website/docs/dev/socket-protocol.md
// documents each; a test holds the three together.
const (
	CmdApply             = "apply"
	CmdOff               = "off"
	CmdBrightness        = "brightness"
	CmdProfile           = "profile"
	CmdProfileGet        = "profile-get"
	CmdProfileCreate     = "profile-create"
	CmdProfileSave       = "profile-save"
	CmdProfileDelete     = "profile-delete"
	CmdProfileList       = "profile-list"
	CmdAutoswitch        = "autoswitch"
	CmdAutoswitchGet     = "autoswitch-get"
	CmdBatteryLimit      = "batterylimit"
	CmdBatteryLimitGet   = "batterylimit-get"
	CmdChargeOnce        = "batterylimit-full-once"
	CmdDeviceGet         = "device-get"
	CmdTelemetryHistory  = "telemetry-history"
	CmdPluginStatus      = "plugin-status"
	CmdReload            = "reload"
	CmdFeature           = "feature"
	CmdFeatureGet        = "feature-get"
	CmdFeatureReset      = "feature-reset"
	CmdBootSound         = "bootsound"
	CmdBootSoundGet      = "bootsound-get"
	CmdButtonSet         = "button-set"
	CmdCPUBoost          = "cpuboost"
	CmdCPUBoostGet       = "cpuboost-get"
	CmdRumble            = "rumble"
	CmdRumbleGet         = "rumble-get"
	CmdPanelOverdrive    = "paneloverdrive"
	CmdPanelOverdriveGet = "paneloverdrive-get"
	CmdFanCurve          = "fancurve"
	CmdFanCurveGet       = "fancurve-get"
	CmdFanCurveReset     = "fancurve-reset"
	CmdTDP               = "tdp"
	CmdTDPGet            = "tdp-get"
	CmdTDPReset          = "tdp-reset"
	CmdTuningReset       = "tuning-reset"
	CmdUndervolt         = "undervolt"
	CmdUndervoltGet      = "undervolt-get"
	CmdUndervoltReset    = "undervolt-reset"
	CmdGetState          = "get-state"
	CmdSubscribe         = "subscribe"
	// CmdGamepadIntercept takes the controller from games for as long as the
	// connection stays open, streaming its navigation as "gamepad" events
	// (InterceptGamepad). Like subscribe, it keeps the connection.
	CmdGamepadIntercept = "gamepad-intercept"
)

// Request is a command sent to the daemon: one JSON object per
// newline-terminated message.
type Request struct {
	Cmd        string   `json:"cmd"`
	Mode       string   `json:"mode,omitempty"`
	Color      string   `json:"color,omitempty"`  // "RRGGBB" hex
	Color2     string   `json:"color2,omitempty"` // "RRGGBB" hex
	Speed      string   `json:"speed,omitempty"`
	Brightness int      `json:"brightness,omitempty"`
	Set        string   `json:"set,omitempty"`
	Device     string   `json:"device,omitempty"` // a lighting zone or /dev/hidrawN; empty = all
	Events     []string `json:"events,omitempty"`
	PL1        string   `json:"pl1,omitempty"`
	PL2        string   `json:"pl2,omitempty"`
	PL3        string   `json:"pl3,omitempty"`
	Force      bool     `json:"force,omitempty"`
	// Profile names the custom profile a fancurve/tdp/undervolt command edits.
	// Empty means the active profile, which is also what every client written
	// before this field existed sends.
	Profile string `json:"profile,omitempty"`
	AC      string `json:"ac,omitempty"`
	Battery string `json:"battery,omitempty"`
	Enabled bool   `json:"enabled,omitempty"`
	// ID names the firmware toggle a feature/feature-get command addresses,
	// e.g. "boot_sound". The valid set is DeviceInfo.Toggles.
	ID string `json:"id,omitempty"`
	// Seconds is telemetry-history's window. Absent means the whole retained
	// history, whose length DeviceInfo.Telemetry.HistorySeconds gives.
	Seconds int `json:"seconds,omitempty"`
}

// Response is the reply to a command, or a streamed event notification.
// Every response carries ok, events included.
type Response struct {
	OK     bool        `json:"ok"`
	Error  string      `json:"error,omitempty"`
	Value  string      `json:"value,omitempty"`
	State  *State      `json:"state,omitempty"`
	Device *DeviceInfo `json:"device,omitempty"`
	Event  string      `json:"event,omitempty"`
	// History is telemetry-history's payload: a typed field rather than JSON
	// stuffed into Value, because double-encoding hurts most at this size (a
	// full window is thousands of samples, every quote escaped).
	History []TelemetrySample `json:"history,omitempty"`
	// Plugins is plugin-status's payload.
	Plugins []PluginStatus `json:"plugins,omitempty"`
	// Gamepad is a "gamepad" event's payload, on a gamepad-intercept stream.
	Gamepad *GamepadEvent `json:"gamepad,omitempty"`
}

// PluginStatus is one plugin the device file names, as the daemon runs it.
type PluginStatus struct {
	ID       string `json:"id"`
	Version  string `json:"version,omitempty"`
	Packaged bool   `json:"packaged,omitempty"` // installed by a package, not the user
	// State is "up", "starting", "down" (a restart is scheduled) or
	// "stopped" (for good: shut down, or a fault a restart cannot fix).
	State string `json:"state"`
	// Reason says why it is down or stopped, or not installed.
	Reason   string `json:"reason,omitempty"`
	Restarts int    `json:"restarts,omitempty"` // since the daemon started
	PID      int    `json:"pid,omitempty"`      // while up
	UpSince  int64  `json:"up_since,omitempty"` // Unix seconds, while up
}

// GamepadEvent is one navigation press or release from an intercepted
// controller. Action is "up", "down", "left", "right", "accept", "back", "l1"
// or "r1"; Pressed is false for the release. The left stick arrives as the four
// directions.
type GamepadEvent struct {
	Action  string `json:"action"`
	Pressed bool   `json:"pressed"`
}

// UndervoltReading is undervolt-get's value: the stored offset, and the
// profile running, so a client can tell whether the offset is in force.
type UndervoltReading struct {
	UndervoltState
	Profile string `json:"profile"`
}

// ProfileListEntry is one entry of profile-list: a custom profile and whether
// it is the one running.
type ProfileListEntry struct {
	CustomProfile
	Active bool `json:"active"`
}

// AutoswitchReading is autoswitch-get's value: the configuration and the
// power source now, so a client can say which side is in force without a
// second round trip. SourceKnown false means claim nothing about the source.
type AutoswitchReading struct {
	AutoswitchState
	OnAC        bool `json:"on_ac"`
	SourceKnown bool `json:"source_known"`
}

// LimitsUnknownMessage ends the daemon's reply to tdp-get when the firmware's
// own power limits are in force and nothing can read them (generic AMD before
// any limit was set). A client matches it with errors.Is(err,
// ErrLimitsUnknown) and shows the firmware as the source, not a failure.
const LimitsUnknownMessage = "the firmware's own power limits are in force; " +
	"voltaire has set none, and they cannot be read"

// ECWedgedMessage is the daemon's refusal of a command that would reach the
// embedded controller while it is not answering after a resume. A client
// matches it with errors.Is(err, ErrECWedged).
const ECWedgedMessage = "the embedded controller has not answered since resume; " +
	"refusing to touch it (this clears on its own once it responds)"
