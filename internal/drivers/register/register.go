// Package register wires the compiled-in drivers into the device registry:
// each device-file method name (`asus-nb-wmi`, `platform-profile`, …) to the
// constructor that builds it. It is imported for its side effect alone:
//
//	import _ "github.com/voltaire-app/voltaire/v2/internal/drivers/register"
//
// The wiring lives here rather than in the driver packages for two reasons.
// Driver packages do not import internal/device — some of their tests import
// it to assemble a real device's envelope, and a registration import would be
// a cycle. And this is the one place that may join drivers from different
// packages: where one method's driver needs a reading another package owns
// (a charger only the vendor firmware can name, a policy attribute only the
// vendor driver notifies), the factory here passes it in, so no driver package
// imports another. It also keeps registration explicit: a binary that wants
// the drivers says so.
package register

import (
	"errors"
	"fmt"

	"github.com/voltaire-app/voltaire/v2/internal/aura"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/amd"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/asus"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/aurahid"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/evdevkey"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/hidoxp"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/hidrawbtn"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/inputplumber"
	"github.com/voltaire-app/voltaire/v2/internal/drivers/linux"
	"github.com/voltaire-app/voltaire/v2/internal/session"
)

// smuMissing says why a capability through the SMU cannot be offered ("" when
// the ryzen_smu module is loaded). A variable so this package's tests decide
// the answer: the module's presence is a fact about the machine running them.
var smuMissing = amd.SMUMissingReasonFor

// smuWritable and cpuModelName are amd-smu-cpu's other two facts about the
// machine (the administrator's opt-in grant, and which CPU it is); variables
// for the same reason.
var (
	smuWritable  = amd.SMUWritable
	cpuModelName = amd.CPUModelName
)

// powerCapAvailable is whether amdgpu exposes the APU's PPT here; a variable
// so the Xbox Ally's file assembles the same in tests on any machine.
var powerCapAvailable = amd.PowerCapAvailable

// genericTDPOptIn is the reason amd-smu-cpu gives until the mailbox is granted.
const genericTDPOptIn = "TDP control on a machine voltaire has no device file for is opt-in, " +
	"since its limits are the CPU's rather than this machine's: an administrator turns it on with " +
	"'sudo voltaire setup --generic-tdp' (read the warning on the Other AMD machines page first)"

func init() {
	// Whether a Steam Gaming Mode session is running, for the device data that
	// yields capabilities to Steam there (device.YieldToSteam).
	device.GamingMode = session.GamingMode
	device.RegisterFans("asus-nb-wmi", func(c device.FansConfig) (driver.FanController, error) {
		return asus.NewFanController(c.Shape()), nil
	})
	device.RegisterPower("asus-nb-wmi-ppt", func(c device.PowerConfig) (driver.PowerLimiter, error) {
		return asus.NewPowerLimiter(c.Envelope()), nil
	})
	// The generic AMD power method: limits straight to the SMU, for machines
	// with no vendor interface (the OXP). Its one stock row names the firmware
	// profile it runs under (Config.Validate requires exactly one).
	device.RegisterPower("amd-smu", func(c device.PowerConfig) (driver.PowerLimiter, error) {
		// ryzen_smu is out of tree: without it the device has no power
		// control, and says how to get one, rather than offering a slider
		// whose every write fails.
		if reason := smuMissing("TDP control"); reason != "" {
			return nil, &device.UnavailableError{Reason: reason}
		}
		profile := ""
		for name := range c.StockPPT {
			profile = name
		}
		return amd.NewSMUPower(c.Envelope(), c.EnvelopeBattery(), profile, linux.OnACPower), nil
	})
	// Generic AMD's opt-in TDP: amd-smu with the limits of the CPU's class
	// (amd/cputable.go) instead of the device file's, held under the
	// firmware profile the file pins. Offered only where the CPU has a class,
	// ryzen_smu is loaded and the administrator granted the mailbox.
	device.RegisterPower("amd-smu-cpu", func(c device.PowerConfig) (driver.PowerLimiter, error) {
		name, err := cpuModelName()
		class, ok := amd.CPUClassFor(name)
		if err != nil || !ok {
			return nil, &device.UnavailableError{Reason: fmt.Sprintf(
				"voltaire has no power-limit range for this CPU (%s); a device file for this machine can give one", name)}
		}
		if reason := smuMissing("TDP control"); reason != "" {
			return nil, &device.UnavailableError{Reason: reason}
		}
		if !smuWritable() {
			return nil, &device.UnavailableError{Reason: genericTDPOptIn}
		}
		env := class.Envelope(c.Envelope(), c.HeldProfile)
		return amd.NewSMUPower(env, env, c.HeldProfile, linux.OnACPower), nil
	})
	// The APU's slow and fast PPT through amdgpu's hwmon (Van Gogh class:
	// the ROG Xbox Ally). Where no amdgpu hwmon carries the slowPPT/fastPPT
	// labels, the device has no power control and says so.
	device.RegisterPower("amdgpu-power-cap", func(c device.PowerConfig) (driver.PowerLimiter, error) {
		if !powerCapAvailable() {
			return nil, &device.UnavailableError{Reason: "the amdgpu driver exposes no slow/fast PPT on this machine (no hwmon labelled slowPPT and fastPPT)"}
		}
		return amd.NewGPUPowerCap(c.Envelope()), nil
	})
	device.RegisterProfiles("platform-profile", func(c device.ProfilesConfig) (driver.ProfileController, error) {
		// asus-wmi notifies its own policy attribute on every profile write
		// and every fan release; the generic driver watches it when told to.
		// A fallback file leaves the names to the kernel; where the firmware
		// offers none there is no profile control, and the device says so.
		if len(c.Names) == 0 && len(linux.KernelProfiles(c.Handler)) == 0 {
			return nil, &device.UnavailableError{Reason: "the firmware offers no power profiles (the kernel has no platform_profile here)"}
		}
		var extra []string
		if c.Handler == "asus-wmi" {
			extra = append(extra, asus.ThrottlePolicyPath())
		}
		return linux.NewProfileController(c.Names, c.Handler, c.Default, c.Labels, extra...), nil
	})
	device.RegisterToggles("asus-armoury", func(c device.TogglesConfig) (driver.Toggles, error) {
		var specs []driver.ToggleSpec
		var hidden []string
		for _, e := range c.Entries {
			if e.Hidden {
				hidden = append(hidden, e.ID)
				continue
			}
			specs = append(specs, driver.ToggleSpec{
				ID: e.ID, Label: e.Label, Description: e.Description, Kind: driver.ToggleBool,
			})
		}
		return asus.NewToggles(specs, hidden)
	})
	device.RegisterBattery("power-supply", func(c device.BatteryConfig) (driver.Battery, error) {
		// charger = "asus-armoury" is the one firmware source; anything else
		// reads the kind from power_supply (Config.Validate refuses others).
		var charger linux.ChargerFunc
		if c.Charger == "asus-armoury" {
			charger = asus.ChargerFromArmoury
		}
		return linux.NewBattery(c.Caps(), charger), nil
	})
	device.RegisterUndervolt("ryzen-smu-co", func(c device.UndervoltConfig) (driver.Undervolter, error) {
		// As for amd-smu power: without the out-of-tree module there is no
		// undervolt control, and the device says how to get one, rather than
		// listing a section every client must then hide (2026-11-17).
		if reason := smuMissing("Undervolting"); reason != "" {
			return nil, &device.UnavailableError{Reason: reason}
		}
		return amd.NewUndervolter(c.Min, c.Max, c.Text()), nil
	})
	// The OneXPlayer controller's vibration strength, through the kernel's
	// hid-oxp driver; USB names which controller.
	device.RegisterRumble("hid-oxp", func(c device.RumbleConfig) (driver.Rumble, error) {
		v, p, err := device.ParseUSB(c.USB)
		if err != nil {
			return nil, err
		}
		return hidoxp.NewRumble(v, p), nil
	})
	// cpufreq's global boost switch: generic Linux, used by every device file.
	device.RegisterCPUBoost("cpufreq", func(device.CPUConfig) (driver.CPUBoost, error) {
		return linux.NewCPUBoost(), nil
	})
	device.RegisterTelemetry("hwmon-rapl", func(c device.TelemetryConfig) (driver.Telemetry, error) {
		return linux.NewTelemetry(c.Info(), linux.TelemetrySources{
			Temp: amd.ReadAPUTemperature,
			GPU:  amd.GPUSource{},
			NPU:  amd.NPUSource{},
		}), nil
	})
	// Lighting and buttons live in their own driver packages (the Aura HID
	// protocol, watched evdev keys, vendor HID reports); this is where they are
	// registered, like every other method.
	device.RegisterLighting("aura-hid", func(c device.LightingConfig) (driver.Lighting, error) {
		cfg := aurahid.Config{Modes: c.Modes, Speeds: c.Speeds, Feature: c.FeatureReports(),
			Protocol: aura.Protocol{DynamicLightingInit: c.SendsDynamicLightingInit(), PowerFlags: c.SendsPowerFlags()}}
		for _, z := range c.Zones {
			v, p, err := z.USBIDs()
			if err != nil {
				return nil, err
			}
			cfg.Zones = append(cfg.Zones, aurahid.Zone{Name: z.Name, Label: z.Label, Vendor: v, Product: p, Byte: uint8(z.Zone)})
		}
		l, err := aurahid.New(cfg)
		var hidden *aurahid.HiddenError
		if errors.As(err, &hidden) {
			return nil, &device.UnavailableError{Reason: hidden.Error()}
		}
		return l, err
	})
	device.RegisterButtons("evdev-key", func(c device.ButtonConfig) (driver.Buttons, error) {
		return withUSBNode(evdevkey.New(c.Device, c.Keycode, c.ID, c.KeyboardNode != ""), c)
	})
	device.RegisterButtons("evdev-chord", func(c device.ButtonConfig) (driver.Buttons, error) {
		return withUSBNode(evdevkey.NewChord(c.Device, c.Keys, c.ID, c.KeyboardNode != ""), c)
	})
	device.RegisterInputPlumberButtons(func() driver.Buttons { return inputplumber.NewButtons() })
	device.RegisterButtons("hidraw-report", func(c device.ButtonConfig) (driver.Buttons, error) {
		v, p, err := c.USBIDs()
		if err != nil || c.Interface == nil {
			return nil, errors.New("hidraw-report needs usb and interface")
		}
		match := make([]hidrawbtn.ByteMatch, 0, len(c.Match))
		for _, m := range c.Match {
			if len(m) != 2 {
				return nil, errors.New("hidraw-report match entries are [offset, value]")
			}
			match = append(match, hidrawbtn.ByteMatch{Offset: m[0], Value: byte(m[1])})
		}
		return hidrawbtn.New(hidrawbtn.Spec{ID: c.ID, Vendor: v, Product: p, Interface: *c.Interface,
			ReportID: c.ReportID, Match: match}), nil
	})
}

// withUSBNode narrows an evdev button to the USB interface its device data
// names, when it names one.
func withUSBNode(b *evdevkey.Buttons, c device.ButtonConfig) (driver.Buttons, error) {
	if c.USB == "" {
		return b, nil
	}
	v, p, err := c.USBIDs()
	if err != nil || c.Interface == nil {
		return nil, errors.New("an evdev button's usb needs interface too")
	}
	return b.WithUSB(evdevkey.USBNode{Vendor: v, Product: p, Interface: *c.Interface}), nil
}
