// Command ec-fans serves voltaire's fans class from a hwmon device that
// takes a curve the way asus_custom_fan_curve does: pwm1_auto_point<N>_temp
// in °C and _pwm in 0–255, and pwm1_enable 1 for the curve, 2 for the
// firmware's own control.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

const points = 8

type fans struct{ dir string } // the hwmon directory

func main() {
	f := &fans{}
	if err := plugin.Serve(&plugin.Plugin{ID: "ec-fans", Init: f.init, Fans: f}); err != nil {
		log.Fatal(err)
	}
}

func (f *fans) init(hello plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
	name, _ := hello.Classes[plugin.ClassFans].Params["hwmon"].(string)
	dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, d := range dirs {
		if b, err := os.ReadFile(d + "/name"); err == nil && strings.TrimSpace(string(b)) == name {
			f.dir = d
		}
	}
	if name == "" || f.dir == "" {
		return plugin.Describe{Unavailable: map[string]string{
			plugin.ClassFans: fmt.Sprintf("no hwmon device named %q (is its driver loaded?)", name),
		}}, nil
	}
	return plugin.Describe{Fans: &plugin.FanShape{Points: points, PWMMax: 255, Labels: []string{"Fan"}}}, nil
}

func (f *fans) read(attr string) (int, error) {
	b, err := os.ReadFile(f.dir + "/" + attr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func (f *fans) write(attr string, v int) error {
	return os.WriteFile(f.dir+"/"+attr, []byte(strconv.Itoa(v)), 0o644)
}

func (f *fans) RPM() ([]int, error) {
	v, err := f.read("fan1_input")
	return []int{v}, err
}

func (f *fans) Mode() (plugin.FanMode, error) {
	switch v, err := f.read("pwm1_enable"); {
	case err != nil:
		return plugin.FanModeUnknown, err
	case v == 1:
		return plugin.FanModeCustom, nil
	case v == 2:
		return plugin.FanModeAuto, nil
	}
	return plugin.FanModeUnknown, nil
}

// ApplyCurve writes the points, turns the curve on, and reads it back: a
// curve the controller dropped is an error, not a success.
func (f *fans) ApplyCurve(pts []plugin.FanCurvePoint) error {
	for i, p := range pts {
		n := strconv.Itoa(i + 1)
		if err := f.write("pwm1_auto_point"+n+"_temp", p.Temp); err != nil {
			return err
		}
		if err := f.write("pwm1_auto_point"+n+"_pwm", p.PWM); err != nil {
			return err
		}
	}
	if err := f.write("pwm1_enable", 1); err != nil {
		return err
	}
	live, err := f.LiveCurve()
	if err != nil {
		return err
	}
	for i := range pts {
		if live[i] != pts[i] {
			return fmt.Errorf("point %d reads %v after writing %v", i+1, live[i], pts[i])
		}
	}
	return nil
}

func (f *fans) LiveCurve() ([]plugin.FanCurvePoint, error) {
	out := make([]plugin.FanCurvePoint, points)
	for i := range out {
		n := strconv.Itoa(i + 1)
		var err error
		if out[i].Temp, err = f.read("pwm1_auto_point" + n + "_temp"); err != nil {
			return nil, err
		}
		if out[i].PWM, err = f.read("pwm1_auto_point" + n + "_pwm"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Release hands the fans back to the firmware, and checks it took.
func (f *fans) Release() error {
	if err := f.write("pwm1_enable", 2); err != nil {
		return err
	}
	if m, err := f.Mode(); err == nil && m != plugin.FanModeAuto {
		return fmt.Errorf("pwm1_enable did not go back to the firmware (mode %d)", m)
	}
	return nil
}
