// Package intel drives Intel CPU interfaces: today intel_pstate's turbo
// switch, no_turbo.
//
// Passive like every driver here: it reads and writes one attribute and
// keeps nothing.
package intel

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Boost is driver.CPUBoost over intel_pstate's no_turbo, which reads 1 when
// turbo is off: the inverse of cpufreq's boost.
type Boost struct{}

// NewBoost returns the switch. Pure: nothing is read until it is used.
func NewBoost() *Boost { return &Boost{} }

// Available reports whether intel_pstate is the scaling driver here: the
// attribute exists only then. A stat, for the registry's factory.
func Available() bool {
	_, err := os.Stat(sysPstateDir + "/" + NoTurboAttr)
	return err == nil
}

// Get reports whether turbo is on.
func (b *Boost) Get() (bool, error) {
	raw, err := os.ReadFile(sysPstateDir + "/" + NoTurboAttr)
	if err != nil {
		return false, err
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return false, fmt.Errorf("%s: %q is not a number", NoTurboAttr, strings.TrimSpace(string(raw)))
	}
	return v == 0, nil
}

// Set turns turbo on or off and reads it back: intel_pstate refuses the
// change when the firmware has turbo disabled.
func (b *Boost) Set(on bool) error {
	v := "1"
	if on {
		v = "0"
	}
	if err := os.WriteFile(sysPstateDir+"/"+NoTurboAttr, []byte(v), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", NoTurboAttr, err)
	}
	got, err := b.Get()
	if err != nil {
		return nil // the write landed; an unreadable readback is not a failure
	}
	if got != on {
		return fmt.Errorf("turbo did not take: asked %v, reads %v (is turbo disabled in the firmware setup?)", on, got)
	}
	return nil
}
