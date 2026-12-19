// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package profileui

import (
	"maps"
	"slices"
	"testing"

	"github.com/dahui/voltaire/api/v2"
)

func controlsDoc() *api.DeviceInfo {
	return &api.DeviceInfo{Toggles: []api.ToggleInfo{
		{ID: "boot_sound", Kind: api.ToggleKindBool},
		{ID: "p.epp", Label: "Energy preference", Kind: api.ToggleKindChoice, Tunable: true,
			Choices: []api.ToggleChoice{{Value: 0, Label: "Performance"}, {Value: 1, Label: "Balanced"}}},
		{ID: "p.mode", Kind: api.ToggleKindChoice, Tunable: true, ReadOnly: true,
			Choices: []api.ToggleChoice{{Value: 0, Label: "Active"}}},
		{ID: "p.min", Kind: api.ToggleKindRange, Tunable: true, Min: 400, Max: 3000, Step: 100, Unit: "MHz"},
	}}
}

func TestControlsAreTheWritableTunables(t *testing.T) {
	var ids []string
	for _, r := range Controls(controlsDoc()) {
		ids = append(ids, r.ID)
	}
	if !slices.Equal(ids, []string{"p.epp", "p.min"}) {
		t.Errorf("controls %v", ids)
	}
	if Controls(nil) != nil {
		t.Error("a nil document offered controls")
	}
}

func TestNotSetLabelNamesWhatStays(t *testing.T) {
	rows := Controls(controlsDoc())
	st := &api.State{Features: map[string]int{"p.epp": 1, "p.min": 1400}}
	if got := NotSetLabel(rows[0], st); got != "Not set (now Balanced)" {
		t.Errorf("choice: %q", got)
	}
	if got := NotSetLabel(rows[1], st); got != "Not set (now 1400 MHz)" {
		t.Errorf("range: %q", got)
	}
	if got := NotSetLabel(rows[0], &api.State{}); got != NotSet {
		t.Errorf("unread: %q", got)
	}
}

func TestControlEdits(t *testing.T) {
	base := map[string]int{"a": 1, "b": 2, "c": 3}
	now := map[string]int{"a": 1, "b": 5, "d": 4}
	set, reset := ControlEdits(base, now)
	if !maps.Equal(set, map[string]int{"b": 5, "d": 4}) || !slices.Equal(reset, []string{"c"}) {
		t.Errorf("set %v reset %v", set, reset)
	}
	if !ControlsDirty(base, now) || ControlsDirty(base, maps.Clone(base)) || ControlsDirty(nil, map[string]int{}) {
		t.Error("ControlsDirty")
	}
}

// TestTheEditorShowsTheTargetsValues: the running custom profile's, a stored
// profile's own, and none for a bare edit on a firmware profile.
func TestTheEditorShowsTheTargetsValues(t *testing.T) {
	s := &api.State{Profile: "fast", CustomProfiles: map[string]api.CustomProfile{
		"fast":  {Features: map[string]int{"p.epp": 0}},
		"saver": {Features: map[string]int{"p.min": 400}},
	}}
	if es := ForEditor(s, EditPlan{Target: "fast", Live: true}); es.Features["p.epp"] != 0 || len(es.Features) != 1 {
		t.Errorf("live: %v", es.Features)
	}
	if es := ForEditor(s, EditPlan{Target: "saver"}); es.Features["p.min"] != 400 {
		t.Errorf("stored: %v", es.Features)
	}
	s.Profile = "balanced"
	if es := ForEditor(s, EditPlan{Target: api.DefaultCustomProfile, Live: true}); es.Features != nil {
		t.Errorf("a bare edit on a firmware profile starts from %v", es.Features)
	}
}
