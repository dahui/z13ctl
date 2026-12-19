package plugin

// wire.go — the protocol itself: one JSON object per line, in both
// directions, over the plugin's stdin (daemon to plugin) and stdout (plugin
// to daemon). Fields are only ever added: a reader ignores a field it does
// not know, and a plugin answers an op it does not know with CodeUnsupported.

import "encoding/json"

// Protocol is the protocol version this package speaks. The daemon sends its
// own in hello, and a plugin that does not speak it refuses the handshake.
const Protocol = 1

// MaxLine is the longest line either side accepts, newline excluded. A longer
// line is a protocol violation: the daemon stops the plugin, and Serve
// returns an error.
const MaxLine = 1 << 20

// Message is one line of the protocol. Which fields are set says what it is:
//
//   - a request has an ID and an Op (and Args when the op takes any);
//   - a response has the request's ID and no Op: OK with a Result, or an
//     Error with an optional Code;
//   - a notification has an Op and no ID, and is never answered.
//
// The daemon sends requests and the notifications OpSleep, OpResume and
// OpShutdown; the plugin sends responses and the notification OpButton.
type Message struct {
	ID     uint64          `json:"id,omitempty"`
	Op     string          `json:"op,omitempty"`
	Args   json.RawMessage `json:"args,omitempty"`
	OK     bool            `json:"ok,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
	Code   string          `json:"code,omitempty"`
}

// IsRequest reports whether m is a request.
func (m Message) IsRequest() bool { return m.ID != 0 && m.Op != "" }

// IsResponse reports whether m is a response.
func (m Message) IsResponse() bool { return m.ID != 0 && m.Op == "" }

// IsNotification reports whether m is a notification.
func (m Message) IsNotification() bool { return m.ID == 0 && m.Op != "" }

// Error codes a response may carry. A failed response with no code is a
// plain failure, its Error the message to show.
const (
	// CodeUnsupported: the plugin does not implement this op, or not on this
	// machine (ErrUnsupported). The daemon treats it as "skip", as it does a
	// compiled-in driver's driver.ErrUnsupported.
	CodeUnsupported = "unsupported"
	// CodeNotOffered: a profile name the plugin does not offer
	// (ErrNotOffered).
	CodeNotOffered = "not-offered"
	// CodeBadRequest: the request was malformed, or came before hello.
	CodeBadRequest = "bad-request"
	// CodeProtocol: hello named a protocol version or plugin id this plugin
	// does not answer to. The daemon does not restart a plugin that says so.
	CodeProtocol = "protocol"
)

// Ops, by class. A request's Op is one of these; an op of a class the
// plugin does not serve is answered CodeUnsupported.
const (
	// OpHello is the handshake, always the daemon's first request. Args are
	// Hello, the result HelloResult.
	OpHello = "hello"

	// OpSleep (notification): the machine is about to suspend. Whatever the
	// plugin needs to do must fit the daemon's sleep deadline.
	OpSleep = "sleep"
	// OpResume (notification): the machine has resumed. The daemon re-applies
	// what it owns; a plugin re-opens what it holds.
	OpResume = "resume"
	// OpShutdown (notification): the daemon is stopping. stdin closes next,
	// and the process is killed if it has not exited two seconds later.
	OpShutdown = "shutdown"
	// OpButton (notification, plugin to daemon): a declared button was
	// pressed. Args are Button. A plugin may send one as soon as its Init
	// returns, so one can arrive just before the answer to hello.
	OpButton = "button"

	OpFansRPM     = "fans.rpm"     // result RPM
	OpFansMode    = "fans.mode"    // result Mode
	OpFansApply   = "fans.apply"   // args Curve
	OpFansLive    = "fans.live"    // result Curve
	OpFansRelease = "fans.release" // hand the fans back to firmware

	OpPowerRead  = "power.read"  // result api.TDPState
	OpPowerApply = "power.apply" // args api.TDPState

	OpProfilesGet = "profiles.get" // result Name
	OpProfilesSet = "profiles.set" // args Name

	OpLightingApply      = "lighting.apply"      // args LightingApply
	OpLightingOff        = "lighting.off"        // args Zone
	OpLightingBrightness = "lighting.brightness" // args Brightness
	OpLightingPresent    = "lighting.present"    // result Zones
	OpLightingReopen     = "lighting.reopen"     // re-open after a hotplug

	OpTogglesGet     = "toggles.get"     // args ID, result Value
	OpTogglesSet     = "toggles.set"     // args ToggleSet
	OpTogglesPending = "toggles.pending" // result Pending
	OpTogglesRelease = "toggles.release" // args ID: hand a tunable back

	OpBatteryLimit    = "battery.limit"     // result Value (percent)
	OpBatterySetLimit = "battery.set-limit" // args Value (percent)
	OpBatteryStatus   = "battery.status"    // result BatteryStatus

	OpRumbleGet = "rumble.get" // result Value
	OpRumbleSet = "rumble.set" // args Value

	OpTelemetrySample = "telemetry.sample" // result Sample
)

// Classes a plugin may serve, as hello and Describe name them. Undervolt and
// CPU boost are not among them: protocol 1 leaves both to compiled-in
// drivers.
const (
	ClassFans      = "fans"
	ClassPower     = "power"
	ClassProfiles  = "profiles"
	ClassLighting  = "lighting"
	ClassToggles   = "toggles"
	ClassBattery   = "battery"
	ClassRumble    = "rumble"
	ClassTelemetry = "telemetry"
	ClassButtons   = "buttons"
)

// Hello is OpHello's args: who the daemon thinks the plugin is, and what the
// matched device file gives it.
type Hello struct {
	Protocol int    `json:"protocol"`
	Plugin   string `json:"plugin"` // the plugin's id, from its manifest
	Device   string `json:"device"` // the matched device file's id
	// Classes is every class the device file gives this plugin, with that
	// block's settings.
	Classes map[string]Block `json:"classes"`
}

// Block is one device-file block bound to the plugin.
type Block struct {
	// Params is the block's free-form params table, for whatever the plugin
	// needs to find its hardware (a hwmon name, a USB id, a root directory).
	// For the buttons class, several blocks, it holds each button's params
	// table under the button's id.
	Params map[string]any `json:"params,omitempty"`
	// Buttons is, for the buttons class, the ids of the buttons the device
	// file gives the plugin, the ids it presses with.
	Buttons []string `json:"buttons,omitempty"`
}

// HelloResult is OpHello's result.
type HelloResult struct {
	Protocol int      `json:"protocol"`
	Plugin   string   `json:"plugin"`
	Describe Describe `json:"describe"`
}

// Payloads of the per-class ops.
type (
	// RPM is fan speeds, one per fan, in the order of FanShape.Labels.
	RPM struct {
		RPM []int `json:"rpm"`
	}
	// Mode is the fan controller's mode.
	Mode struct {
		Mode FanMode `json:"mode"`
	}
	// Curve is a fan curve, FanShape.Points points long.
	Curve struct {
		Points []FanCurvePoint `json:"points"`
	}
	// Name is a profile name.
	Name struct {
		Name string `json:"name"`
	}
	// Zone names a lighting zone.
	Zone struct {
		Zone string `json:"zone"`
	}
	// LightingApply sets a zone's whole lighting state.
	LightingApply struct {
		Zone  string        `json:"zone"`
		State LightingState `json:"state"`
	}
	// Brightness sets a zone's brightness level.
	Brightness struct {
		Zone  string `json:"zone"`
		Level int    `json:"level"`
	}
	// Zones is the lighting zones whose hardware is present now.
	Zones struct {
		Zones []string `json:"zones"`
	}
	// ID names a toggle.
	ID struct {
		ID string `json:"id"`
	}
	// ToggleSet writes a toggle.
	ToggleSet struct {
		ID    string `json:"id"`
		Value int    `json:"value"`
	}
	// Value is a single number: a toggle's value, a charge limit, a rumble
	// strength.
	Value struct {
		Value int `json:"value"`
	}
	// Pending says whether a firmware setting waits on a restart.
	Pending struct {
		Pending bool `json:"pending"`
	}
	// Button is a press of the button with this id.
	Button struct {
		ID string `json:"id"`
	}
)
