package plugin

// types.go — the static description a plugin gives at hello, and the values
// its ops carry. Each mirrors the daemon's driver contract field for field,
// with JSON names; the daemon checks the mirror is complete.

import api "github.com/voltaire-app/voltaire/api/v2"

// Types shared with the socket API, so a plugin imports one package.
type (
	// FanCurvePoint is one point of a fan curve.
	FanCurvePoint = api.FanCurvePoint
	// FanPreset is a named fan curve a device offers.
	FanPreset = api.FanPreset
	// TDPState is a set of power limits, in watts.
	TDPState = api.TDPState
	// LightingState is one zone's lighting.
	LightingState = api.LightingState
)

// Describe is everything static about what the plugin serves, given once at
// hello. The daemon caches it, so nothing here is ever asked again, and a
// restarted plugin must describe itself identically: one that does not is
// stopped for good, since clients have already been told.
type Describe struct {
	// Classes is every class the plugin serves. Serve fills it in from the
	// Plugin's handlers.
	Classes []string `json:"classes"`
	// Unavailable gives, by class, why the plugin cannot serve a class the
	// device file gives it on this machine (a kernel module missing, say):
	// the reason clients show instead of the control.
	Unavailable map[string]string `json:"unavailable,omitempty"`

	Fans      *FanShape      `json:"fans,omitempty"`
	Power     *PowerHints    `json:"power,omitempty"`
	Profiles  *ProfileInfo   `json:"profiles,omitempty"`
	Lighting  *LightingCaps  `json:"lighting,omitempty"`
	Toggles   []ToggleSpec   `json:"toggles,omitempty"`
	Battery   *BatteryCaps   `json:"battery,omitempty"`
	Rumble    *RumbleRange   `json:"rumble,omitempty"`
	Telemetry *TelemetryInfo `json:"telemetry,omitempty"`
	// Buttons is the ids the plugin presses (Host.Press), each one the
	// device file gives it.
	Buttons []string `json:"buttons,omitempty"`
}

// FanShape is the fan hardware's shape. Points must equal the device file's
// fan curve length, or the daemon refuses the fans.
type FanShape struct {
	Points  int         `json:"points"`
	TempMin int         `json:"temp_min"` // curve temperature axis, Celsius
	TempMax int         `json:"temp_max"`
	PWMMax  int         `json:"pwm_max"`
	Labels  []string    `json:"labels,omitempty"`  // one per fan
	RPMMax  int         `json:"rpm_max,omitempty"` // 0 when unknown
	Presets []FanPreset `json:"presets,omitempty"`
	// SleepReleaseSettleMS is how long the machine needs after a fan release
	// before it may suspend, in milliseconds; 0 for none.
	SleepReleaseSettleMS int `json:"sleep_release_settle_ms,omitempty"`
}

// FanMode is the fan controller's mode.
type FanMode int

// Fan modes.
const (
	FanModeUnknown   FanMode = -1 // could not be read: the daemon never acts on it
	FanModeFullSpeed FanMode = 0
	FanModeCustom    FanMode = 1 // a custom curve is in force
	FanModeAuto      FanMode = 2 // the firmware's own control
)

// PowerHints is what a power plugin says about its limits. The envelope
// itself (minimum, safe and forced maximum, the fan floor) always comes from
// the device file; nothing here can widen it.
type PowerHints struct {
	// Interface names the interface in use, for display ("ryzenadj").
	Interface string `json:"interface,omitempty"`
	// Initial is what the limits read at boot, before anything wrote them;
	// nil when unknown.
	Initial *TDPState `json:"initial,omitempty"`
}

// ProfileInfo is a profile plugin's vocabulary.
type ProfileInfo struct {
	Names   []string          `json:"names"`            // offered, in order
	Default string            `json:"default"`          // one of Names
	Labels  map[string]string `json:"labels,omitempty"` // display names, by name
}

// LightingCaps is what a lighting plugin can do.
type LightingCaps struct {
	Zones           []LightingZone `json:"zones"`
	Modes           []LightingMode `json:"modes"`
	Speeds          []string       `json:"speeds,omitempty"` // slowest first
	BrightnessMax   int            `json:"brightness_max"`   // levels are 0 (off) to this
	BrightnessNames []string       `json:"brightness_names,omitempty"`
}

// LightingZone is one lighting zone.
type LightingZone struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// LightingMode is one lighting effect and what it takes.
type LightingMode struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Color  bool   `json:"color,omitempty"`
	Color2 bool   `json:"color2,omitempty"`
	Speed  bool   `json:"speed,omitempty"`
}

// ToggleSpec is one toggle or feature the plugin offers. The daemon serves
// its id as "<plugin>.<id>" unless the device file gives the plugin its
// toggles outright. Every value is an int; Kind says which control a client
// draws for it.
type ToggleSpec struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Kind        string `json:"kind"` // KindBool, KindChoice or KindRange
	Description string `json:"description,omitempty"`
	Values      []int  `json:"values,omitempty"` // a bool's; empty: 0 and 1

	// Choices are a choice's values, in the order to offer them.
	Choices []ToggleChoice `json:"choices,omitempty"`
	// Min, Max and Step bound a range (Step 0 means 1); Unit names what it
	// counts ("MHz").
	Min  int    `json:"min,omitempty"`
	Max  int    `json:"max,omitempty"`
	Step int    `json:"step,omitempty"`
	Unit string `json:"unit,omitempty"`

	// ReadOnly is a value to show, never set: the daemon refuses writes.
	ReadOnly bool `json:"read_only,omitempty"`
	// Group is the heading clients show it under ("CPU frequency").
	Group string `json:"group,omitempty"`
	// Tunable lets a custom profile carry the value: the daemon sets it while
	// that profile is active and calls Release when it is not. A tunable
	// toggle's handler should implement ReleaseHandler.
	Tunable bool `json:"tunable,omitempty"`
	// Slot draws the toggle with one of the GUI's controls ("cpu-boost",
	// "lighting", "tdp", "battery", …) instead of in its Group's card.
	// Replace takes that control's place where voltaire does not drive it
	// itself (the capability is absent, or this plugin serves it); elsewhere
	// the toggle is drawn beside it. Quick offers it for the drawer too, not
	// only the full window: it is an entry the user shows, hides and moves
	// in Settings > Quickbar. Replace and Quick need a Slot.
	Slot    string `json:"slot,omitempty"`
	Replace bool   `json:"replace,omitempty"`
	Quick   bool   `json:"quick,omitempty"`
}

// ToggleChoice is one value of a choice toggle.
type ToggleChoice struct {
	Value int    `json:"value"`
	Label string `json:"label"`
}

// The toggle kinds.
const (
	KindBool   = "bool"   // 0 or 1 (or Values): a switch
	KindChoice = "choice" // one of Choices: a dropdown
	KindRange  = "range"  // Min to Max in steps of Step: a slider
)

// BatteryCaps is what a battery plugin can do.
type BatteryCaps struct {
	ChargeLimit    bool `json:"charge_limit"` // the charge limit can be read and set
	Health         bool `json:"health"`       // BatteryStatus carries HealthPercent
	ChargeLimitMin int  `json:"charge_limit_min,omitempty"`
	ChargeLimitMax int  `json:"charge_limit_max,omitempty"`
}

// BatteryStatus is one reading of the battery.
type BatteryStatus struct {
	Capacity      int     `json:"capacity"`       // percent
	HealthPercent int     `json:"health_percent"` // 0 when not reported
	OnAC          bool    `json:"on_ac"`
	ACKnown       bool    `json:"ac_known"`          // whether OnAC was observed
	PowerNowW     float64 `json:"power_now_w"`       // charge or discharge rate
	Charger       string  `json:"charger,omitempty"` // "", "none", "adapter", "usb-c"
	State         string  `json:"state,omitempty"`   // "", "charging", "discharging", "full", "not-charging"
	EnergyWh      float64 `json:"energy_wh,omitempty"`
	EnergyFullWh  float64 `json:"energy_full_wh,omitempty"`
}

// RumbleRange is a rumble plugin's strength range.
type RumbleRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// TelemetryInfo declares which telemetry sources the plugin reads. Each is a
// free-form source name, empty when not read; a Sample field whose source is
// not declared here is ignored, so declared means read.
type TelemetryInfo struct {
	PowerDraw      string `json:"power_draw,omitempty"`
	GPU            string `json:"gpu,omitempty"`
	CPUStats       string `json:"cpu_stats,omitempty"`
	NPU            string `json:"npu,omitempty"`
	Net            string `json:"net,omitempty"`
	Fans           string `json:"fans,omitempty"`
	HistorySeconds int    `json:"history_seconds,omitempty"`
	ClockMaxMHz    int    `json:"clock_max_mhz,omitempty"`
	TempLimitC     int    `json:"temp_limit_c,omitempty"`
}

// Sample is one telemetry reading. A *Known flag false means the paired
// value was not read, which is not the same as zero.
type Sample struct {
	TempC int   `json:"temp_c"`
	RPM   []int `json:"rpm,omitempty"`

	PackagePowerW      float64 `json:"package_power_w,omitempty"`
	PackageEnergyUJ    uint64  `json:"package_energy_uj,omitempty"`
	PackageEnergyMaxUJ uint64  `json:"package_energy_max_uj,omitempty"`

	BatteryPowerW     float64 `json:"battery_power_w,omitempty"`
	BatteryPowerKnown bool    `json:"battery_power_known,omitempty"`
	BatteryLevelPct   int     `json:"battery_level_pct,omitempty"`
	BatteryLevelKnown bool    `json:"battery_level_known,omitempty"`

	GPUTempC      int     `json:"gpu_temp_c,omitempty"`
	GPUClockMHz   int     `json:"gpu_clock_mhz,omitempty"`
	MemClockMHz   int     `json:"mem_clock_mhz,omitempty"`
	GPUBusyPct    int     `json:"gpu_busy_pct,omitempty"`
	GPUBusyKnown  bool    `json:"gpu_busy_known,omitempty"`
	GPUPowerW     float64 `json:"gpu_power_w,omitempty"`
	GPUPowerKnown bool    `json:"gpu_power_known,omitempty"`
	VRAMUsedMB    int     `json:"vram_used_mb,omitempty"`
	VRAMTotalMB   int     `json:"vram_total_mb,omitempty"`

	CPUBusyJiffies  uint64 `json:"cpu_busy_jiffies,omitempty"`
	CPUTotalJiffies uint64 `json:"cpu_total_jiffies,omitempty"`
	CPUUtilPct      int    `json:"cpu_util_pct,omitempty"`
	CPUUtilKnown    bool   `json:"cpu_util_known,omitempty"`
	CPUClockMHz     int    `json:"cpu_clock_mhz,omitempty"`
	MemUsedMB       int    `json:"mem_used_mb,omitempty"`
	MemTotalMB      int    `json:"mem_total_mb,omitempty"`

	NetRxBytes   uint64  `json:"net_rx_bytes,omitempty"`
	NetTxBytes   uint64  `json:"net_tx_bytes,omitempty"`
	NetRxMBps    float64 `json:"net_rx_mbps,omitempty"`
	NetTxMBps    float64 `json:"net_tx_mbps,omitempty"`
	NetRateKnown bool    `json:"net_rate_known,omitempty"`

	NPUPowerW   float64 `json:"npu_power_w,omitempty"`
	NPUBusyPct  int     `json:"npu_busy_pct,omitempty"`
	NPUKnown    bool    `json:"npu_known,omitempty"`
	NPUClockMHz int     `json:"npu_clock_mhz,omitempty"`
}
