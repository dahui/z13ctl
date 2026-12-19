package driver

// driver.go — the per-hardware-class interfaces and the values they carry.
// The contract every implementation keeps is in doc.go.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"
)

// ErrUnsupported reports that a device's driver does not implement an optional
// method. Callers treat it as "capability absent", not as a failure: a missing
// reading is skipped, a missing control is not offered. It is distinct from a
// nil interface — a driver may support a class partially (RPM readable, mode
// not) and this sentinel is how it says so per method.
var ErrUnsupported = errors.New("driver: not supported on this device")

// ErrLimitsUnknown reports that the power limits in force are the firmware's
// own and nothing can read them: voltaire has written none, and the device
// data has no measured row to stand in (PowerEnvelope.StockIsDefault). Its
// text is the wire's (api.LimitsUnknownMessage), so a client recognises it.
var ErrLimitsUnknown = errors.New(api.LimitsUnknownMessage)

// FanShape describes a device's fan-curve envelope: how many points a curve
// holds and the axes they live on. The GUI's editor and the daemon's parser
// both derive their bounds from this rather than from constants.
//
// A driver that can enumerate its hardware reports what the kernel exposes —
// Points is the kernel's count where it can be read, the device data's
// otherwise — so a client never sizes an editor from a number the hardware
// would refuse.
type FanShape struct {
	Points  int // points per curve (8 on the Z13)
	TempMin int // curve temperature axis, Celsius
	TempMax int
	PWMMax  int // hwmon PWM ceiling (255)

	// Labels names each fan that reports a speed, in ReadRPM's order: device
	// data where it names one, else the kernel's label, else "Fan N". Empty
	// when the driver cannot say how many fans there are.
	Labels []string

	// RPMMax is the fans' top speed from device data, 0 when unknown: a chart
	// hint only.
	RPMMax int

	// Presets are the device's named starting-point curves, in declaration
	// order. They ride here rather than on the FanController because they are
	// device *data*, like PowerEnvelope's FloorCurve and StockProfilePPT: a
	// driver method would mean every implementation restating the same table.
	//
	// This is also the struct they have to satisfy — a preset must hold exactly
	// Points points inside the PWMMax ceiling — so the curves and the shape they
	// are checked against are one value rather than two that can drift.
	Presets []api.FanPreset

	// SleepReleaseSettle is how long the daemon holds a suspend after its
	// pre-sleep fan release. On the Z13 a suspend that starts within a moment of
	// the release is woken by the EC a second or two later (issue #24). Device
	// data, measured per machine; zero means no hold.
	SleepReleaseSettle time.Duration
}

// FanController drives a device's fan-curve hardware.
//
// Two contracts carry over from the Z13 implementation and are not optional,
// because the callers' safety reasoning depends on them:
//
//   - ApplyCurve MUST read back and verify the curve is active before
//     returning nil (the Z13's VerifyFanCurveActive): a platform_profile write
//     from any other process silently drops a curve, and a false success here
//     is what turns the fan floor into a fiction.
//   - Release MUST verify the release the same way (verifyFanModeReleased).
//     The pre-sleep release depends on it — an unnoticed failure is a machine
//     that runs its fans through the whole suspend.
type FanController interface {
	FanCurves

	// Release hands the fans back to firmware auto and verifies it took effect.
	Release() error
}

// FanCurves is everything a FanController does except Release: what a Device
// hands out. A release makes the firmware re-apply the profile's own power
// limits (issue #22), so it is reached only through safety.Engine.ReleaseFans
// (or Device.ReleaseFans), which puts the intended limit back; leaving Release
// off this interface is what makes that a compile error rather than a rule.
type FanCurves interface {
	Shape() FanShape

	// ReadRPM returns the current speed of each fan.
	ReadRPM() ([]int, error)

	// ReadMode returns the pwm_enable state: 0 full speed, 1 custom curve,
	// 2 firmware auto. This is the reconcile watcher's ground truth.
	ReadMode() (FanMode, error)

	// ApplyCurve writes pts to every fan and verifies it took effect.
	ApplyCurve(pts []api.FanCurvePoint) error

	// LiveCurve returns the curve currently programmed, whether or not it is
	// active — curve registers survive a release on the Z13.
	LiveCurve() ([]api.FanCurvePoint, error)
}

// FanMode is a fan channel's mode, as FanController.ReadMode reports it. The
// values are hwmon's pwm_enable (0, 1, 2), so a driver over hwmon converts
// with a cast; they live with the interface because they are its contract,
// not any one device's.
type FanMode int

// The fan modes. FanModeUnknown is a reading, never written.
const (
	FanModeUnknown   FanMode = -1 // no channel's mode could be read: never act on it
	FanModeFullSpeed FanMode = 0  // forced full speed (more cooling than any curve)
	FanModeCustom    FanMode = 1  // a custom curve is in force
	FanModeAuto      FanMode = 2  // the firmware's own control
)

// String names a fan mode for logs and the CLI.
func (m FanMode) String() string {
	switch m {
	case FanModeFullSpeed:
		return "full-speed"
	case FanModeCustom:
		return "custom"
	case FanModeAuto:
		return "auto"
	default:
		return fmt.Sprintf("unknown(%d)", int(m))
	}
}

// PowerEnvelope is a device's power-limit envelope: the bounds the daemon
// validates against, the per-profile firmware defaults it restores, and the
// fan floor the safety engine enforces above TDPMaxSafe. It is data, not
// policy — the safety engine owns what these numbers mean.
type PowerEnvelope struct {
	TDPMin       int // lowest legal sustained limit, watts
	TDPMaxSafe   int // above this the force flag and the fan floor apply
	TDPMaxForced int // absolute ceiling, force flag or not

	// Interface names the kernel interface the limits go through
	// ("asus-armoury", "asus-nb-wmi", "ryzen_smu", "amdgpu"); "" when the
	// driver reports none.
	Interface string

	// PL2 and PL3 are the ranges the interface accepts for the burst limits. A
	// zero range means TDPMin..TDPMaxForced, which is what device data alone
	// describes. A driver that reads the kernel's own bounds fills them in, and
	// overrides TDPMin/TDPMaxForced with the kernel's PL1 range as well.
	PL2, PL3 PowerRange

	// NoSPPTMirrors says the interface has no APU or Platform sPPT. They read
	// as 0 and are never written; resolving a TDP leaves them 0.
	NoSPPTMirrors bool

	// StockIsDefault says the stock rows are voltaire's defaults to write on a
	// reset, not the firmware's own limits (generic AMD's CPU table): nothing
	// measured what the firmware runs, so a limiter that has written nothing
	// reports ErrLimitsUnknown rather than the row, and a row in force after a
	// reset is named as voltaire's default, not as the firmware's preset.
	StockIsDefault bool

	// Limits names the power limits this device lets a user set, in display
	// order, with the words to show for each. The power driver fills it: which
	// limits exist is what the kernel exposes (narrowed by device data), and
	// each label is device data's or else the driver's own. Empty means the
	// driver says nothing, and a client falls back to its built-in three.
	Limits []PowerLimitSpec

	// Initial is what the interface's cache holds before anything writes it,
	// for the fields where that is known (zero fields are not compared). A
	// readback equal to it says nothing about the limits in force, so
	// safety.CacheStale substitutes the stock row for it.
	Initial api.TDPState

	// StockProfilePPT maps each firmware profile name to the PPT values the
	// daemon writes when that profile is selected, before the fan release that
	// makes the firmware re-apply its own limits. On the Z13 only PL1 matches
	// what the firmware enforces, so the row must never be the last write
	// (safety.Engine.HandBackToFirmware; z13ctl issues #12 and #22).
	StockProfilePPT map[string]api.TDPState

	// FloorCurve is the per-point fan floor enforced while the sustained limit
	// exceeds TDPMaxSafe, measured at each user point's temperature. Empty
	// means the device imposes no floor. On the Z13 this is the high-TDP
	// curve: a 50% bottom ramping to full speed at 80°C.
	FloorCurve []api.FanCurvePoint
}

// ErrProfileNotOffered is wrapped by a ProfileController's Get when the
// platform reports a profile the device does not offer — another tool selected
// it. A device that pins its profile (profiles.pin) puts its own back on
// exactly this error, and never on a read that simply failed.
var ErrProfileNotOffered = errors.New("platform profile is not one this device offers")

// PowerForgetter is implemented by a PowerLimiter that remembers what it wrote
// and skips an identical write. Forget drops that memory so the next Apply
// writes regardless; the daemon calls it after a resume, when the hardware may
// have lost what was written.
type PowerForgetter interface {
	Forget()
}

// WritePlanner is implemented by a PowerLimiter that can say, for a dry run,
// what Apply(s) would write — one line each, naming where the value goes
// ("write 30 to /sys/…/ppt_pl1_spl/current_value", "SMU message 0x14 (STAPM) =
// 30 W"). A limiter without it gets a generic line, never another driver's
// paths.
type WritePlanner interface {
	PlanWrites(s api.TDPState) []string
}

// DeviceEnvelope is implemented by a PowerLimiter whose Envelope reads the
// kernel. It returns the envelope from device data alone, touching nothing —
// what the daemon serves while the embedded controller is not answering, when a
// read of the kernel's bounds could reach it.
type DeviceEnvelope interface {
	DeviceEnvelope() PowerEnvelope
}

// PowerLimitSpec is one settable power limit: its id — "pl1", "pl2" or
// "pl3", the api.TDPState field it sets — and how to name it.
type PowerLimitSpec struct {
	ID          string
	Label       string // e.g. "PL1 (SPL)"
	Description string // one line on what the limit governs
}

// PowerRange is an inclusive range in watts.
type PowerRange struct{ Min, Max int }

// IsZero reports whether r is unset.
func (r PowerRange) IsZero() bool { return r == PowerRange{} }

// PowerLimiter reads and writes a device's power limits.
//
// Apply is a raw hardware write with no safety checks; nothing outside the
// safety engine may call it. The device registry enforces that structurally —
// the assembled device exposes the safety engine, not this interface — so a
// new caller reaching for Apply directly is a design error, not a shortcut.
type PowerLimiter interface {
	Read() (api.TDPState, error)
	Apply(api.TDPState) error
	Envelope() PowerEnvelope
}

// Lighting drives a device's RGB zones.
//
// Reopen and PresentZones exist for hot-pluggable lighting hardware: the Z13's
// detachable keyboard powers off when removed and reappears as a new hidraw
// node, so the hotplug watcher polls PresentZones and calls Reopen when a zone
// appears that was not present before. Devices without detachable lighting
// return every zone and nil respectively.
type Lighting interface {
	// Zones returns the addressable zone names ("keyboard", "lightbar").
	Zones() []string

	// Caps is what the lighting accepts: its zones with labels, the effects
	// with the inputs each one uses, the speeds, and the brightness ceiling.
	// Every validation and every client control is built from it, so no
	// layer above the driver restates a mode list or a 0–3 range.
	Caps() LightingCaps

	// Apply writes a lighting state to one zone; an empty zone means all.
	Apply(zone string, ls api.LightingState) error

	// Off turns one zone off; an empty zone means all.
	Off(zone string) error

	// SetBrightness changes only the brightness of one zone (empty means all),
	// leaving the running effect untouched — a full Apply would restart the
	// effect's animation. Level 0 also powers the zone down, and any non-zero
	// level powers it up, matching the Aura brightness-off semantics.
	SetBrightness(zone string, level int) error

	// PresentZones returns the zones whose hardware is currently attached, in
	// Zones order. Sysfs-only: it must not open the device.
	PresentZones() []string

	// Reopen re-discovers and reopens the underlying device, replacing any
	// stale handle. Called under the daemon's device lock.
	Reopen() error
}

// LightingCaps describes a device's lighting; see Lighting.Caps.
type LightingCaps struct {
	Zones         []LightingZone
	Modes         []LightingMode
	Speeds        []string // slowest first
	BrightnessMax int      // levels are 0 (off) to BrightnessMax

	// BrightnessNames names each level, 0 first, when the protocol has names
	// for them (len BrightnessMax+1); nil when the levels are only numbers.
	BrightnessNames []string
}

// LightingZone is one addressable zone: its wire name and a display label.
type LightingZone struct {
	Name, Label string
}

// LightingMode is one effect and the inputs it takes. Color is the primary
// colour, Color2 the second, Speed the animation speed; a client shows only
// the controls a mode uses.
type LightingMode struct {
	Name, Label          string
	Color, Color2, Speed bool
}

// Mode returns the named mode and whether the device offers it.
func (c LightingCaps) Mode(name string) (LightingMode, bool) {
	for _, m := range c.Modes {
		if m.Name == name {
			return m, true
		}
	}
	return LightingMode{}, false
}

// HasZone reports whether name is one of the device's zones.
func (c LightingCaps) HasZone(name string) bool {
	for _, z := range c.Zones {
		if z.Name == name {
			return true
		}
	}
	return false
}

// HasSpeed reports whether name is one of the device's speeds.
func (c LightingCaps) HasSpeed(name string) bool {
	for _, s := range c.Speeds {
		if s == name {
			return true
		}
	}
	return false
}

// EffectError names the lighting request field that is wrong and why, so the
// CLI ("--mode: …") and the daemon ("mode: …") word one rule the same way.
type EffectError struct{ Field, Msg string }

func (e *EffectError) Error() string { return e.Field + ": " + e.Msg }

// CheckEffect reports what is wrong with a mode and speed on this device, or
// nil. The valid names come from the caps, so no layer restates the list.
func (c LightingCaps) CheckEffect(mode, speed string) *EffectError {
	if _, ok := c.Mode(mode); !ok {
		names := make([]string, len(c.Modes))
		for i, m := range c.Modes {
			names[i] = m.Name
		}
		return &EffectError{"mode", fmt.Sprintf("unknown mode %q (valid: %s)", mode, strings.Join(names, "|"))}
	}
	if !c.HasSpeed(speed) {
		return &EffectError{"speed", fmt.Sprintf("unknown speed %q (valid: %s)", speed, strings.Join(c.Speeds, "|"))}
	}
	return nil
}

// ProfileController reads and writes the platform performance profile.
//
// Names is the firmware profiles this device offers, in the order to present
// them: what the kernel reports, filtered by the device data where it lists
// any. Only a name it returns may ever be written to the platform — the
// daemon enforces that, not each caller. The names a *custom* profile may
// never take are wider (api.IsReservedProfileName: the whole kernel
// vocabulary), so a profile created on one device stays valid on another.
//
// Get returns one of Names, never the kernel's raw value: a secondary
// handler's spelling ("low-power" for "quiet") is mapped back, and a read the
// device cannot name — the kernel's "custom", meaning its handlers disagree —
// is an error, which callers treat as unknown. Every stock power table is
// keyed by these names, so a raw value leaking through would silently skip
// the stock row.
//
// Default is the profile a reset lands on; device data guarantees it is one
// of Names with firmware limits inside the safe sustained maximum. "" means
// the device has none, and a reset must then refuse rather than guess.
// Label is a display label for one of Names.
type ProfileController interface {
	Names() []string
	Get() (string, error)
	Set(name string) error
	Default() string
	Label(name string) string
}

// PolicyWriteNotifier is implemented by a ProfileController whose firmware
// resets the power limits on writes that leave nothing to observe — a
// same-value profile write, or a fan release onto fans already on auto (z13ctl
// issue #22). It names the sysfs attributes the kernel sysfs_notify()s on each
// such write; the daemon polls them for POLLPRI and re-applies a custom TDP.
// Paths that do not exist are skipped.
type PolicyWriteNotifier interface {
	PolicyWritePaths() []string
}

// ToggleKind says how a toggle's value is shaped. Every value is an int on
// the wire; the kind says what the ints mean and which control draws them.
type ToggleKind string

// The toggle kinds.
const (
	// ToggleBool is a 0/1 switch.
	ToggleBool ToggleKind = "bool"
	// ToggleChoice is one of Choices, each an int with a label: a dropdown.
	ToggleChoice ToggleKind = "choice"
	// ToggleRange is an int from Min to Max in steps of Step: a slider.
	ToggleRange ToggleKind = "range"
)

// ToggleChoiceValue is one value of a choice toggle.
type ToggleChoiceValue struct {
	Value int
	Label string
}

// ToggleSpec describes one toggle a device offers, in the form the
// capability API serves to clients: stable ID for the wire, human label for
// fallback display. A firmware switch is a bool; a plugin may offer choices
// and ranges, which every client renders from this description alone.
type ToggleSpec struct {
	ID    string // wire identifier: "boot_sound", "panel_overdrive"
	Label string // human-readable: "POST boot sound"
	Kind  ToggleKind

	// Description is the prose a UI shows beside the control — what the toggle
	// does, and any consequence worth warning about ("may cause ghosting").
	//
	// It is here rather than left to each client because it is device
	// knowledge, not presentation: whether panel overdrive ghosts is a fact
	// about the panel, and a client rendering rows generically from this list
	// has no way to know it. Without the field the only options were to drop
	// the warnings or to hardcode per-id prose in every UI, which is the same
	// duplication api.ValidateProfileName exists to prevent. Optional — a
	// toggle whose label says everything leaves it empty.
	Description string

	// Values are a bool's legal values, read from the firmware where it says
	// (firmware-attributes' possible_values); empty means 0 and 1. Accepts
	// is the one check every write path uses.
	Values []int

	// Choices are a choice toggle's values, in the order to offer them.
	Choices []ToggleChoiceValue

	// Min, Max and Step bound a range toggle (Step 0 means 1); Unit names
	// what it counts, for display ("MHz").
	Min, Max, Step int
	Unit           string

	// ReadOnly marks a value to show and never set: every write path refuses
	// it.
	ReadOnly bool

	// Group is the heading a client shows the toggle under, with the others
	// of its group ("CPU frequency"); empty is the device's firmware switches.
	Group string

	// Tunable says a custom profile may carry the toggle's value: applied
	// while the profile is active, handed back (ToggleReleaser) when it is
	// not. A toggle that is not tunable is a setting of the machine's, like
	// the firmware switches.
	Tunable bool

	// Slot is the id of a control in the GUI (internal/controls: "cpu-boost",
	// "lighting", …) this toggle is drawn with, instead of in its Group's
	// card; empty for none. Replace asks for it to take that control's place
	// (honoured only where voltaire does not drive the control itself), and
	// Quick offers it for the drawer too, as an entry the user shows or hides.
	Slot           string
	Replace, Quick bool

	// Source is where this toggle comes from: "core" for one a compiled-in
	// driver provides, "plugin:<id>" for one contributed by an external plugin.
	//
	// Empty means "core" — the daemon fills it in on the way to the wire, so a
	// driver that predates plugins needs no change and a client never has to
	// treat absence as a third case.
	Source string
}

// Accepts reports whether v is a legal value for the toggle. A read-only
// toggle accepts nothing.
func (s ToggleSpec) Accepts(v int) bool {
	switch {
	case s.ReadOnly:
		return false
	case s.Kind == ToggleChoice:
		return slices.ContainsFunc(s.Choices, func(c ToggleChoiceValue) bool { return c.Value == v })
	case s.Kind == ToggleRange:
		return v >= s.Min && v <= s.Max && (v-s.Min)%max(s.Step, 1) == 0
	case len(s.Values) > 0:
		return slices.Contains(s.Values, v)
	}
	return s.Kind == ToggleBool && (v == 0 || v == 1)
}

// ValuesText says which values the toggle accepts, for an error message.
func (s ToggleSpec) ValuesText() string {
	switch {
	case s.ReadOnly:
		return "nothing: it is read-only"
	case s.Kind == ToggleRange:
		text := fmt.Sprintf("from %d to %d", s.Min, s.Max)
		if s.Step > 1 {
			text += fmt.Sprintf(" in steps of %d", s.Step)
		}
		if s.Unit != "" {
			text += " " + s.Unit
		}
		return text
	}
	var parts []string
	if s.Kind == ToggleChoice {
		for _, c := range s.Choices {
			parts = append(parts, fmt.Sprintf("%d (%s)", c.Value, c.Label))
		}
	} else {
		vals := s.Values
		if len(vals) == 0 && s.Kind == ToggleBool {
			vals = []int{0, 1}
		}
		for _, v := range vals {
			parts = append(parts, strconv.Itoa(v))
		}
	}
	if len(parts) == 2 {
		return parts[0] + " or " + parts[1]
	}
	return "one of " + strings.Join(parts, ", ")
}

// Info is the toggle as device-get serves it; an empty Source becomes
// ToggleSourceCore, so the wire's "always populated" holds whichever driver
// answered.
func (s ToggleSpec) Info() api.ToggleInfo {
	info := api.ToggleInfo{
		ID: s.ID, Label: s.Label, Kind: string(s.Kind), Description: s.Description,
		Values: slices.Clone(s.Values), Min: s.Min, Max: s.Max, Step: s.Step, Unit: s.Unit,
		ReadOnly: s.ReadOnly, Group: s.Group, Tunable: s.Tunable, Source: s.Source,
		Slot: s.Slot, Replace: s.Replace, Quick: s.Quick,
	}
	if info.Source == "" {
		info.Source = ToggleSourceCore
	}
	for _, c := range s.Choices {
		info.Choices = append(info.Choices, api.ToggleChoice{Value: c.Value, Label: c.Label})
	}
	return info
}

// SpecOf is a toggle described on the wire as a spec, for its value rules
// (Accepts, ValuesText) on the client side.
func SpecOf(t api.ToggleInfo) ToggleSpec {
	s := ToggleSpec{
		ID: t.ID, Label: t.Label, Kind: ToggleKind(t.Kind), Description: t.Description,
		Values: slices.Clone(t.Values), Min: t.Min, Max: t.Max, Step: t.Step, Unit: t.Unit,
		ReadOnly: t.ReadOnly, Group: t.Group, Tunable: t.Tunable, Source: t.Source,
		Slot: t.Slot, Replace: t.Replace, Quick: t.Quick,
	}
	for _, c := range t.Choices {
		s.Choices = append(s.Choices, ToggleChoiceValue{Value: c.Value, Label: c.Label})
	}
	return s
}

// Check reports what is wrong with a description a driver or plugin gave,
// nil when it is one every client can render: a known kind, a choice with
// distinct values and labels, a range whose step divides it.
func (s ToggleSpec) Check() error {
	switch s.Kind {
	case ToggleBool:
		if len(s.Choices) > 0 || s.Min != 0 || s.Max != 0 || s.Step != 0 {
			return fmt.Errorf("toggle %s: a bool has no choices or range", s.ID)
		}
	case ToggleChoice:
		if len(s.Choices) == 0 {
			return fmt.Errorf("toggle %s: a choice needs choices", s.ID)
		}
		for i, c := range s.Choices {
			if c.Label == "" {
				return fmt.Errorf("toggle %s: choice %d has no label", s.ID, c.Value)
			}
			for _, o := range s.Choices[:i] {
				if o.Value == c.Value || o.Label == c.Label {
					return fmt.Errorf("toggle %s: choices %d (%s) and %d (%s) are not distinct", s.ID, o.Value, o.Label, c.Value, c.Label)
				}
			}
		}
	case ToggleRange:
		if s.Min >= s.Max || s.Step < 0 || (s.Max-s.Min)%max(s.Step, 1) != 0 {
			return fmt.Errorf("toggle %s: range %d–%d in steps of %d is not one a slider can draw", s.ID, s.Min, s.Max, s.Step)
		}
	default:
		return fmt.Errorf("toggle %s: unknown kind %q", s.ID, s.Kind)
	}
	if s.Kind != ToggleBool && len(s.Values) > 0 {
		return fmt.Errorf("toggle %s: values is a bool's", s.ID)
	}
	switch {
	case s.Slot != "" && !slotRe.MatchString(s.Slot):
		return fmt.Errorf("toggle %s: slot %q is not a control id", s.ID, s.Slot)
	case s.Slot == "" && (s.Replace || s.Quick):
		return fmt.Errorf("toggle %s: replace and quick need a slot", s.ID)
	}
	return nil
}

// slotRe is a GUI control id: what internal/controls names its controls.
var slotRe = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// ToggleSourceCore is the Source of a toggle provided by a compiled-in driver.
// Plugin-provided toggles use "plugin:<id>".
const ToggleSourceCore = "core"

// Toggles reads and writes a device's firmware toggles (BIOS switches exposed
// through firmware-attributes or equivalent). The set is discovered per
// device; clients render controls from List, so an ID must stay stable for
// the life of the device data that declares it.
type Toggles interface {
	List() []ToggleSpec
	Get(id string) (int, error)
	Set(id string, value int) error
}

// ToggleReleaser is an optional interface a Toggles implementation may also
// satisfy, for its tunable toggles: Release hands id back to whoever owned
// it before voltaire set it (power-profiles-daemon, the kernel's default),
// for when no custom profile carries it any more. Only a toggle voltaire
// set is released.
type ToggleReleaser interface {
	Release(id string) error
}

// RebootPending is an optional interface a Toggles implementation may also
// satisfy, reporting whether a firmware setting has been changed but will not
// take effect until the machine restarts.
//
// Optional rather than part of Toggles because it is a property of the firmware
// *interface*, not of any one toggle, and a device whose toggles apply
// immediately has nothing to implement — two no-op methods would suggest a
// choice where there is none. Callers type-assert; absence means "this device
// cannot say", which is not the same as "nothing is pending" and must not be
// rendered as it.
//
// It exists because a BIOS setting that silently needs a reboot is
// indistinguishable, from the UI, from one that did not work.
type RebootPending interface {
	PendingReboot() (bool, error)
}

// CPUBoost turns the CPU's opportunistic boost clocks on and off.
//
// It is its own capability rather than a Toggles entry, and the reason is
// volatility. A firmware toggle is a BIOS setting the machine keeps by itself,
// which is why nothing persists one; boost is a kernel runtime control that
// comes back enabled on every boot, so a user's choice survives only if the
// daemon restores it — the same contract fan curves, PPT limits and the Curve
// Optimizer have. Rendering it beside the BIOS switches would have said the
// opposite about who is responsible for keeping it.
//
// The value is a plain bool because there is nothing else it can be: the
// hardware either boosts or it does not. Whether it can be *read* is the
// error's job, exactly as elsewhere — a device that cannot report its own
// state must not be shown as "off".
type CPUBoost interface {
	Get() (bool, error)
	Set(on bool) error
}

// Rumble is a game controller's vibration strength: the scale the
// controller's own firmware takes (hid-oxp's rumble_intensity, 0–5 on the
// OneXPlayer X2), applied to every rumble a game asks for.
//
// Like CPUBoost it is a runtime setting the daemon persists and replays: the
// controller is not known to keep it across a reboot or a suspend, and a
// preference nobody restores is one the user sets again every day. Range is
// the kernel's answer where the driver publishes one; an error from it means
// the controller is not present, and the capability is then not offered.
type Rumble interface {
	Range() (lo, hi int, err error)
	Get() (int, error)
	Set(v int) error
}

// BatteryStatus is a point-in-time battery reading. Fields the hardware does
// not report are zero.
//
// OnAC is only meaningful when ACKnown is true. On machines with no Mains
// supply (VMs, desktops, a driver not yet bound) the source cannot be
// observed, and the established invariant is that unknown must never be read
// as "on battery" — a bool alone cannot say that.
//
// HealthPercent is state of health as a ratio, not the raw pair it is computed
// from, because the pair is not portable: power_supply reports either
// charge_full/charge_full_design in µAh or energy_full/energy_full_design in
// µWh depending on the battery driver, and the Z13's ACPI battery reports
// energy where this interface's first draft assumed charge. Only the ratio
// means the same thing on every machine, and it is the form a dashboard shows
// anyway. A driver that cannot read either pair leaves it zero.
type BatteryStatus struct {
	Capacity      int     // percent
	HealthPercent int     // full charge as a percentage of design capacity; 0 = not reported
	OnAC          bool    // mains power attached; meaningless unless ACKnown
	ACKnown       bool    // whether the power source could be observed
	PowerNowW     float64 // instantaneous draw or charge rate, watts

	// Charger names *which* power input is supplying the machine, when the
	// device can distinguish more than one: one of the Charger* constants, or
	// ChargerUnknown.
	//
	// It is separate from OnAC because OnAC cannot answer it. The Z13 takes
	// power two ways — a proprietary high-wattage adapter and USB-C PD — and
	// the Mains supply reads online for *both*, which is correct (mains power
	// is attached either way) and is exactly why it cannot tell them apart.
	// The two have very different ceilings, so which one is attached is a real
	// distinction to a user deciding what the machine can sustain.
	Charger Charger

	// State is what the pack is doing: one of the BatteryState constants, or
	// BatteryStateUnknown when the device does not say.
	//
	// It is carried because the flow figure is not self-explaining, and on a
	// machine with a charge limit the commonest reading is the confusing one.
	// A pack sitting above its threshold on mains reports 0 W — correctly,
	// nothing is moving — and 0 W with no state beside it is indistinguishable
	// from a broken sensor. That is not hypothetical: it was reported as one.
	State BatteryState

	// EnergyWh and EnergyFullWh are the pack's remaining and full-charge
	// energy in watt-hours, so a client can turn the flow into a time
	// estimate: remaining over rate is time to empty, and the gap to the
	// charge target over rate is time to full or to the limit.
	//
	// Unlike health, the raw pair *is* portable once denominated in energy:
	// a charge-reporting pack's µAh becomes Wh through voltage_now inside the
	// driver, so Wh means the same thing on every machine — which is why this
	// is not a second ratio. Both zero when the pack reports neither form;
	// they travel as a pair because a remaining figure without the pack size
	// behind it answers only half the estimate.
	EnergyWh     float64
	EnergyFullWh float64
}

// BatteryState is what a pack is doing. The values are the portable subset of
// power_supply's `status`, lowercased and hyphenated for the wire.
//
// NotCharging is the one worth knowing about: it is not an error and not
// "idle" in general, but specifically a pack that *could* charge and is being
// held back — almost always by a charge-end threshold. Distinguishing it from
// Full is what lets a client say "holding at your 75% limit" rather than
// leaving a user to conclude the reading is broken.
type BatteryState string

// The battery states. Unknown is the zero value, so a driver that does not set
// State reports it, and it is omitted from the wire.
const (
	BatteryStateUnknown     BatteryState = ""
	BatteryStateCharging    BatteryState = "charging"
	BatteryStateDischarging BatteryState = "discharging"
	BatteryStateFull        BatteryState = "full"
	BatteryStateNotCharging BatteryState = "not-charging"
)

// Charger names which power input is supplying the machine.
//
// A device with one power input never sets this, and ChargerUnknown is the zero
// value, so saying nothing is the default and costs nothing on the wire.
type Charger string

// The charger kinds. ChargerNone means observed-and-nothing-attached, which is
// not the same as ChargerUnknown (the device cannot say) — the standing
// absent-is-not-false rule, in the one place where "no charger" is itself a
// real reading.
const (
	ChargerUnknown Charger = ""
	ChargerNone    Charger = "none"
	ChargerAdapter Charger = "adapter" // proprietary high-wattage DC input
	ChargerUSBC    Charger = "usb-c"   // USB-C Power Delivery
)

// BatteryCaps is what a device's battery interface offers. Like every other
// capability in this package it is declared by device data rather than probed,
// so it is static for the device's lifetime and safe to serve in the device
// document without touching hardware.
//
// Both fields earn their place by being independently absent: a machine can
// report a charge level and its state of health while exposing no charge-limit
// attribute at all, and the Z13 exposes the limit while a generic fallback
// device may not.
type BatteryCaps struct {
	ChargeLimit bool // the charge end threshold can be read and written
	Health      bool // Status reports HealthPercent

	// ChargeLimitMin and ChargeLimitMax are the inclusive range of percentages
	// SetChargeLimit accepts. power_supply publishes the threshold but not its
	// bounds, so these are device data rather than a reading. Zero when
	// ChargeLimit is false.
	ChargeLimitMin, ChargeLimitMax int

	// ChargerSource names where Status reads the charger kind: "" for the
	// generic power_supply view (a USB-C supply online, else mains), or a
	// device-specific source such as "asus-armoury" (its charge_mode
	// attribute, a live WMI read).
	ChargerSource string

	// ChargingNeedsFlow says the pack's `status` reads "Charging" whether or
	// not current flows, so Status confirms a Charging read against the flow
	// and reports a held pack as not charging (full at 100 %). Device data:
	// the OneXPlayer X2 Mini Pro's EC reports Charging at 96 % over a 62 %
	// limit with power_now at 0.
	ChargingNeedsFlow bool
}

// Battery reads and writes battery charge policy.
type Battery interface {
	Caps() BatteryCaps
	ChargeLimit() (int, error)
	SetChargeLimit(percent int) error
	Status() (BatteryStatus, error)
}

// Undervolter applies CPU Curve Optimizer offsets.
//
// The Z13 contracts carry over: offsets are write-only (no hardware readback
// exists, so state is the only record), volatile across suspend, and the
// availability probe may be destructive — on the Z13 its first run is a CO
// reset. ProbeAvailable is therefore called only by a daemon path about to
// write an offset anyway, and cached for the process lifetime; anything that
// merely asks uses Available. A short-lived caller must never probe.
type Undervolter interface {
	// Present reports whether the undervolt interface exists on this machine
	// at all — for the Z13, whether the ryzen_smu module is loaded — without
	// touching hardware. It answers less than ProbeAvailable: presence says
	// the path could work, not that it does. It is the only availability
	// question a short-lived caller (the CLI) may ask.
	Present() bool

	// ProbeAvailable reports whether the undervolt path actually works on this
	// machine. May write to hardware; see above for who is allowed to call it.
	ProbeAvailable() bool

	// Available answers the same question without ever writing: the probe's
	// cached answer once something in this process has probed, Present until
	// then. It is what a read (get-state, undervolt-get) or a reset with
	// nothing to reset must ask.
	Available() bool

	// Range returns the legal offset bounds (Z13: -40 to 0).
	Range() (min, max int)

	Apply(cpuCO int) error
	Reset() error
}

// UndervoltText is how to name an Undervolter's offset: Label for a control
// ("CPU Curve Optimizer"), ShortLabel for a compact summary ("CO"), Unit for a
// value's suffix ("" when the steps are unitless), Description for one line of
// help. Empty fields mean the driver has nothing to say there.
type UndervoltText struct {
	Label, ShortLabel, Unit, Description string
}

// UndervoltDescriber is implemented by an Undervolter that can name what it
// sets. Optional: a client falls back to its own wording without it.
type UndervoltDescriber interface {
	Text() UndervoltText
}

// UndervoltCommander is implemented by an Undervolter whose writes are one
// named firmware command, so a dry run can show which. It is optional: a
// driver with nothing that specific to say leaves the dry run generic.
type UndervoltCommander interface {
	// Command names what a write would send on this machine, or errors with
	// the reason nothing would be (the Z13 driver: a CPU with no known Curve
	// Optimizer command).
	Command() (string, error)
}

// Sample is one telemetry reading.
//
// Package power arrives in one of two shapes, because the hardware offers one
// of two and converting in the driver would be wrong. A device with an
// instantaneous reading (OXP's pm-table) fills PackagePowerW. A device with a
// cumulative *energy counter* (powercap RAPL, which is what x86 offers) fills
// PackageEnergyUJ, and the caller divides the difference between two readings
// by the time between them.
//
// The conversion is the caller's because it needs the previous reading, and a
// driver that remembered one would be holding mutable state across concurrent
// calls: Sample is called by the daemon's 1 Hz sampler *and* by every get-state
// handler. Drivers are passive by design — no locking, no goroutines — so the
// counter goes out as a counter and the daemon's sampler, which is the one
// sequential caller, does the arithmetic.
type Sample struct {
	TempC int

	// RPM is every fan's speed, in FanController.ReadRPM's order. The daemon
	// fills it from the fan controller; a telemetry driver leaves it nil, so
	// one telemetry driver serves whichever vendor's driver owns the fans.
	RPM []int

	// PackagePowerW is an instantaneous package-power reading, zero when the
	// device reports none or reports energy instead.
	PackagePowerW float64

	// PackageEnergyUJ is a cumulative package-energy counter in microjoules,
	// zero when the device has no such counter. PackageEnergyMaxUJ is the value
	// it wraps at, so a consumer can tell a wrap from a counter reset.
	PackageEnergyUJ    uint64
	PackageEnergyMaxUJ uint64

	// BatteryPowerW is battery flow in watts: positive while the pack is
	// discharging (the machine is drawing from it), negative while charging.
	//
	// BatteryPowerKnown is what says a reading was taken at all, because unlike
	// every other quantity here zero is a *measurement*: a full pack on mains
	// genuinely moves no energy. Without the flag, a machine with no battery
	// and a laptop sitting at 100% are the same value, and a client can only
	// choose between hiding a real reading and drawing a chart flat at zero for
	// a desktop that has no pack at all.
	//
	// A bool rather than a *float64 because Sample is stored in the history
	// ring, which deep-copies in both directions precisely so a driver cannot
	// alias what it handed over; a pointer would be one more thing to remember
	// to copy, for no gain over a flag.
	BatteryPowerW     float64
	BatteryPowerKnown bool

	// BatteryLevelPct is the pack's state of charge as a percentage — the
	// quantity the dashboard's battery chart plots, where the flow above gives
	// the chart's header its rate. Zero is a reading (a flat pack), hence the
	// Known flag on BatteryPowerW's terms.
	BatteryLevelPct   int
	BatteryLevelKnown bool

	// GPU quantities, read only when TelemetryInfo.GPU names a source. All
	// value+flag pairs follow the BatteryPowerW convention above; plain zero
	// fields mean "not read" because their zero is never a real reading
	// (a 0°C die, a 0 MHz clock).
	GPUTempC    int
	GPUClockMHz int
	MemClockMHz int
	// GPUBusyPct's zero is a measurement — an idle GPU is genuinely at 0%.
	GPUBusyPct   int
	GPUBusyKnown bool
	// GPUPowerW's zero is a measurement too: the GFX domain reads ~0 under
	// GFXOFF, which is most of an idle desktop session.
	GPUPowerW     float64
	GPUPowerKnown bool
	// VRAM is the iGPU carveout of unified memory; both zero when unread.
	VRAMUsedMB  int
	VRAMTotalMB int

	// CPU-side counters and gauges, read only when TelemetryInfo.CPUStats
	// names a source. The jiffie counters are cumulative, like the energy
	// counter above and for the same reason: utilisation is a delta between
	// readings, which needs the previous one, and a driver holds no state.
	// The daemon's sampler derives CPUUtilPct/CPUUtilKnown from them —
	// drivers leave those zero, exactly as PackagePowerW works on counter
	// hardware.
	CPUBusyJiffies  uint64
	CPUTotalJiffies uint64
	CPUUtilPct      int
	CPUUtilKnown    bool
	CPUClockMHz     int
	// System memory from meminfo; both zero when unread.
	MemUsedMB  int
	MemTotalMB int

	// Network byte counters, read only when TelemetryInfo.Net names a source:
	// cumulative received/transmitted bytes summed over the machine's physical
	// interfaces, on the energy-counter pattern and for the same reason — a
	// rate needs the previous reading and the interval since, which only the
	// daemon's sampler holds. The sampler derives NetRxMBps/NetTxMBps (MB/s,
	// decimal megabytes) with NetRateKnown saying a rate was derived at all;
	// drivers leave those zero. One flag for the pair: the counters are read
	// together, and an idle link's 0.0 MB/s is a real reading.
	NetRxBytes   uint64
	NetTxBytes   uint64
	NetRxMBps    float64
	NetTxMBps    float64
	NetRateKnown bool

	// NPU quantities, read only when TelemetryInfo.NPU names a source.
	// One flag for the set: the amdxdna query answers power and utilisation
	// together. A runtime-suspended NPU reports Known with zeros — suspended
	// genuinely means drawing nothing, and the sampler must not wake it to
	// ask (opening the accel node resumes it, and a 1 Hz sampler would pin
	// it awake forever). The clock is zero when the device is suspended or
	// the query unsupported.
	NPUPowerW   float64
	NPUBusyPct  int
	NPUKnown    bool
	NPUClockMHz int
}

// TelemetryInfo describes a telemetry source without reading it, so the device
// document can say what a dashboard may draw before any sample exists.
//
// PowerDraw names the package-power source — "rapl"; "pm-table" is reserved
// for the planned SMU power-table reader — and is empty
// when the device has none. It is deliberately a name rather than a bool: a
// client showing provenance ("package power via RAPL") needs it, and a device
// that gains a second source later adds a name rather than a field. Leaving it
// empty is how a driver says Sample.PackagePowerW will be zero, and a driver
// must not name a source it does not actually read — capability absence is
// what makes a client hide the control, and a declared-but-unread source draws
// a flat zero line instead.
//
// HistorySeconds is how much history the daemon retains for this device, and
// so the largest window a telemetry-history request can usefully ask for. Zero
// means no history is kept; live readings still work.
//
// GPU, CPUStats, NPU and Net name further sources on the same terms as
// PowerDraw — a name for provenance, empty for absence, and never declared
// unless the driver actually reads it. GPU ("amdgpu") covers the iGPU's
// temperature, utilisation, clock, power, VRAM and memory clock; CPUStats
// ("procfs") the CPU utilisation counters, average core clock and system
// memory; NPU ("amdxdna") the XDNA accelerator's power, utilisation and
// clock; Net ("procfs") the physical interfaces' byte counters.
type TelemetryInfo struct {
	PowerDraw      string
	GPU            string
	CPUStats       string
	NPU            string
	Net            string
	Fans           string // hwmon name of a read-only fan speed source
	HistorySeconds int

	// Axis hints for a chart, from the kernel where it can say; zero means no
	// hint. ClockMaxMHz is the highest clock any charted clock reaches (CPU
	// boost ceiling, top GPU P-state); TempLimitC is where the firmware starts
	// throttling (the passive trip point).
	ClockMaxMHz int
	TempLimitC  int
}

// Telemetry produces the readings the status command, the GUI title row, and
// the dashboard's history ring all consume.
type Telemetry interface {
	Info() TelemetryInfo
	Sample() (Sample, error)
}

// ButtonEvent is one hardware-button press. ID is the button's id from device
// data; the daemon decides what a press means (whether this is the button the
// user chose to open voltaire, single versus double press, which client event
// to emit).
type ButtonEvent struct {
	ID string // "armoury-crate" on the Z13
	// Via names the route a press came by when it was not the button's own
	// driver: "inputplumber" for one InputPlumber delivered over DBus. The
	// daemon counts a press from one route only, so a button never fires twice.
	Via string
}

// Buttons watches a device's extra hardware buttons.
//
// Watch blocks, delivering events on ch until ctx is cancelled, and must open
// the input device shared — never with an exclusive grab. The Z13's button
// node also carries the tablet-mode switch, and grabbing it exclusively broke
// keyboard reattach for the whole desktop session (issue #10); this interface
// deliberately offers no way to express a grab.
type Buttons interface {
	Watch(ctx context.Context, ch chan<- ButtonEvent) error
}

// ButtonNoder is implemented by a button driver that reads one device node.
// Node is the node it would open now ("/dev/input/event13"), "" when absent,
// found from sysfs alone without opening anything. The daemon compares it with
// the nodes InputPlumber has taken over, to know which route a press will
// come by.
type ButtonNoder interface {
	Node() string
}
