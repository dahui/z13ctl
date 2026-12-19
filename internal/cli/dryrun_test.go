package cli_test

import (
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/aura"
	"github.com/voltaire-app/voltaire/v2/internal/cli"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/safety"
)

// z13Env returns the Z13 power envelope from the embedded device data — the
// same envelope cmd/ hands these functions from the assembled device.
func z13Env(t *testing.T) driver.PowerEnvelope {
	t.Helper()
	configs, err := device.Configs()
	if err != nil {
		t.Fatalf("device.Configs: %v", err)
	}
	for _, c := range configs {
		if c.Device.ID == "asus-rog-flow-z13-2025" {
			return c.Power.Envelope()
		}
	}
	t.Fatal("Z13 device file not found")
	return driver.PowerEnvelope{}
}

// floorMin is the envelope's floor-curve bottom, the value the no-curve dry
// run prints.
func floorMin(t *testing.T) int {
	t.Helper()
	return z13Env(t).FloorCurve[0].PWM
}

// captureStdout redirects os.Stdout to a pipe, calls f, restores stdout,
// and returns all bytes written during f's execution.
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	f()
	_ = w.Close()
	os.Stdout = orig
	out, err := io.ReadAll(r)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestDryRunBatteryLimit(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunBatteryLimit(80) })

	for _, want := range []string{
		"DRY RUN",
		"charge_control_end_threshold",
		"80",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunBatteryLimit output missing %q", want)
		}
	}
}

func TestDryRunProfile(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunProfile(z13Env(t), z13Profiles, "performance") })

	for _, want := range []string{
		"DRY RUN",
		"profile", // matches both /sys/class/platform-profile/.../profile and /sys/firmware/acpi/platform_profile
		"performance",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunProfile output missing %q", want)
		}
	}
}

// TestDryRunProfileCustomDoesNotClaimAPlatformProfileWrite is the regression
// guard for a long-standing lie: the dry run printed
// `Would write "custom" to /sys/.../profile` for a custom profile, which the
// daemon has never done — custom profiles deliberately leave platform_profile
// to the desktop.
func TestDryRunProfileCustomDoesNotClaimAPlatformProfileWrite(t *testing.T) {
	for _, name := range []string{"custom", "battery-uv"} {
		out := captureStdout(t, func() { cli.DryRunProfile(z13Env(t), z13Profiles, name) })
		if strings.Contains(out, "Would write") {
			t.Errorf("DryRunProfile(%q) claims a sysfs write:\n%s", name, out)
		}
		if !strings.Contains(out, name) {
			t.Errorf("DryRunProfile(%q) does not name the profile:\n%s", name, out)
		}
	}
}

func TestDryRunAutoswitch(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunAutoswitch(true, "balanced", "battery-uv") })
	for _, want := range []string{"DRY RUN", "balanced", "battery-uv"} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunAutoswitch output missing %q:\n%s", want, out)
		}
	}
	// Configuration only: it must not read as having changed the profile.
	if strings.Contains(out, "Would write") {
		t.Errorf("DryRunAutoswitch claims a sysfs write:\n%s", out)
	}

	off := captureStdout(t, func() { cli.DryRunAutoswitch(false, "balanced", "battery-uv") })
	if !strings.Contains(off, "disable") {
		t.Errorf("DryRunAutoswitch(false, ...) does not say it disables autoswitch:\n%s", off)
	}
}

func TestDryRunOff(t *testing.T) {
	out := captureStdout(t, cli.DryRunOff)

	for _, want := range []string{
		"DRY RUN",
		"Init 1",
		"Init 2",
		"Init 3",
		"Init 4",
		"Power OFF",
		"Brightness 0",
		"5DBD0100000000FF", // power-off bytes in hex (terminator 0xFF always present)
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunOff output missing %q", want)
		}
	}
}

func TestDryRunBrightness_Zero(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunBrightness(0) })

	for _, want := range []string{
		"DRY RUN",
		"brightness (level 0)",
		"Power",
		"Brightness",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunBrightness(0) output missing %q", want)
		}
	}
	// Power OFF path: all power bytes zero
	if !strings.Contains(out, "5DBD0100000000") {
		t.Errorf("DryRunBrightness(0): power bytes should be zero")
	}
}

func TestDryRunBrightness_NonZero(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunBrightness(2) })

	for _, want := range []string{
		"DRY RUN",
		"brightness (level 2)",
		"Power",
		"Brightness",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunBrightness(2) output missing %q", want)
		}
	}
	// Power ON path: keyb=FF bar=1F lid=FF rear=FF
	if !strings.Contains(out, "5DBD01FF1FFFFF") {
		t.Errorf("DryRunBrightness(2): power bytes should be ON (FF 1F FF FF)")
	}
}

func TestDryRunApply_Static(t *testing.T) {
	out := captureStdout(t, func() {
		cli.DryRunApply([]uint8{0, 1}, 0xFF, 0x00, 0x00, 0, 0, 0, aura.ModeStatic, aura.SpeedNormal, 3)
	})

	for _, want := range []string{
		"DRY RUN",
		"Init 1",
		"Power ON",
		"Brightness",
		"SetMode z0",
		"SetMode z1",
		"MESSAGE_SET",
		"MESSAGE_APPLY",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunApply static output missing %q", want)
		}
	}
}

func TestDryRunApply_Breathe(t *testing.T) {
	// Breathe with non-zero primary color → randFlag = 0x01
	out := captureStdout(t, func() {
		cli.DryRunApply([]uint8{0, 1}, 0xFF, 0x00, 0x00, 0x00, 0x00, 0xFF, aura.ModeBreathe, aura.SpeedSlow, 2)
	})

	if !strings.Contains(out, "DRY RUN") {
		t.Error("DryRunApply breathe: missing DRY RUN header")
	}
	if !strings.Contains(out, "SetMode z0") {
		t.Error("DryRunApply breathe: missing SetMode z0")
	}
}

// fakeCurveDir stands in for the curve hwmon: the dry runs take the
// directory and channels as arguments so these tests never read the machine's.
const fakeCurveDir = "/sys/class/hwmon/hwmon9"

func TestDryRunFanCurve(t *testing.T) {
	points := []api.FanCurvePoint{
		{Temp: 48, PWM: 2}, {Temp: 53, PWM: 22}, {Temp: 57, PWM: 30}, {Temp: 60, PWM: 43},
		{Temp: 63, PWM: 56}, {Temp: 65, PWM: 68}, {Temp: 70, PWM: 89}, {Temp: 76, PWM: 102},
	}
	out := captureStdout(t, func() { cli.DryRunFanCurve(fakeCurveDir, []int{1, 2}, points) })

	for _, want := range []string{
		"DRY RUN",
		"pwm1_auto_point1_temp",
		"pwm1_auto_point8_pwm",
		"pwm2_auto_point1_temp",
		"pwm2_auto_point8_pwm",
		"48",
		"102",
		"custom",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunFanCurve output missing %q", want)
		}
	}
}

func TestDryRunFanCurveReset(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunFanCurveReset(fakeCurveDir, []int{1, 2}) })

	for _, want := range []string{
		"DRY RUN",
		"pwm1_enable",
		"pwm2_enable",
		"auto",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunFanCurveReset output missing %q", want)
		}
	}
}

// tdpAt is a unified request, resolved the way the CLI resolves one before the
// dry run (APU/Platform sPPT follow PL2).
func tdpAt(watts, pl1, pl2, pl3 int) api.TDPState { return safety.TDPStateFor(watts, pl1, pl2, pl3) }

func TestDryRunTdp(t *testing.T) {
	// The plan is passed in: the dry run prints the writes it is given rather
	// than discovering the interface, which would depend on this machine.
	plan := []string{
		"write 30 to /fw/ppt_pl1_spl/current_value",
		"write 32 to /fw/ppt_pl2_sppt/current_value",
		"write 45 to /fw/ppt_pl3_fppt/current_value",
	}
	out := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(30, 0, 32, 45), false, nil, plan) })

	for _, want := range []string{
		"DRY RUN",
		"Would write 30 to /fw/ppt_pl1_spl/current_value",
		"Would write 32 to /fw/ppt_pl2_sppt/current_value",
		"Would write 45 to /fw/ppt_pl3_fppt/current_value",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunTdp output missing %q", want)
		}
	}
	if strings.Contains(out, "full speed") {
		t.Error("DryRunTdp(50W) should not mention full speed")
	}
}

// TestDryRunTdp_HighSustained pins the dry run against what ApplyTDPSafely
// actually does. The old expectation here was "full speed", which the real path
// has never done — it writes the 50% floor curve with pwm_enable=1. A dry run
// that describes an operation the tool does not perform is worse than none.
func TestDryRunTdp_HighSustained(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(80, 0, 0, 0), true, nil, nil) })

	// Reference the envelope rather than the number: the floor has moved once
	// already (80% -> 50%) and these assertions should not need revisiting.
	floor := strconv.Itoa(floorMin(t))
	for _, want := range []string{floor, "pwm", "not applied at all"} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunTdp(80W) output missing %q; got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "full speed") {
		t.Error("DryRunTdp must not claim full speed — the real path writes the 50% floor curve")
	}
}

// TestDryRunTdp_FanFloorIgnoresForce: the floor depends on the sustained limit,
// not on --force. The old code only mentioned fans when --force was passed.
func TestDryRunTdp_FanFloorIgnoresForce(t *testing.T) {
	forced := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(80, 0, 0, 0), true, nil, nil) })
	unforced := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(80, 0, 0, 0), false, nil, nil) })

	floor := strconv.Itoa(floorMin(t))
	if !strings.Contains(unforced, floor) {
		t.Errorf("DryRunTdp(80W, no force) omitted the fan floor; got:\n%s", unforced)
	}
	if strings.Contains(forced, floor) != strings.Contains(unforced, floor) {
		t.Error("the fan floor must not depend on --force")
	}
}

// TestDryRunTdp_BurstAboveSafeMaxKeepsFansAlone: a burst limit over the safe max
// does not trigger the floor — only the sustained limit does. The old condition
// fired on pl2/pl3 as well.
func TestDryRunTdp_BurstAboveSafeMaxKeepsFansAlone(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(50, 50, 90, 90), true, nil, nil) })

	if strings.Contains(out, strconv.Itoa(floorMin(t))) || strings.Contains(out, "fan") {
		t.Errorf("burst limits above the safe max must not imply a fan change; got:\n%s", out)
	}
}

func TestDryRunTdp_PLOverrides(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(50, 45, 55, 60), false, nil, nil) })

	if !strings.Contains(out, "45") {
		t.Error("DryRunTdp PL overrides: missing pl1=45")
	}
	if !strings.Contains(out, "55") {
		t.Error("DryRunTdp PL overrides: missing pl2=55")
	}
	if !strings.Contains(out, "60") {
		t.Error("DryRunTdp PL overrides: missing pl3=60")
	}
}

func TestDryRunTdpReset(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunTdpReset(z13Env(t), "balanced") })

	for _, want := range []string{
		"DRY RUN",
		"fan curves",
		"balanced",
		"Curve Optimizer", // a stock profile clears the undervolt
		"stock PPT",       // lowers a high limit before the fans are released
	} {
		if !strings.Contains(out, want) {
			t.Errorf("DryRunTdpReset output missing %q; got:\n%s", want, out)
		}
	}
	// Power comes down before the fans are released.
	if strings.Index(out, "stock PPT") > strings.Index(out, "fan curves to auto") {
		t.Error("dry run shows fans released before the limit is lowered")
	}
}

// TestDryRunUndervoltZeroIsNotANoOp: an offset of 0 encodes identically to a
// reset, so "--set 0" clears an active undervolt. The dry run used to say "No
// changes", which is the opposite of what the command does.
func TestDryRunUndervoltZeroIsNotANoOp(t *testing.T) {
	out := captureStdout(t, func() { cli.DryRunUndervolt("MP1 cmd 0x4C (Strix Halo)", 0) })

	if strings.Contains(out, "No changes") {
		t.Error("DryRunUndervolt(0) claims no changes, but the command clears any active undervolt")
	}
	if !strings.Contains(out, "0x4C") {
		t.Errorf("DryRunUndervolt(0) should show the SMU command it sends; got:\n%s", out)
	}
}

func TestDryRunApply_ZeroColor_RandomFlag(t *testing.T) {
	// Zero primary color → randFlag = 0xFF (random color mode)
	out := captureStdout(t, func() {
		cli.DryRunApply([]uint8{0, 1}, 0, 0, 0, 0, 0, 0, aura.ModeCycle, aura.SpeedFast, 1)
	})

	if !strings.Contains(out, "DRY RUN") {
		t.Error("DryRunApply zero-color: missing DRY RUN header")
	}
	// randFlag 0xFF should appear in the SetMode packet hex
	if !strings.Contains(out, "FF") {
		t.Error("DryRunApply zero-color: expected FF (randFlag) in output")
	}
}

// TestDryRunTdp_HighSustainedWithLiveCurve covers the two branches that were
// unreachable from this test package while DryRunTdp read the fan mode itself.
//
// Passing the curve in is what makes them testable, and their absence was not
// harmless: only the no-curve branch prints the floor's bottom PWM, so
// TestDryRunTdp_HighSustained passed only while the developer's machine happened
// to be on firmware auto. With a custom curve live it asserted on a string the
// output never contains.
//
// No t.Parallel: these redirect os.Stdout, which is process-global.
func TestDryRunTdp_HighSustainedWithLiveCurve(t *testing.T) {
	flat := func(pwm int) []api.FanCurvePoint {
		points := make([]api.FanCurvePoint, 8)
		for i := range points {
			points[i] = api.FanCurvePoint{Temp: 30 + i*10, PWM: pwm}
		}
		return points
	}

	// A curve flat at the floor's bottom still dips under the ramp above 40 °C,
	// so the floor raises it — the case the scalar-minimum rule used to wave
	// through.
	raised := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(80, 0, 0, 0), true, flat(floorMin(t)), nil) })
	if !strings.Contains(raised, "raise") {
		t.Errorf("a curve flat at the floor's bottom must be described as raised; got:\n%s", raised)
	}
	if strings.Contains(raised, "unchanged") {
		t.Errorf("a curve the ramp raises must not be described as unchanged; got:\n%s", raised)
	}

	// A curve at 100% everywhere is above the ramp at every temperature and must
	// be reported as kept exactly as drawn.
	kept := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(80, 0, 0, 0), true, flat(255), nil) })
	if !strings.Contains(kept, "unchanged") {
		t.Errorf("a curve above the ramp everywhere must be described as unchanged; got:\n%s", kept)
	}
	if strings.Contains(kept, "raise") {
		t.Errorf("a curve above the ramp everywhere must not be described as raised; got:\n%s", kept)
	}

	// And the no-curve case still names the floor, which is what the older test
	// was really pinning.
	none := captureStdout(t, func() { cli.DryRunTdp(z13Env(t), tdpAt(80, 0, 0, 0), true, nil, nil) })
	if !strings.Contains(none, strconv.Itoa(floorMin(t))) {
		t.Errorf("with no curve to keep the floor value must be named; got:\n%s", none)
	}
}

// z13Profiles is the Z13's firmware profile list, as its device data declares it.
var z13Profiles = []string{"quiet", "balanced", "performance"}
