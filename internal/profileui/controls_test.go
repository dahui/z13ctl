// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package profileui

import (
	"maps"
	"slices"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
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

// TestControlsSignatureFollowsThePlugin: the editor rebuilds when a plugin's
// controls come or go, and only then; a toggle the editor does not offer
// is not a reason.
func TestControlsSignatureFollowsThePlugin(t *testing.T) {
	with := controlsDoc()
	without := &api.DeviceInfo{Toggles: with.Toggles[:1]}
	if ControlsSignature(with) == ControlsSignature(without) {
		t.Error("removing the plugin's controls left the signature unchanged")
	}
	moved := controlsDoc()
	moved.Toggles = append(moved.Toggles, api.ToggleInfo{ID: "panel_overdrive", Kind: api.ToggleKindBool})
	if ControlsSignature(with) != ControlsSignature(moved) {
		t.Error("a toggle the editor does not offer changed the signature")
	}
	if ControlsSignature(without) != "" {
		t.Error("a device with no controls has a signature")
	}
}

// TestRebuiltControlsKeepsUnsavedEdits: a control that stays keeps the page's
// value and baseline (so its unsaved edit is still an edit); a new one shows
// the target's value unedited; one that went is in neither.
func TestRebuiltControlsKeepsUnsavedEdits(t *testing.T) {
	kept := map[string]bool{"p.epp": true, "p.gone": true}
	base := map[string]int{"p.epp": 1, "p.gone": 3}
	now := map[string]int{"p.epp": 0, "p.gone": 4}
	carried := map[string]int{"p.epp": 1, "p.gone": 3, "p.min": 1500}
	show, newBase := RebuiltControls([]string{"p.epp", "p.min"}, kept, base, now, carried)
	if want := map[string]int{"p.epp": 0, "p.min": 1500}; !maps.Equal(show, want) {
		t.Errorf("show %v, want %v", show, want)
	}
	if want := map[string]int{"p.epp": 1, "p.min": 1500}; !maps.Equal(newBase, want) {
		t.Errorf("base %v, want %v", newBase, want)
	}
	if set, reset := ControlEdits(newBase, show); !maps.Equal(set, map[string]int{"p.epp": 0}) || len(reset) != 0 {
		t.Errorf("the commit after a rebuild would send set %v reset %v; want only the unsaved edit", set, reset)
	}
	// A control the page had left unset, with no edit, stays unset.
	show, _ = RebuiltControls([]string{"p.epp"}, kept, map[string]int{}, map[string]int{}, carried)
	if len(show) != 0 {
		t.Errorf("an unset control came back set: %v", show)
	}
}
