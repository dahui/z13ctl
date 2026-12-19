// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package profileui

// controls.go — the tunable controls a custom profile carries (a plugin's
// energy preference, a frequency floor): which the editor offers, what its
// "not set" choice says, and which sends a commit makes.

import (
	"maps"
	"slices"

	"github.com/dahui/voltaire/api/v2"
	"github.com/dahui/voltaire/v2/internal/settingsui"
)

// NotSet is the label of a tunable control the profile leaves to the system.
const NotSet = "Not set"

// Controls is the controls the editor offers: the device's tunable,
// writable toggles, in document order. Empty on a device with none, which
// builds no card.
func Controls(doc *api.DeviceInfo) []settingsui.Row {
	var out []settingsui.Row
	for _, r := range settingsui.Rows(doc, nil) {
		if r.Tunable && !r.ReadOnly {
			out = append(out, r)
		}
	}
	return out
}

// NotSetLabel is the "not set" choice for r, naming the value the system has
// now when the state says it, so the choice says what it leaves in force:
// "Not set (now Balanced)".
func NotSetLabel(r settingsui.Row, st *api.State) string {
	if st == nil {
		return NotSet
	}
	v, ok := st.Features[r.ID]
	if !ok {
		return NotSet
	}
	r.Value, r.On, r.Known = v, v != 0, true
	return NotSet + " (now " + settingsui.ValueText(r) + ")"
}

// ControlEdits is what a commit sends to turn base into now (each a
// profile's carried values, absent meaning not set): set holds every value
// new or changed, reset every id now left to the system, sorted.
func ControlEdits(base, now map[string]int) (set map[string]int, reset []string) {
	set = map[string]int{}
	for id, v := range now {
		if b, ok := base[id]; !ok || b != v {
			set[id] = v
		}
	}
	for id := range base {
		if _, ok := now[id]; !ok {
			reset = append(reset, id)
		}
	}
	slices.Sort(reset)
	return set, reset
}

// ControlsDirty reports whether now differs from base.
func ControlsDirty(base, now map[string]int) bool { return !maps.Equal(base, now) }
