// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package gui

// customcontrols.go — the Profiles page's cards for the tunable controls a
// profile carries (a plugin's energy preference, a frequency floor). Each
// control can be "not set", which leaves it to the system
// (power-profiles-daemon, the kernel) — the TDP's model, and the reason a
// choice's dropdown leads with that option and a range has a switch beside
// its slider. Edits join the page's one commit (customcommit.go). The rules
// are internal/profileui's (Controls, NotSetLabel, ControlEdits).

import (
	"strconv"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/focusgrid"
	"github.com/voltaire-app/voltaire/v2/internal/profileui"
	"github.com/voltaire-app/voltaire/v2/internal/settingsui"
)

// profileControl is one tunable on the editor: whether the profile sets it,
// and to what. A choice is a dropdown (its first option "not set"); a range
// is a switch that sets it and a slider for the value.
type profileControl struct {
	row   settingsui.Row
	set   bool
	value int

	dd    *dropdown
	sw    *gtk.Switch
	scale *gtk.Scale
	label *gtk.Label
}

// buildControlCards fills controlCol with a card per group of tunable
// controls; the ungrouped ones go under CONTROLS. The column is hidden on a
// device with none, so it adds no gap.
func (c *customView) buildControlCards() {
	c.controls = nil
	c.controlsSig = profileui.ControlsSignature(c.w.device)
	c.sections.Controls = c.controlsSig != ""
	for _, g := range settingsui.Groups(profileui.Controls(c.w.device)) {
		if len(g.Rows) == 0 {
			continue
		}
		heading := g.Heading
		if g.Name == "" {
			heading = "CONTROLS"
		}
		sec := gtk.NewBox(gtk.OrientationVertical, 6)
		sec.AddCSSClass("section-card")
		c.controlCol.Append(sec)
		sec.Append(sectionLabel(heading))
		for _, r := range g.Rows {
			sec.Append(c.buildControl(r))
		}
	}
	c.controlCol.SetVisible(len(c.controls) > 0)
}

// rebuildControls rebuilds the control cards when the document offers a
// different set — a plugin installed or removed, and the daemon restarted
// onto it — and the focus list with them. A control that stays keeps its
// unsaved edit; a new one shows the target's value (profileui.RebuiltControls).
// It waits while a popup is open, since the popup may be a control's
// dropdown; the next document fetch tries again.
func (c *customView) rebuildControls() {
	if profileui.ControlsSignature(c.w.device) == c.controlsSig || c.w.popupOpen() {
		return
	}
	kept := map[string]bool{}
	for _, pc := range c.controls {
		kept[pc.row.ID] = true
	}
	now := c.readControls()
	for child := c.controlCol.FirstChild(); child != nil; child = c.controlCol.FirstChild() {
		c.controlCol.Remove(child)
	}
	c.buildControlCards()

	ids := make([]string, len(c.controls))
	for i, pc := range c.controls {
		ids[i] = pc.row.ID
	}
	var carried map[string]int
	if c.w.state != nil {
		carried = profileui.ForEditor(c.w.state, c.editPlan()).Features
	}
	show, base := profileui.RebuiltControls(ids, kept, c.baseControls, now, carried)

	prev := c.w.syncing
	c.w.syncing = true
	c.syncControls(show)
	c.w.syncing = prev
	c.baseControls = base
	c.refreshCommitDirty()

	c.buildFocusList()
	if c.host.current() {
		c.w.swapFocusList(c.focusItems)
	}
}

func (c *customView) buildControl(r settingsui.Row) *gtk.Box {
	pc := &profileControl{row: r}
	c.controls = append(c.controls, pc)
	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.SetMarginTop(4)

	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	name := gtk.NewLabel(r.Label)
	name.SetHAlign(gtk.AlignStart)
	name.SetHExpand(true)
	name.AddCSSClass("setting-name")
	line.Append(name)
	box.Append(line)
	if r.Description != "" {
		desc := gtk.NewLabel(r.Description)
		desc.SetHAlign(gtk.AlignStart)
		desc.SetXAlign(0)
		desc.SetWrap(true)
		desc.AddCSSClass("setting-desc")
		box.Append(desc)
	}

	if r.Kind != api.ToggleKindRange {
		pc.dd = c.w.newDropdown(dropdownConfig{
			options: func() []dropdownOption {
				opts := []dropdownOption{{value: "", label: profileui.NotSetLabel(r, c.w.state), selected: !pc.set}}
				for _, ch := range controlChoices(r) {
					opts = append(opts, dropdownOption{value: strconv.Itoa(ch.Value), label: ch.Label,
						selected: pc.set && pc.value == ch.Value})
				}
				return opts
			},
			onSelect: func(v string) {
				n, err := strconv.Atoi(v)
				pc.set, pc.value = err == nil, n
				pc.show(c.w.state)
				c.refreshCommitDirty()
			},
		})
		pc.dd.btn.SetHExpand(false)
		trigger := formDropdown(pc.dd.btn)
		trigger.SetVAlign(gtk.AlignCenter)
		line.Append(trigger)
		return box
	}

	pc.sw = gtk.NewSwitch()
	pc.sw.SetVAlign(gtk.AlignCenter)
	c.w.setHint(pc.sw, "On: this profile sets the value. Off: the system decides it.")
	pc.sw.ConnectStateSet(func(on bool) bool {
		if !c.w.syncing {
			pc.set = on
			pc.show(c.w.state)
			c.refreshCommitDirty()
		}
		return false
	})
	if c.w.gamescope {
		addTouchActivate(pc.sw, func() { pc.sw.SetActive(!pc.sw.Active()) })
	}
	line.Append(pc.sw)

	pc.scale = gtk.NewScaleWithRange(gtk.OrientationHorizontal, float64(r.Min), float64(r.Max), float64(r.Step))
	pc.scale.SetDigits(0)
	pc.scale.SetFocusable(false)
	c.w.wheelScrollsView(pc.scale)
	pc.label = formValueLabel("")
	pc.scale.ConnectValueChanged(func() {
		if c.w.syncing {
			return
		}
		pc.value = settingsui.Snap(r, pc.scale.Value())
		pc.show(c.w.state)
		c.refreshCommitDirty()
	})
	box.Append(formSlider(pc.scale, pc.label))
	return box
}

// controlChoices is what a dropdown control offers: a choice's choices, or
// a switch's off and on.
func controlChoices(r settingsui.Row) []api.ToggleChoice {
	if r.Kind == api.ToggleKindChoice {
		return r.Choices
	}
	return []api.ToggleChoice{{Value: 0, Label: "Off"}, {Value: 1, Label: "On"}}
}

// show puts the control's widgets on its set and value. Callers hold
// w.syncing when it comes from a sync, so the slider's own handler is quiet.
func (pc *profileControl) show(st *api.State) {
	shown := pc.row
	shown.Value, shown.On, shown.Known = pc.value, pc.value != 0, true
	if pc.dd != nil {
		label := profileui.NotSetLabel(pc.row, st)
		if pc.set {
			if pc.row.Kind == api.ToggleKindChoice {
				label = settingsui.ValueText(shown)
			} else {
				label = controlChoices(pc.row)[min(max(pc.value, 0), 1)].Label
			}
		}
		pc.dd.setLabel(label)
		return
	}
	pc.scale.SetSensitive(pc.set)
	if pc.set {
		pc.label.SetLabel(settingsui.ValueText(shown))
	} else {
		pc.label.SetLabel(profileui.NotSet)
	}
}

// syncControls shows the target's carried values. A control it does not set
// starts its slider at the system's current value, so turning it on begins
// from what is in force. Callers hold w.syncing.
func (c *customView) syncControls(carried map[string]int) {
	for _, pc := range c.controls {
		pc.value, pc.set = carried[pc.row.ID]
		if !pc.set {
			pc.value = pc.row.Min
			if v, ok := c.w.state.Features[pc.row.ID]; ok {
				pc.value = v
			}
		}
		if pc.sw != nil {
			pc.sw.SetActive(pc.set)
			pc.scale.SetValue(float64(pc.value))
		}
		pc.show(c.w.state)
	}
}

// readControls is the values the page would commit, absent for "not set".
func (c *customView) readControls() map[string]int {
	out := map[string]int{}
	for _, pc := range c.controls {
		if pc.set {
			out[pc.row.ID] = pc.value
		}
	}
	return out
}

// appendControlFocus adds each control: a dropdown's trigger, or a range's
// switch then its slider on one line.
func (c *customView) appendControlFocus(b *focusgrid.Builder, items *[]focusItem) {
	if len(c.controls) == 0 {
		return
	}
	b.Section("controls")
	for _, pc := range c.controls {
		if pc.dd != nil {
			co := b.One()
			btn := pc.dd.btn
			*items = append(*items, focusItem{widget: btn, row: co.Row, col: co.Col, section: co.Section,
				onActivate: func() { btn.Activate() }})
			continue
		}
		cs := b.Line(2)
		sw := pc.sw
		*items = append(*items, focusItem{widget: sw, row: cs[0].Row, col: cs[0].Col, section: cs[0].Section,
			onActivate: func() { sw.SetActive(!sw.Active()) }})
		left, right, get, set := scaleAdjust(pc.scale, float64(pc.row.Step))
		*items = append(*items, focusItem{widget: pc.scale, row: cs[1].Row, col: cs[1].Col, section: cs[1].Section,
			editable: true, onLeft: left, onRight: right, getValue: get, setValue: set})
	}
}
