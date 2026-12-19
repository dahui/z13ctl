package cmd

import (
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

func TestFeatureListText(t *testing.T) {
	core := []api.ToggleInfo{{ID: "boot_sound", Kind: "bool", Label: "POST boot sound"}}
	if got := featureListText(core); strings.Contains(got, "Firmware") || !strings.Contains(got, "boot_sound") {
		t.Errorf("ungrouped list:\n%s", got)
	}
	got := featureListText(append(core,
		api.ToggleInfo{ID: "p.epp", Kind: "choice", Label: "Energy preference", Group: "CPU", Tunable: true,
			Choices: []api.ToggleChoice{{Value: 0, Label: "Performance"}, {Value: 1, Label: "Balanced"}}},
		api.ToggleInfo{ID: "p.min", Kind: "range", Label: "Minimum", Group: "CPU", Min: 400, Max: 3000, Step: 100, Unit: "MHz"},
		api.ToggleInfo{ID: "p.mode", Kind: "choice", Label: "Mode", Group: "CPU", ReadOnly: true,
			Choices: []api.ToggleChoice{{Value: 0, Label: "Active"}}},
	))
	for _, want := range []string{
		"Firmware\n  boot_sound",
		"CPU\n  p.epp",
		"Energy preference: 0 Performance, 1 Balanced (a profile can carry it)",
		"Minimum: from 400 to 3000 in steps of 100 MHz",
		"read-only Mode\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("list lacks %q:\n%s", want, got)
		}
	}
}

func TestToggleValueTakesAChoiceLabel(t *testing.T) {
	spec := driver.ToggleSpec{ID: "p.epp", Kind: driver.ToggleChoice,
		Choices: []driver.ToggleChoiceValue{{Value: 0, Label: "Performance"}, {Value: 3, Label: "Power saver"}}}
	for in, want := range map[string]int{"3": 3, "power saver": 3, " Performance ": 0} {
		if v, err := toggleValue(spec, in); err != nil || v != want {
			t.Errorf("toggleValue(%q) = %d, %v; want %d", in, v, err, want)
		}
	}
	if _, err := toggleValue(spec, "turbo"); err == nil || !strings.Contains(err.Error(), "Power saver") {
		t.Errorf("an unknown label: %v", err)
	}
	if _, err := toggleValue(driver.ToggleSpec{ID: "b", Kind: driver.ToggleBool}, "on"); err == nil {
		t.Error("a bool took a word")
	}
}
