// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package gui

// togglerows.go — generic toggle rows: a settingsui.Row drawn by its kind (a
// switch, a dropdown, a slider with its readout, or for a read-only value the
// readout alone), synced from get-state and reachable by controller. The
// Settings tab's cards draw them, and so does every control's slot: a
// plugin's toggles beside or in place of one of voltaire's controls, in the
// drawer and on the dashboard (internal/controls/slots.go). One renderer, so
// a kind drawn one way on Settings is drawn the same way in a slot.

import (
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/focusgrid"
	"github.com/voltaire-app/voltaire/v2/internal/settingsui"
)

// toggleRows is one set of rows, built, synced and focused together.
type toggleRows struct {
	w    *Window
	rows []*settingsRow
}

// settingsRow is one toggle: its label and prose, and the one control that
// draws its kind — a switch, a dropdown, a slider with its readout, or for a
// read-only toggle the readout alone.
type settingsRow struct {
	id    string
	group string
	sw    *gtk.Switch
	dd    *dropdown
	scale *gtk.Scale
	value *gtk.Label // the slider's readout, or a read-only toggle's value
	desc  *gtk.Label
	box   *gtk.Box
	send  settleSend // the slider's debounce
}

// buildRow is one label-and-control line with the device's own prose beneath
// it; the control is the row kind's.
func (t *toggleRows) build(r settingsui.Row) *gtk.Box {
	row := &settingsRow{id: r.ID, group: r.Group, send: settleSend{delay: rumbleDebounce}}

	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	line.SetMarginTop(4)

	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	// The name leads and the description supports it. Written the other way
	// round first — the name in .scale-name (10px, dim) over a description at
	// the default size — which read as a caption above a heading (Jeff,
	// 2026-08-14).
	label := gtk.NewLabel(r.Label)
	label.SetHAlign(gtk.AlignStart)
	label.AddCSSClass("setting-name")
	text.Append(label)

	// The prose is device data (api.ToggleInfo.Description), not a literal:
	// "may cause ghosting" is a fact about the panel, and a page rendering
	// rows generically has no way to derive it.
	row.desc = gtk.NewLabel(r.Description)
	row.desc.SetHAlign(gtk.AlignStart)
	row.desc.SetXAlign(0)
	row.desc.SetWrap(true)
	row.desc.AddCSSClass("setting-desc")
	row.desc.SetVisible(r.Description != "")
	text.Append(row.desc)
	line.Append(text)

	id := r.ID
	switch {
	case r.ReadOnly:
		row.value = formValueLabel("")
		row.value.SetVAlign(gtk.AlignCenter)
		line.Append(row.value)
	case r.Kind == api.ToggleKindChoice:
		line.Append(t.buildChoice(row, r))
	case r.Kind == api.ToggleKindRange:
		line.Append(t.buildRange(row, r))
	default:
		row.sw = gtk.NewSwitch()
		row.sw.SetVAlign(gtk.AlignCenter)
		// Insensitive until a value has been read — see sync. A switch showing
		// "off" for a toggle nobody could read would be a claim about hardware.
		row.sw.SetSensitive(false)
		if r.Description != "" {
			t.w.setHint(row.sw, r.Description)
		}
		row.sw.ConnectStateSet(func(state bool) bool {
			// syncing is what keeps a programmatic SetActive from writing back to
			// the daemon — the drawer's rule for every switch it owns.
			if !t.w.syncing {
				v := 0
				if state {
					v = 1
				}
				t.w.sendFeatureSet(id, v)
			}
			return false
		})
		if t.w.gamescope {
			addTouchActivate(row.sw, func() { row.sw.SetActive(!row.sw.Active()) })
		}
		line.Append(row.sw)
	}

	row.box = line
	t.rows = append(t.rows, row)
	return line
}

// buildChoice is a choice row's dropdown. Choosing sends; the daemon's
// state-changed then relabels the trigger, so it shows the daemon's answer.
func (t *toggleRows) buildChoice(row *settingsRow, r settingsui.Row) *gtk.Box {
	id := r.ID
	row.dd = t.w.newDropdown(dropdownConfig{
		options: func() []dropdownOption {
			cur, known := t.current(id)
			opts := make([]dropdownOption, 0, len(r.Choices))
			for _, c := range r.Choices {
				opts = append(opts, dropdownOption{value: strconv.Itoa(c.Value), label: c.Label,
					selected: known && cur.Value == c.Value})
			}
			return opts
		},
		onSelect: func(value string) {
			if v, err := strconv.Atoi(value); err == nil {
				t.w.sendFeatureSet(id, v)
			}
		},
	})
	row.dd.btn.SetHExpand(false)
	row.dd.btn.SetVAlign(gtk.AlignCenter)
	row.dd.btn.SetSensitive(false) // until a value has been read
	if r.Description != "" {
		t.w.setHint(row.dd.btn, r.Description)
	}
	trigger := formDropdown(row.dd.btn)
	trigger.SetVAlign(gtk.AlignCenter)
	return trigger
}

// buildRange is a range row's slider and readout. A drag is snapped to the
// toggle's step and debounced, like the vibration slider.
func (t *toggleRows) buildRange(row *settingsRow, r settingsui.Row) *gtk.Box {
	id := r.ID
	row.scale = gtk.NewScaleWithRange(gtk.OrientationHorizontal, float64(r.Min), float64(r.Max), float64(r.Step))
	row.scale.SetDigits(0)
	row.scale.SetDrawValue(false)
	row.scale.SetFocusable(false)
	row.scale.SetSensitive(false) // until a value has been read
	t.w.wheelScrollsView(row.scale)
	if r.Description != "" {
		t.w.setHint(row.scale, r.Description)
	}
	row.value = formValueLabel("")
	snapped := func() int { return settingsui.Snap(r, row.scale.Value()) }
	row.scale.ConnectValueChanged(func() {
		shown := r
		shown.Value, shown.Known = snapped(), true
		row.value.SetLabel(settingsui.ValueText(shown))
		row.send.queue(t.w, snapped, func(v int) (bool, error) { return api.SendFeatureSet(id, v) }, "Set "+r.Label, true)
	})
	row.scale.SetSizeRequest(220, -1)
	slider := formSlider(row.scale, row.value)
	slider.SetHExpand(false)
	slider.SetVAlign(gtk.AlignCenter)
	return slider
}

// current is toggle id's row with its value from the latest get-state.
func (t *toggleRows) current(id string) (settingsui.Row, bool) {
	for _, r := range settingsui.Rows(t.w.device, t.w.state) {
		if r.ID == id {
			return r, r.Known
		}
	}
	return settingsui.Row{}, false
}

// buildAll builds a row per r, in order.
func (t *toggleRows) buildAll(rows []settingsui.Row) []gtk.Widgetter {
	out := make([]gtk.Widgetter, 0, len(rows))
	for _, r := range rows {
		out = append(out, t.build(r))
	}
	return out
}

// sync moves every row to the value in the latest get-state.
//
// A toggle absent from State.Features could not be read, so its row goes
// insensitive rather than showing a fabricated value — and an insensitive
// widget is one the gamepad grid skips, so a controller cannot land on a
// control it could not operate anyway. Nil-safe.
func (t *toggleRows) sync() {
	if t == nil || len(t.rows) == 0 {
		return
	}
	byID := map[string]settingsui.Row{}
	for _, r := range settingsui.Rows(t.w.device, t.w.state) {
		byID[r.ID] = r
	}
	for _, row := range t.rows {
		r, ok := byID[row.id]
		known := ok && r.Known
		text := settingsui.ValueText(r)
		if !known {
			text = "—"
		}
		switch {
		case row.sw != nil:
			row.sw.SetSensitive(known)
			if known {
				row.sw.SetActive(r.On)
			}
		case row.dd != nil:
			row.dd.btn.SetSensitive(known)
			row.dd.setLabel(text)
		case row.scale != nil:
			if row.send.pending {
				continue // a drag the daemon has not answered yet
			}
			row.scale.SetSensitive(known)
			if known {
				row.scale.SetValue(float64(r.Value))
			}
			row.value.SetLabel(text)
		default:
			row.value.SetLabel(text)
		}
	}
}

// appendFocus adds a line per row, each in the section section names for
// it. A read-only row has nothing to operate: its line gets no item, as the
// Settings page has always drawn it. Nil-safe.
func (t *toggleRows) appendFocus(b *focusgrid.Builder, items *[]focusItem, section func(*settingsRow) string) {
	if t == nil {
		return
	}
	for _, row := range t.rows {
		c := b.Section(section(row)).One()
		switch {
		case row.sw != nil:
			sw := row.sw
			*items = append(*items, focusItem{
				widget: sw, row: c.Row, col: c.Col, section: c.Section,
				onActivate: func() { sw.SetActive(!sw.Active()) },
			})
		case row.dd != nil:
			btn := row.dd.btn
			*items = append(*items, focusItem{
				widget: btn, row: c.Row, col: c.Col, section: c.Section,
				onActivate: func() { btn.Activate() },
			})
		case row.scale != nil:
			left, right, get, set := scaleAdjust(row.scale, row.scale.Adjustment().StepIncrement())
			*items = append(*items, focusItem{
				widget: row.scale, row: c.Row, col: c.Col, section: c.Section,
				editable: true,
				onLeft:   left, onRight: right,
				getValue: get, setValue: set,
			})
		}
	}
}
