// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package settingsui_test

import (
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/devicefixture"
	"github.com/voltaire-app/voltaire/v2/internal/settingsui"
)

// doc is a device declaring the Z13's two toggles, in document order.
func doc() *api.DeviceInfo {
	return &api.DeviceInfo{Toggles: []api.ToggleInfo{
		{ID: "boot_sound", Label: "POST boot sound", Kind: api.ToggleKindBool,
			Description: "Play the startup sound when the laptop powers on.", Source: "core"},
		{ID: "panel_overdrive", Label: "Panel overdrive", Kind: api.ToggleKindBool,
			Description: "Faster pixel response; may cause ghosting.", Source: "core"},
	}}
}

func TestRows(t *testing.T) {
	t.Parallel()

	t.Run("document order, values from Features", func(t *testing.T) {
		t.Parallel()
		rows := settingsui.Rows(doc(), &api.State{
			Features: map[string]int{"boot_sound": 0, "panel_overdrive": 1},
		})
		if len(rows) != 2 {
			t.Fatalf("got %d rows, want 2", len(rows))
		}
		if rows[0].ID != "boot_sound" || rows[1].ID != "panel_overdrive" {
			t.Errorf("rows are not in document order: %q, %q", rows[0].ID, rows[1].ID)
		}
		if rows[0].On || !rows[0].Known {
			t.Errorf("boot_sound = %+v, want a known off", rows[0])
		}
		if !rows[1].On || !rows[1].Known {
			t.Errorf("panel_overdrive = %+v, want a known on", rows[1])
		}
		// The prose is device data — the reason ToggleInfo.Description exists
		// rather than each client restating it.
		if rows[1].Description == "" {
			t.Error("the ghosting warning did not reach the row")
		}
	})

	t.Run("a toggle absent from Features is unknown, not off", func(t *testing.T) {
		t.Parallel()
		// The daemon omits a toggle it could not read, precisely so that a
		// failed read is distinguishable from "off". Reading absence as zero
		// here would put that claim back, one layer up.
		rows := settingsui.Rows(doc(), &api.State{Features: map[string]int{"boot_sound": 1}})
		if !rows[0].Known {
			t.Error("boot_sound was reported and reads as unknown")
		}
		if rows[1].Known {
			t.Errorf("panel_overdrive = %+v, want Known false — it was not reported", rows[1])
		}
		if rows[1].On {
			t.Error("an unreadable toggle claims to be on")
		}
	})

	t.Run("a nil state is every row unknown", func(t *testing.T) {
		t.Parallel()
		// The page is built before the first sync; rows exist, values do not.
		rows := settingsui.Rows(doc(), nil)
		if len(rows) != 2 {
			t.Fatalf("got %d rows, want 2 — the rows come from the document, not the state", len(rows))
		}
		for _, r := range rows {
			if r.Known {
				t.Errorf("%s claims a known value with no state", r.ID)
			}
		}
	})

	t.Run("a nil document is no rows", func(t *testing.T) {
		t.Parallel()
		// Deliberately unlike controls.SupportsAll and limits.FromDevice, whose
		// nil-document posture is "keep everything": there is no fallback list
		// of toggles to keep, because the rows *are* the document.
		if rows := settingsui.Rows(nil, &api.State{Features: map[string]int{"boot_sound": 1}}); rows != nil {
			t.Errorf("got %+v, want no rows without a document", rows)
		}
	})

	t.Run("what cannot be drawn is skipped", func(t *testing.T) {
		t.Parallel()
		d := doc()
		d.Toggles = append(d.Toggles,
			api.ToggleInfo{ID: "fan_mode", Label: "Fan mode", Kind: "enum", Source: "core"},
			api.ToggleInfo{ID: "p.empty", Kind: api.ToggleKindChoice},
			api.ToggleInfo{ID: "p.flat", Kind: api.ToggleKindRange, Min: 5, Max: 5},
		)
		rows := settingsui.Rows(d, nil)
		if len(rows) != 2 {
			t.Fatalf("got %d rows, want 2 — an unknown kind or an empty shape must not be guessed at", len(rows))
		}
	})

	t.Run("a label-less toggle falls back to its id", func(t *testing.T) {
		t.Parallel()
		rows := settingsui.Rows(&api.DeviceInfo{Toggles: []api.ToggleInfo{
			{ID: "mystery_switch", Kind: api.ToggleKindBool},
		}}, nil)
		if len(rows) != 1 || rows[0].Label != "mystery_switch" {
			t.Errorf("got %+v, want the id standing in for the missing label", rows)
		}
	})
}

// TestEmptyReason: the three kinds of nothing are distinguishable and call for
// different responses, which is why the page does not print one string.
func TestEmptyReason(t *testing.T) {
	t.Parallel()

	if got := settingsui.EmptyReason(doc()); got != "" {
		t.Errorf("EmptyReason with rows to draw = %q, want empty", got)
	}

	noDaemon := settingsui.EmptyReason(nil)
	noToggles := settingsui.EmptyReason(&api.DeviceInfo{})
	unknownKind := settingsui.EmptyReason(&api.DeviceInfo{Toggles: []api.ToggleInfo{
		{ID: "fan_mode", Kind: "enum"},
	}})

	for name, got := range map[string]string{
		"no daemon": noDaemon, "no toggles": noToggles, "unknown kind": unknownKind,
	} {
		if got == "" {
			t.Errorf("%s: an empty page must say which kind of nothing it is", name)
		}
	}
	if noDaemon == noToggles || noToggles == unknownKind || noDaemon == unknownKind {
		t.Error("the three empty states must not share a message: one is fixed by " +
			"starting the daemon, one by nothing, and one is a voltaire limitation")
	}
}

func TestRebootNotice(t *testing.T) {
	t.Parallel()

	yes, no := true, false
	cases := []struct {
		name string
		st   *api.State
		want bool // whether a banner is shown
	}{
		// The three shapes of "cannot say" must all stay silent. Absent is not
		// "nothing pending" — it is no evidence either way, and a banner that
		// claimed otherwise would be the absent-is-not-false rule broken one
		// layer up from the daemon that exists to preserve it.
		{"no state at all", nil, false},
		{"daemon too old to report it", &api.State{}, false},
		{"device says nothing is pending", &api.State{PendingReboot: &no}, false},
		{"device says something is pending", &api.State{PendingReboot: &yes}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := settingsui.RebootNotice(tc.st)
			if (got != "") != tc.want {
				t.Errorf("RebootNotice = %q, want shown=%v", got, tc.want)
			}
		})
	}
}

// The firmware reports one flag for the whole interface, not one per attribute,
// so the banner must not promise to name the setting that changed.
func TestRebootNoticeDoesNotNameASetting(t *testing.T) {
	t.Parallel()

	yes := true
	got := settingsui.RebootNotice(&api.State{PendingReboot: &yes})
	for _, forbidden := range []string{"boot_sound", "panel_overdrive", "Boot Sound", "Panel Overdrive"} {
		if strings.Contains(got, forbidden) {
			t.Errorf("banner names %q; asus-armoury exposes one flag for the whole "+
				"interface and cannot say which setting is pending", forbidden)
		}
	}
}

func TestShowFirmwareCard(t *testing.T) {
	if settingsui.ShowFirmwareCard(devicefixture.Synthetic()) {
		t.Error("a device with no toggles should get no FIRMWARE card")
	}
	if !settingsui.ShowFirmwareCard(nil) {
		t.Error("no document: keep the card so it can say to start the daemon")
	}
	if !settingsui.ShowFirmwareCard(&api.DeviceInfo{Toggles: []api.ToggleInfo{{ID: "x", Kind: api.ToggleKindBool}}}) {
		t.Error("a device with toggles should get the card")
	}
}

// plugin is the Z13's document with a plugin's controls: a choice and a range
// under one group, a read-only one under another.
func plugin() *api.DeviceInfo {
	d := doc()
	d.Toggles = append(d.Toggles,
		api.ToggleInfo{ID: "p.epp", Label: "Energy preference", Kind: api.ToggleKindChoice, Group: "CPU frequency",
			Choices: []api.ToggleChoice{{Value: 0, Label: "Performance"}, {Value: 1, Label: "Balanced"}}},
		api.ToggleInfo{ID: "p.mode", Label: "Driver mode", Kind: api.ToggleKindChoice, Group: "CPU driver", ReadOnly: true,
			Choices: []api.ToggleChoice{{Value: 0, Label: "Active"}}},
		api.ToggleInfo{ID: "p.min", Label: "Minimum", Kind: api.ToggleKindRange, Group: "CPU frequency",
			Min: 400, Max: 3000, Step: 100, Unit: "MHz"},
	)
	return d
}

func TestGroups(t *testing.T) {
	t.Parallel()
	groups := settingsui.Groups(settingsui.Rows(plugin(), nil))
	var got []string
	for _, g := range groups {
		var ids []string
		for _, r := range g.Rows {
			ids = append(ids, r.ID)
		}
		got = append(got, g.Heading+":"+strings.Join(ids, ","))
	}
	want := []string{"FIRMWARE:boot_sound,panel_overdrive", "CPU FREQUENCY:p.epp,p.min", "CPU DRIVER:p.mode"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("groups %v, want %v", got, want)
	}
	if g := settingsui.Groups(nil); len(g) != 1 || g[0].Heading != "FIRMWARE" {
		t.Errorf("no rows: %+v, want the FIRMWARE card alone", g)
	}
}

func TestValueText(t *testing.T) {
	t.Parallel()
	rows := settingsui.Rows(plugin(), &api.State{Features: map[string]int{
		"boot_sound": 1, "p.epp": 1, "p.mode": 7, "p.min": 1200,
	}})
	byID := map[string]settingsui.Row{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	for id, want := range map[string]string{
		"boot_sound": "On", "panel_overdrive": "", "p.epp": "Balanced", "p.mode": "7", "p.min": "1200 MHz",
	} {
		if got := settingsui.ValueText(byID[id]); got != want {
			t.Errorf("ValueText(%s) = %q, want %q", id, got, want)
		}
	}
	if byID["p.min"].Step != 100 || byID["boot_sound"].Step != 1 {
		t.Errorf("steps %d, %d; want 100 and the default 1", byID["p.min"].Step, byID["boot_sound"].Step)
	}
}

func TestSignatureIgnoresValues(t *testing.T) {
	t.Parallel()
	a := settingsui.Signature(plugin())
	if a != settingsui.Signature(plugin()) {
		t.Error("the same document signed differently")
	}
	d := plugin()
	d.Toggles[3].Max = 3100
	if a == settingsui.Signature(d) {
		t.Error("a range with a new end signed the same")
	}
	if a == settingsui.Signature(doc()) {
		t.Error("a document without the plugin signed the same")
	}
}

func TestFirmwareCardIgnoresGroups(t *testing.T) {
	t.Parallel()
	only := &api.DeviceInfo{Toggles: plugin().Toggles[2:]}
	if settingsui.ShowFirmwareCard(only) {
		t.Error("a device whose toggles are all grouped got an empty FIRMWARE card")
	}
	if !settingsui.ShowFirmwareCard(plugin()) || settingsui.EmptyReason(plugin()) != "" {
		t.Error("the firmware switches lost their card")
	}
}

func TestSnap(t *testing.T) {
	t.Parallel()
	r := settingsui.Row{Min: 400, Max: 3000, Step: 100}
	for x, want := range map[float64]int{400: 400, 449: 400, 450: 500, 1234: 1200, 2999: 3000, 5000: 3000, -10: 400} {
		if got := settingsui.Snap(r, x); got != want {
			t.Errorf("Snap(%v) = %d, want %d", x, got, want)
		}
	}
	// A range whose step does not divide it never snaps past its last step.
	if got := settingsui.Snap(settingsui.Row{Min: 0, Max: 10, Step: 3}, 10); got != 9 {
		t.Errorf("Snap(10) on 0–10 by 3 = %d, want 9", got)
	}
}
