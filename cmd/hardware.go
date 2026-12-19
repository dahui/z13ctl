package cmd

// hardware.go — how CLI commands reach the assembled device. Validation limits
// (the power envelope, undervolt bounds) come from it on every path; hardware
// I/O goes through it only on the no-daemon fallbacks and the --get reads that
// deliberately bypass daemon state.
//
// The matching policy is the daemon's: an AMD machine no device file
// describes gets generic-amd, and a machine nothing matches is refused with
// device.ErrUnknownDevice (main exits 78 on it). A failed assembly is a build
// defect (a device file naming a factory this binary does not register) and
// errors the command.

import (
	"fmt"
	"github.com/voltaire-app/voltaire/v2/internal/safety"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

var (
	hwOnce   sync.Once
	hwDev    *device.Device
	hwConfig device.Config // the device data hwDev was assembled from
	hwErr    error
)

// hardware returns this machine's assembled device, assembling it on first
// use. Assembly is cheap and pure — DMI is read, but no driver touches
// hardware until a method runs — so commands may call this before deciding
// whether the daemon will handle the operation.
func hardware() (*device.Device, error) {
	hwOnce.Do(func() {
		// The plugins' device files too, so the CLI describes the machine
		// the daemon does. What cannot be used the daemon logs; here it
		// would only repeat on every command.
		cat, _, _, err := plugin.Catalog(plugin.PackagedDir, plugin.UserDir(), device.UserDir())
		if err != nil {
			hwErr = err
			return
		}
		c, err := cat.Match()
		// A running daemon decides which file describes this machine (its
		// --machine, as setup's names the same hardware under another
		// name): describe that one, so validation and status agree with it.
		if handled, info, dErr := api.SendDeviceGet(); handled && dErr == nil && info != nil &&
			info.ID != "" && (err != nil || info.ID != c.Device.ID) {
			if dc, bErr := cat.ByID(info.ID); bErr == nil {
				c, err = dc, nil
			}
		}
		if err != nil {
			hwErr = err
			return
		}
		if c.Device.Fallback {
			// Once per process: why most controls are missing.
			fmt.Fprintf(os.Stderr, "note: no device file for this machine; using %s\n", c.Device.Name)
		}
		hwConfig = c
		hwDev, hwErr = device.AssembleForSession(c, device.GamingMode, nil)
	})
	return hwDev, hwErr
}

// envOf returns hw's power envelope, or a zero envelope when the device has no
// power limit control. For dry-run display, which wants the numbers a real run
// would use but must not fail where the real path merely prints zeros.
func envOf(hw *device.Device) driver.PowerEnvelope {
	if hw == nil || hw.Power == nil {
		return driver.PowerEnvelope{}
	}
	return hw.Power.Envelope()
}

// powerEnvFor returns the power envelope to validate and describe a CLI
// request against. With a daemon running it is the daemon's (device-get): on
// asus-armoury a read of the kernel's bounds is a live ACPI call, and the daemon
// serves a cached envelope rather than make one while the EC is not answering —
// the CLI reading the bounds itself would walk into the stalled EC the daemon is
// avoiding. With no daemon there is no latch to honour, and the driver is asked.
func powerEnvFor(hw *device.Device) driver.PowerEnvelope {
	envCache.Lock()
	defer envCache.Unlock()
	if envCache.ok && time.Since(envCache.at) < envCacheTTL {
		return envCache.env
	}
	if handled, info, err := api.SendDeviceGet(); handled && err == nil && info != nil && info.Power != nil {
		envCache.env, envCache.at, envCache.ok = envFromInfo(info.Power), time.Now(), true
		return envCache.env
	}
	return envOf(hw)
}

// envCache keeps powerEnvFor's device-get for envCacheTTL, so status --watch
// does not refetch the document every frame. The ranges can move (asus-armoury
// keeps one table per power source), so it expires, as the daemon's own
// envelope cache does.
var envCache struct {
	sync.Mutex
	env driver.PowerEnvelope
	at  time.Time
	ok  bool
}

const envCacheTTL = 30 * time.Second

// envFromInfo is the envelope a device-get document describes.
func envFromInfo(p *api.PowerInfo) driver.PowerEnvelope {
	env := driver.PowerEnvelope{
		TDPMin:          p.TDPMin,
		TDPMaxSafe:      p.TDPMaxSafe,
		TDPMaxForced:    p.TDPMaxForced,
		Interface:       p.Interface,
		FloorCurve:      append([]api.FanCurvePoint(nil), p.FloorCurve...),
		StockProfilePPT: p.StockProfilePPT,
	}
	if p.PL2 != nil {
		env.PL2 = driver.PowerRange{Min: p.PL2.Min, Max: p.PL2.Max}
	}
	if p.PL3 != nil {
		env.PL3 = driver.PowerRange{Min: p.PL3.Min, Max: p.PL3.Max}
	}
	for _, l := range p.Limits {
		env.Limits = append(env.Limits, driver.PowerLimitSpec{ID: l.ID, Label: l.Label, Description: l.Description})
	}
	return env
}

// powerLimitsOf is the limits a user may set on this device, in its order and
// with its names. An envelope without the list — a daemon older than the
// field — gets the three ids every such daemon took, named by id.
func powerLimitsOf(env driver.PowerEnvelope) []driver.PowerLimitSpec {
	if len(env.Limits) > 0 {
		return env.Limits
	}
	return []driver.PowerLimitSpec{{ID: "pl1", Label: "PL1"}, {ID: "pl2", Label: "PL2"}, {ID: "pl3", Label: "PL3"}}
}

// limitValue is a TDP state's value for a limit id.
func limitValue(t api.TDPState, id string) (int, bool) {
	switch id {
	case "pl1":
		return t.PL1SPL, true
	case "pl2":
		return t.PL2SPPT, true
	case "pl3":
		return t.FPPT, true
	}
	return 0, false
}

// limitRange is the range the envelope accepts for a limit id.
func limitRange(env driver.PowerEnvelope, id string) (lo, hi int, ok bool) {
	switch id {
	case "pl1":
		return env.TDPMin, env.TDPMaxForced, true
	case "pl2":
		r := safety.PL2Range(env)
		return r.Min, r.Max, true
	case "pl3":
		r := safety.PL3Range(env)
		return r.Min, r.Max, true
	}
	return 0, 0, false
}

// tdpSummary is the one-line form of a TDP state status prints: each limit
// the device lets a user set, "52W (PL1) / 71W (PL2) / 70W (PL3)" on the Z13.
func tdpSummary(env driver.PowerEnvelope, t api.TDPState) string {
	var parts []string
	for _, l := range powerLimitsOf(env) {
		if v, ok := limitValue(t, l.ID); ok {
			parts = append(parts, fmt.Sprintf("%dW (%s)", v, strings.ToUpper(l.ID)))
		}
	}
	return strings.Join(parts, " / ")
}

// stockRowFor returns the firmware profile whose stock row stands for the
// power limits while profile is active, or "" when the limits shown are the
// hardware's (a custom profile, or one the device has no row for). It mirrors
// the daemon's displayTDP: on a firmware profile the readback is not the limit
// in force (safety.Engine.ReadDisplayed), and the row follows platform_profile
// when something switched it behind the daemon's back.
func stockRowFor(hw *device.Device, env driver.PowerEnvelope, profile string) string {
	if _, ok := env.StockProfilePPT[profile]; !ok {
		return ""
	}
	if p := readCurrentProfile(hw); p != profile {
		if _, ok := env.StockProfilePPT[p]; ok {
			return p
		}
	}
	return profile
}

// sliderStock refines stockRowFor on a slider device (power.slider), where a
// firmware profile's limits are the user's TDP setting whenever one is
// remembered: the row is named only while the limits shown still equal it —
// before anything was set, or after a reset.
func sliderStock(hw *device.Device, env driver.PowerEnvelope, stock string, tdp api.TDPState) string {
	if stock == "" || !hw.PowerSlider {
		return stock
	}
	row := env.StockProfilePPT[stock]
	if tdp.PL1SPL == row.PL1SPL && tdp.PL2SPPT == row.PL2SPPT && tdp.FPPT == row.FPPT {
		return stock
	}
	return ""
}

// inCustomProfileForTDP reports whether profile names a custom profile rather
// than one of the device's firmware profiles (which all have stock rows).
func inCustomProfileForTDP(profile string, env driver.PowerEnvelope) bool {
	_, firmware := env.StockProfilePPT[profile]
	return !firmware
}

// undervoltShortLabel is the device's compact name for its undervolt offset
// ("CO" for AMD's Curve Optimizer), for one-line summaries.
func undervoltShortLabel() string {
	if hw, err := hardware(); err == nil && hw.Undervolt != nil {
		if d, ok := hw.Undervolt.(driver.UndervoltDescriber); ok {
			if t := d.Text(); t.ShortLabel != "" {
				return t.ShortLabel
			}
		}
	}
	return "undervolt"
}

// liveFanCurve returns the fan curve currently in force, or nil when there is
// none — no fan control, fans not in custom mode, or an unreadable curve. The
// mode gate matters: the curve registers survive a release on the Z13, so
// LiveCurve alone reports a curve that is not running.
func liveFanCurve(hw *device.Device) []api.FanCurvePoint {
	if hw.Fans == nil {
		return nil
	}
	if mode, err := hw.Fans.ReadMode(); err != nil || mode != driver.FanModeCustom {
		return nil
	}
	c, err := hw.Fans.LiveCurve()
	if err != nil {
		return nil
	}
	return c
}

// hwmonPWMMax is the hwmon pwm ABI's ceiling — the interface's range, not a
// device property — and is used only when a device declares no fan shape.
const hwmonPWMMax = 255

// fanPWMMax is the device's PWM ceiling, for turning a PWM into a percentage
// in output. It comes from the fan shape the device data declares.
func fanPWMMax(hw *device.Device) int {
	if hw != nil && hw.Fans != nil {
		if m := hw.Fans.Shape().PWMMax; m > 0 {
			return m
		}
	}
	return hwmonPWMMax
}

// pwmPercent is pwm as a rounded percentage of pwmMax — rounded, as the GUI
// rounds, so a floor of 127 reads as the 50% it was chosen to be.
func pwmPercent(pwm, pwmMax int) int {
	return (pwm*100 + pwmMax/2) / pwmMax
}

// liveReadings are the values status and fancurve --get show that, on the
// device, come from the embedded controller: fan RPM over asus-wmi, battery
// and AC through ACPI (_BST, _PSR). Temperature rides along so a report is
// sourced consistently.
type liveReadings struct {
	TempC     int // 0 = not available
	RPM       []int
	OnAC      bool
	ACKnown   bool
	Charger   driver.Charger // which input supplies the machine; ChargerUnknown = cannot say
	Capacity  int            // percent; 0 = not available
	Limit     int            // charge limit percent; 0 = not available
	ViaDaemon bool
}

// readLive takes the EC-backed readings from the daemon when one is running,
// and reads hardware only when none is.
//
// The daemon gates every EC read on its wedged-EC latch: a read into an
// embedded controller that has stopped answering after a resume blocks in
// ACPI holding the global lock, and the machine hard-locks (PR #26 — the
// trace's lock holder was a *reader*). A CLI that read sysfs itself while a
// daemon was up would walk around that gate, and status --watch would do it
// every second. So with a daemon running, whatever get-state omits is shown
// as unavailable rather than read here.
//
// up says whether a daemon answered at all; st is its get-state reply, nil
// when it answered with an error. A daemon that is up is guarding the EC
// whether or not this reply was usable, so hardware is read only when !up.
func readLive(hw *device.Device, st *api.State, up bool) liveReadings {
	if up && st == nil {
		return liveReadings{ViaDaemon: true}
	}
	if st != nil {
		r := liveReadings{
			TempC:     st.Temperature,
			RPM:       st.RPM,
			OnAC:      st.OnAC,
			ACKnown:   st.SourceKnown,
			Charger:   driver.Charger(st.Charger),
			Capacity:  st.BatteryLevel,
			Limit:     st.Battery,
			ViaDaemon: true,
		}
		// A daemon older than the RPM slice reports fan 1 alone.
		if len(r.RPM) == 0 && st.FanRPM > 0 {
			r.RPM = []int{st.FanRPM}
		}
		return r
	}

	var r liveReadings
	if hw.Telemetry != nil {
		if s, err := hw.Telemetry.Sample(); err == nil {
			r.TempC = s.TempC
		}
	}
	if hw.Fans != nil {
		if rpms, err := hw.Fans.ReadRPM(); err == nil {
			r.RPM = rpms
		}
	}
	if hw.Battery != nil {
		if bs, err := hw.Battery.Status(); err == nil {
			r.OnAC, r.ACKnown, r.Capacity = bs.OnAC, bs.ACKnown, bs.Capacity
			r.Charger = bs.Charger
		}
		if limit, err := hw.Battery.ChargeLimit(); err == nil {
			r.Limit = limit
		}
	}
	return r
}

// daemonState asks the running daemon for get-state. up is false only when no
// daemon answered; st is nil when one did but the reply was an error.
func daemonState() (st *api.State, up bool) {
	handled, st, err := api.SendGetState()
	if !handled {
		return nil, false
	}
	if err != nil {
		return nil, true
	}
	return st, true
}

// powerSourceText is status's power-source word: "battery", or "AC" with the
// input named when the device can tell its inputs apart ("AC via USB-C").
// The input is named only on AC and only for a kind this build knows: on
// battery there is no charger to name, and naming an unrecognised kind wrongly
// is worse than saying nothing.
func powerSourceText(onAC bool, c driver.Charger) string {
	if !onAC {
		return "battery"
	}
	switch c {
	case driver.ChargerAdapter:
		return "AC via adapter"
	case driver.ChargerUSBC:
		return "AC via USB-C"
	}
	return "AC"
}

// formatRPM shows every fan the device reports, in its order.
func formatRPM(rpms []int) string {
	if len(rpms) == 0 {
		return "N/A"
	}
	parts := make([]string, len(rpms))
	for i, v := range rpms {
		parts[i] = strconv.Itoa(v)
	}
	return strings.Join(parts, " / ") + " RPM"
}

// firmwareProfiles is the firmware profiles the device offers, nil when it has
// no profile control. Reading it lists the handler's choices — a cached
// kernel value, never an EC call.
func firmwareProfiles(hw *device.Device) []string {
	if hw == nil || hw.Profiles == nil {
		return nil
	}
	return hw.Profiles.Names()
}

// firmwareProfilesOrNone is firmwareProfiles for output: the local device's
// list, or a single "none" when there is no device or no profile control.
func firmwareProfilesOrNone() []string {
	hw, err := hardware()
	if names := firmwareProfiles(hw); err == nil && len(names) > 0 {
		return names
	}
	return []string{"none"}
}

// landingProfileName names the firmware profile a reset lands on, for output
// after the daemon performed it: the device's default, read from the same
// device data the daemon uses.
func landingProfileName() string {
	if hw, err := hardware(); err == nil {
		if d := defaultProfile(hw); d != "" {
			return d
		}
	}
	return "default"
}

// defaultProfile is the device's reset landing profile, "" with no profile
// control or no default.
func defaultProfile(hw *device.Device) string {
	if hw == nil || hw.Profiles == nil {
		return ""
	}
	return hw.Profiles.Default()
}

// withSetupHint wraps a direct (no-daemon) write's error with the remedy: the
// usual cause is a machine that has not run setup, so the attribute is still
// root's.
func withSetupHint(what string, err error) error {
	return fmt.Errorf("%s: %w\n  (run 'sudo voltaire setup' to enable non-root access)", what, err)
}
