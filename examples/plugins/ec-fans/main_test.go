package main

// main_test.go — the fans handler on a fake hwmon directory: a curve is
// written, turned on and read back, and a release hands the fans back.

import (
	"os"
	"strconv"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

func fakeHwmon(t *testing.T) *fans {
	t.Helper()
	dir := t.TempDir()
	put := func(name string, v int) {
		if err := os.WriteFile(dir+"/"+name, []byte(strconv.Itoa(v)+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("pwm1_enable", 2)
	put("fan1_input", 3100)
	for i := 1; i <= points; i++ {
		put("pwm1_auto_point"+strconv.Itoa(i)+"_temp", 0)
		put("pwm1_auto_point"+strconv.Itoa(i)+"_pwm", 0)
	}
	return &fans{dir: dir}
}

func TestApplyThenRelease(t *testing.T) {
	f := fakeHwmon(t)
	curve := make([]plugin.FanCurvePoint, points)
	for i := range curve {
		curve[i] = plugin.FanCurvePoint{Temp: 30 + 10*i, PWM: 40 + 30*i}
	}
	if err := f.ApplyCurve(curve); err != nil {
		t.Fatal(err)
	}
	if m, err := f.Mode(); err != nil || m != plugin.FanModeCustom {
		t.Errorf("mode after apply = %v, %v; want custom", m, err)
	}
	live, err := f.LiveCurve()
	if err != nil || live[points-1] != curve[points-1] {
		t.Errorf("live curve = %v, %v; want what was written", live, err)
	}
	if rpm, err := f.RPM(); err != nil || len(rpm) != 1 || rpm[0] != 3100 {
		t.Errorf("RPM = %v, %v", rpm, err)
	}
	if err := f.Release(); err != nil {
		t.Fatal(err)
	}
	if m, _ := f.Mode(); m != plugin.FanModeAuto {
		t.Errorf("mode after release = %v, want the firmware's", m)
	}
}

func TestApplyFailsWithoutTheHwmon(t *testing.T) {
	f := &fans{dir: t.TempDir() + "/gone"}
	if err := f.ApplyCurve(make([]plugin.FanCurvePoint, points)); err == nil {
		t.Error("a curve applied to no device")
	}
}
