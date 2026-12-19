// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package gui

// settingsview.go — the full window's Settings tab: voltaire's own preferences,
// then one row per toggle the device declares — the firmware switches, and
// the switches, choices and ranges plugins add, each group in a card.
//
// Every rule about *which* toggle rows exist and what each may claim lives in
// internal/settingsui, which is pure and tested — the same split dashboardView
// has with internal/telemetryplot. This file builds a label, a control and a
// send.
//
// # Two cards, and only one of them is a renderer
//
// VOLTAIRE holds preferences that belong to this application: they are ours,
// there is a finite known set of them, and each is written by name. FIRMWARE
// holds the device's toggles, which are *data* — id, label and prose all come
// from the capability document, and nothing in that half knows what a boot
// sound is. The distinction matters because the second card's whole design is
// that it cannot be written by hand; putting an app preference into it would
// have been the first hardcoded row in a renderer built to have none.
// Their text still lives outside this file (internal/buttonpref) on the same
// grounds api.ToggleInfo.Description is device data: the page that draws a
// setting is not the place its behaviour is described.
//
// # Generic rows, not two named switches
//
// The drawer's bottom bar names its two switches as GTK literals and writes
// their warning prose beside them, which is why a device with a different set
// of toggles could not be described at all. Here the id, the label and the
// prose all come from api.DeviceInfo.Toggles, so this page is already the
// renderer a plugin-contributed toggle needs — nothing about it knows what a
// boot sound is.
//
// The drawer keeps its two switches deliberately. They are quick controls on
// the surface reached in a hurry, and the drawer/window overlap is the
// established shape here: both surfaces show profiles, both show autoswitch,
// and both stay in step because both sync from the same get-state.

import (
	"strconv"

	"github.com/dahui/voltaire/api/v2"
	"github.com/dahui/voltaire/v2/internal/buttonpref"
	"github.com/dahui/voltaire/v2/internal/controls"
	"github.com/dahui/voltaire/v2/internal/focusgrid"
	"github.com/dahui/voltaire/v2/internal/settingsui"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// settingsView is the firmware-toggle page.
type settingsView struct {
	w    *Window
	host viewHost

	focusItems []focusItem

	root      *gtk.Box
	scroll    *gtk.ScrolledWindow
	card      *gtk.Box
	emptyLbl  *gtk.Label
	rebootLbl *gtk.Label

	// groups holds a card per named toggle group (a plugin's "CPU frequency"),
	// after FIRMWARE; groupCards are those cards, for a rebuild to remove.
	groups     *gtk.Box
	groupCards []*gtk.Box
	rowsSig    string // settingsui.Signature of the rows built

	rows []*settingsRow

	// The button-preference row: one button per surface, and the summary line
	// beneath them, which is rewritten on every choice because it names the
	// selection.
	pressBtns map[buttonpref.Surface]*gtk.Button
	pressDesc *gtk.Label
	pressLbl  *gtk.Label
	pressRow  *gtk.Box // hidden while no button opens voltaire: nothing to arrange

	// hintsSw switches hints on controller focus (Window.gamepadHints).
	hintsSw *gtk.Switch

	// chooser picks which of the device's buttons opens voltaire, or none;
	// nil when the daemon lists no buttons to choose from.
	chooser *dropdown

	// The QUICKBAR card (quickbar.go): the editor's rows in order, the widgets
	// per control ID, and whether gui.toml has locked the layout. qbSyncing
	// guards the switches against their own programmatic SetActive.
	qbList    *gtk.Box
	qbRows    []controls.EditorRow
	qbWidgets map[string]*quickbarRow
	qbReset   *gtk.Button
	qbNote    *gtk.Label
	qbLocked  bool
	qbSyncing bool

	// rumble is the CONTROLLER card (rumbleview.go), nil when the device
	// offers no vibration control.
	rumble *rumbleSection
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

// newSettingsView builds the page.
//
// The rows are built from the capability document and rebuilt only when a
// new document draws different ones (rebuildRows, keyed on
// settingsui.Signature): a daemon restarted with a plugin added or removed.
// Otherwise only the values move, and sync moves them on the existing widgets
// — so a background refresh can never tear a control out from under the
// pointer.
func newSettingsView(w *Window, host viewHost) *settingsView {
	s := &settingsView{w: w, host: host}

	s.root = gtk.NewBox(gtk.OrientationVertical, 0)

	inner := gtk.NewBox(gtk.OrientationVertical, 0)
	inner.SetMarginStart(14)
	inner.SetMarginEnd(14)
	inner.SetMarginTop(10)
	inner.SetMarginBottom(8)

	// The VOLTAIRE card: voltaire's own preferences. The hardware button's
	// rows only where there is a button (buttonpref.ShowPreference); the hints
	// switch everywhere.
	inner.Append(s.buildAppCard())
	inner.Append(s.buildQuickbarCard())
	// The controller's vibration strength, above FIRMWARE: a setting of this
	// machine's hardware, but one voltaire keeps rather than the BIOS.
	if card := s.buildRumbleCard(); card != nil {
		inner.Append(card)
	}

	s.card = gtk.NewBox(gtk.OrientationVertical, 6)
	s.card.AddCSSClass("section-card")
	s.card.SetMarginTop(12)
	heading := gtk.NewLabel("FIRMWARE")
	heading.SetHAlign(gtk.AlignStart)
	heading.AddCSSClass("section-label")
	s.card.Append(heading)

	// Inside the FIRMWARE card and above its rows, because it is about those
	// rows: a BIOS setting that silently needs a restart looks exactly like one
	// that did not work — the switch moves and nothing changes. Hidden until the
	// firmware positively reports something pending; "cannot say" stays silent.
	//
	// Not focusable and not a control, so it costs no focus-list entry — the
	// Settings grid is unchanged by it.
	s.rebootLbl = gtk.NewLabel("")
	s.rebootLbl.AddCSSClass("block-note")
	s.rebootLbl.SetWrap(true)
	s.rebootLbl.SetXAlign(0)
	s.rebootLbl.SetVisible(false)
	s.card.Append(s.rebootLbl)

	// A device with no firmware toggles gets no FIRMWARE card: the page keeps
	// its other cards, and a card explaining its own emptiness is the
	// tab-onto-an-empty-page trap one level down (settingsui.ShowFirmwareCard).
	s.card.SetVisible(settingsui.ShowFirmwareCard(w.device))
	inner.Append(s.card)

	// Shown in place of the rows, and it says which kind of nothing this is:
	// a daemon that was down when the window opened is fixed by starting it,
	// a device with no toggles is fixed by nothing. Same honesty rule as the
	// dashboard's empty text.
	s.emptyLbl = gtk.NewLabel("")
	s.emptyLbl.AddCSSClass("scale-name")
	s.emptyLbl.SetWrap(true)
	s.emptyLbl.SetXAlign(0)
	s.emptyLbl.SetVisible(false)
	s.card.Append(s.emptyLbl)

	s.groups = gtk.NewBox(gtk.OrientationVertical, 0)
	inner.Append(s.groups)

	s.buildRows()

	scroll := newDrawerScroll(inner)
	s.root.Append(scroll)
	s.scroll = scroll

	s.buildFocusList()
	return s
}

// buildAppCard builds voltaire's own preferences: which button opens it and
// which surface a press opens, where the device has a button, and whether a
// control's hint appears on controller focus.
//
// The control is a pair of buttons rather than a switch: a switch would have to
// be labelled for one of the two outcomes ("single press opens the full
// window"), so the *other* arrangement would only exist as its negation, and
// the off position would describe nothing. Two named buttons say what both
// choices are. It is also not a dropdown — see popup.go for why the drawer has
// none, and two options do not earn a list that has to be opened.
func (s *settingsView) buildAppCard() *gtk.Box {
	card := gtk.NewBox(gtk.OrientationVertical, 6)
	card.AddCSSClass("section-card")
	heading := gtk.NewLabel("VOLTAIRE")
	heading.SetHAlign(gtk.AlignStart)
	heading.AddCSSClass("section-label")
	card.Append(heading)

	if buttonpref.ShowPreference(s.w.device) {
		s.buildPressRows(card)
	}
	card.Append(s.buildHintsRow())
	return card
}

// buildHintsRow builds the switch for hints on controller focus. A switch,
// unlike the press preference: "off" here describes something (no hint until
// the pointer asks for one), so the negation is a real choice, not an absence.
func (s *settingsView) buildHintsRow() *gtk.Box {
	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	line.SetMarginTop(4)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	label := gtk.NewLabel("Hints on controller focus")
	label.SetHAlign(gtk.AlignStart)
	label.AddCSSClass("setting-name")
	text.Append(label)
	desc := gtk.NewLabel("Show a control's help when the controller rests on it. Hovering with the mouse always shows it.")
	desc.SetHAlign(gtk.AlignStart)
	desc.SetXAlign(0)
	desc.SetWrap(true)
	desc.AddCSSClass("setting-desc")
	text.Append(desc)
	line.Append(text)

	sw := gtk.NewSwitch()
	sw.SetVAlign(gtk.AlignCenter)
	sw.SetActive(s.w.gamepadHints)
	sw.ConnectStateSet(func(on bool) bool {
		s.w.setGamepadHints(on) // a no-op when it already says so
		return false
	})
	if s.w.gamescope {
		addTouchActivate(sw, func() { sw.SetActive(!sw.Active()) })
	}
	s.hintsSw = sw
	line.Append(sw)
	return line
}

// buildPressRows appends the hardware button's rows to the VOLTAIRE card.
func (s *settingsView) buildPressRows(card *gtk.Box) {
	if buttonpref.ShowChooser(s.w.device) {
		card.Append(s.buildChooser())
	}

	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	line.SetMarginTop(4)
	s.pressRow = line

	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	label := gtk.NewLabel(buttonpref.RowLabel(s.w.buttonLabel()))
	s.pressLbl = label
	label.SetHAlign(gtk.AlignStart)
	label.AddCSSClass("setting-name")
	text.Append(label)

	// Two lines of prose: what the setting is for, then what the current
	// choice actually does. The second is the one that changes, and it is the
	// one that tells the user about the double press at all.
	desc := gtk.NewLabel(buttonpref.RowDescriptionFor(s.w.buttonLabel()))
	desc.SetHAlign(gtk.AlignStart)
	desc.SetXAlign(0)
	desc.SetWrap(true)
	desc.AddCSSClass("setting-desc")
	text.Append(desc)

	s.pressDesc = gtk.NewLabel("")
	s.pressDesc.SetHAlign(gtk.AlignStart)
	s.pressDesc.SetXAlign(0)
	s.pressDesc.SetWrap(true)
	s.pressDesc.AddCSSClass("setting-desc")
	text.Append(s.pressDesc)
	line.Append(text)

	group := gtk.NewBox(gtk.OrientationHorizontal, 4)
	group.AddCSSClass("btn-group")
	group.SetVAlign(gtk.AlignCenter)
	s.pressBtns = map[buttonpref.Surface]*gtk.Button{}
	for _, opt := range buttonpref.Options() {
		opt := opt
		btn := gtk.NewButtonWithLabel(opt.Label())
		btn.ConnectClicked(func() { s.selectPress(opt) })
		s.pressBtns[opt] = btn
		group.Append(btn)
	}
	line.Append(group)
	card.Append(line)

	s.syncPress()
}

// buildChooser builds the "Open voltaire with" row: the device's buttons and
// "no button", in a dropdown drawn in the popup layer. The list is device data
// (buttonpref.Choices) — the G-Helper model, never a key learned from a
// keyboard. Choosing sends; the daemon's state-changed broadcast then syncs
// the label, so the row always shows the daemon's answer, not the click.
func (s *settingsView) buildChooser() *gtk.Box {
	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	line.SetMarginTop(4)

	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	label := gtk.NewLabel(buttonpref.ChooserRowLabel)
	label.SetHAlign(gtk.AlignStart)
	label.AddCSSClass("setting-name")
	text.Append(label)
	desc := gtk.NewLabel(buttonpref.ChooserDescription)
	desc.SetHAlign(gtk.AlignStart)
	desc.SetXAlign(0)
	desc.SetWrap(true)
	desc.AddCSSClass("setting-desc")
	text.Append(desc)
	line.Append(text)

	s.chooser = s.w.newDropdown(dropdownConfig{
		options: func() []dropdownOption {
			current := api.DrawerButtonNone
			if id, _, ok := buttonpref.Drawer(s.w.device, s.w.state); ok {
				current = id
			}
			var opts []dropdownOption
			for _, c := range buttonpref.Choices(s.w.device) {
				opts = append(opts, dropdownOption{value: c.ID, label: c.Label, selected: c.ID == current})
			}
			return opts
		},
		onSelect: func(value string) { s.w.sendButtonSet(value) },
	})
	s.chooser.btn.SetHExpand(false)
	s.chooser.btn.SetVAlign(gtk.AlignCenter)
	trigger := formDropdown(s.chooser.btn)
	trigger.SetVAlign(gtk.AlignCenter)
	line.Append(trigger)
	return line
}

// selectPress applies a choice. It takes effect immediately — the dispatcher
// reads the preference at press time — so there is nothing to restart and
// nothing to save separately.
func (s *settingsView) selectPress(opt buttonpref.Surface) {
	s.w.setButtonPress(opt)
	s.syncPress()
}

// syncPress moves the highlight and rewrites the summary. It is not driven by
// daemon state: this preference is the client's, so unlike every other row on
// this page it has no get-state to be told about it.
func (s *settingsView) syncPress() {
	for opt, btn := range s.pressBtns {
		if opt == s.w.press {
			btn.AddCSSClass("active")
		} else {
			btn.RemoveCSSClass("active")
		}
	}
	if s.pressDesc != nil {
		s.pressDesc.SetLabel(buttonpref.Summary(s.w.press))
	}
	if s.pressLbl != nil {
		s.pressLbl.SetLabel(buttonpref.RowLabel(s.w.buttonLabel()))
	}
	if s.chooser != nil {
		s.chooser.setLabel(buttonpref.ChooserText(s.w.device, s.w.state))
	}
	if s.pressRow != nil {
		_, _, active := buttonpref.Drawer(s.w.device, s.w.state)
		s.pressRow.SetVisible(active)
	}
}

// buildRows creates one row per declared toggle: the ungrouped ones in the
// FIRMWARE card, or its empty text when there are none, and a card per named
// group after it. Values are filled in by sync; a row starts insensitive
// because nothing has been read yet, which is exactly what Known false means.
func (s *settingsView) buildRows() {
	s.rowsSig = settingsui.Signature(s.w.device)
	for _, g := range settingsui.Groups(settingsui.Rows(s.w.device, nil)) {
		if g.Name == "" {
			if reason := settingsui.EmptyReason(s.w.device); reason != "" {
				s.emptyLbl.SetLabel(reason)
				s.emptyLbl.SetVisible(true)
			}
			for _, r := range g.Rows {
				s.card.Append(s.buildRow(r))
			}
			continue
		}
		card := gtk.NewBox(gtk.OrientationVertical, 6)
		card.AddCSSClass("section-card")
		card.SetMarginTop(12)
		heading := gtk.NewLabel(g.Heading)
		heading.SetHAlign(gtk.AlignStart)
		heading.AddCSSClass("section-label")
		card.Append(heading)
		for _, r := range g.Rows {
			card.Append(s.buildRow(r))
		}
		s.groups.Append(card)
		s.groupCards = append(s.groupCards, card)
	}
}

// rebuildRows rebuilds the rows when the document now draws different ones,
// and the focus list with them. It waits while a popup is open, since the
// popup may belong to a row it would remove; the next document fetch tries
// again.
func (s *settingsView) rebuildRows() {
	if settingsui.Signature(s.w.device) == s.rowsSig || s.w.popupOpen() {
		return
	}
	for _, row := range s.rows {
		if row.group == "" {
			s.card.Remove(row.box)
		}
	}
	for _, card := range s.groupCards {
		s.groups.Remove(card)
	}
	s.rows, s.groupCards = nil, nil
	s.emptyLbl.SetVisible(false)
	s.card.SetVisible(settingsui.ShowFirmwareCard(s.w.device))
	s.buildRows()

	prev := s.w.syncing
	s.w.syncing = true
	s.sync()
	s.w.syncing = prev

	s.buildFocusList()
	if s.host.current() {
		s.w.swapFocusList(s.focusItems)
	}
}

// buildRow is one label-and-control line with the device's own prose beneath
// it; the control is the row kind's.
func (s *settingsView) buildRow(r settingsui.Row) *gtk.Box {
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
		line.Append(s.buildChoice(row, r))
	case r.Kind == api.ToggleKindRange:
		line.Append(s.buildRange(row, r))
	default:
		row.sw = gtk.NewSwitch()
		row.sw.SetVAlign(gtk.AlignCenter)
		// Insensitive until a value has been read — see sync. A switch showing
		// "off" for a toggle nobody could read would be a claim about hardware.
		row.sw.SetSensitive(false)
		if r.Description != "" {
			s.w.setHint(row.sw, r.Description)
		}
		row.sw.ConnectStateSet(func(state bool) bool {
			// syncing is what keeps a programmatic SetActive from writing back to
			// the daemon — the drawer's rule for every switch it owns.
			if !s.w.syncing {
				v := 0
				if state {
					v = 1
				}
				s.w.sendFeatureSet(id, v)
			}
			return false
		})
		if s.w.gamescope {
			addTouchActivate(row.sw, func() { row.sw.SetActive(!row.sw.Active()) })
		}
		line.Append(row.sw)
	}

	row.box = line
	s.rows = append(s.rows, row)
	return line
}

// buildChoice is a choice row's dropdown. Choosing sends; the daemon's
// state-changed then relabels the trigger, so it shows the daemon's answer.
func (s *settingsView) buildChoice(row *settingsRow, r settingsui.Row) *gtk.Box {
	id := r.ID
	row.dd = s.w.newDropdown(dropdownConfig{
		options: func() []dropdownOption {
			cur, known := s.current(id)
			opts := make([]dropdownOption, 0, len(r.Choices))
			for _, c := range r.Choices {
				opts = append(opts, dropdownOption{value: strconv.Itoa(c.Value), label: c.Label,
					selected: known && cur.Value == c.Value})
			}
			return opts
		},
		onSelect: func(value string) {
			if v, err := strconv.Atoi(value); err == nil {
				s.w.sendFeatureSet(id, v)
			}
		},
	})
	row.dd.btn.SetHExpand(false)
	row.dd.btn.SetVAlign(gtk.AlignCenter)
	row.dd.btn.SetSensitive(false) // until a value has been read
	if r.Description != "" {
		s.w.setHint(row.dd.btn, r.Description)
	}
	trigger := formDropdown(row.dd.btn)
	trigger.SetVAlign(gtk.AlignCenter)
	return trigger
}

// buildRange is a range row's slider and readout. A drag is snapped to the
// toggle's step and debounced, like the vibration slider.
func (s *settingsView) buildRange(row *settingsRow, r settingsui.Row) *gtk.Box {
	id := r.ID
	row.scale = gtk.NewScaleWithRange(gtk.OrientationHorizontal, float64(r.Min), float64(r.Max), float64(r.Step))
	row.scale.SetDigits(0)
	row.scale.SetDrawValue(false)
	row.scale.SetFocusable(false)
	row.scale.SetSensitive(false) // until a value has been read
	s.w.wheelScrollsView(row.scale)
	if r.Description != "" {
		s.w.setHint(row.scale, r.Description)
	}
	row.value = formValueLabel("")
	snapped := func() int { return settingsui.Snap(r, row.scale.Value()) }
	row.scale.ConnectValueChanged(func() {
		shown := r
		shown.Value, shown.Known = snapped(), true
		row.value.SetLabel(settingsui.ValueText(shown))
		row.send.queue(s.w, snapped, func(v int) (bool, error) { return api.SendFeatureSet(id, v) }, "Set "+r.Label, true)
	})
	row.scale.SetSizeRequest(220, -1)
	slider := formSlider(row.scale, row.value)
	slider.SetHExpand(false)
	slider.SetVAlign(gtk.AlignCenter)
	return slider
}

// current is toggle id's row with its value from the latest get-state.
func (s *settingsView) current(id string) (settingsui.Row, bool) {
	for _, r := range settingsui.Rows(s.w.device, s.w.state) {
		if r.ID == id {
			return r, r.Known
		}
	}
	return settingsui.Row{}, false
}

// sync moves every control to the value in the latest get-state.
//
// A toggle absent from State.Features could not be read, so its row goes
// insensitive rather than showing a fabricated value — and an insensitive
// widget is one the gamepad grid skips, so a controller cannot land on a
// control it could not operate anyway.
func (s *settingsView) sync() {
	// Which button opens voltaire is daemon state now, so the VOLTAIRE card
	// follows get-state like the rows below it.
	s.syncPress()
	s.rumble.sync()
	// Before the no-rows return: the flag is reported for the firmware interface
	// as a whole, so it can be set on a device whose toggles this build cannot
	// render — and that is exactly the user who most needs telling why the
	// machine did not change.
	if s.rebootLbl != nil {
		notice := settingsui.RebootNotice(s.w.state)
		s.rebootLbl.SetLabel(notice)
		s.rebootLbl.SetVisible(notice != "")
	}
	if len(s.rows) == 0 {
		return
	}
	byID := map[string]settingsui.Row{}
	for _, r := range settingsui.Rows(s.w.device, s.w.state) {
		byID[r.ID] = r
	}
	for _, row := range s.rows {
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

// buildFocusList builds the gamepad grid in page order: the button
// preference, the quickbar editor, then one line per switch.
func (s *settingsView) buildFocusList() {
	var items []focusItem
	b := focusgrid.NewBuilder(focusgrid.Vertical)

	// One Line, not a One() each: the two buttons sit side by side, so D-pad
	// right has to reach the second. A coordinate that disagrees with what is on
	// screen is the failure nobody notices with a mouse in their hand — the
	// profile row on the dashboard was written the wrong way round first.
	// The card is always there now (the hints switch); a device without a
	// hardware button builds no preference buttons (pressBtns stays empty).
	b.Section("voltaire")
	if s.chooser != nil {
		c := b.One()
		btn := s.chooser.btn
		items = append(items, focusItem{
			widget: btn, row: c.Row, col: c.Col, section: c.Section,
			onActivate: func() { btn.Activate() },
		})
	}
	if opts := buttonpref.Options(); len(s.pressBtns) > 0 {
		for i, c := range b.Line(len(opts)) {
			btn := s.pressBtns[opts[i]]
			if btn == nil {
				continue
			}
			items = append(items, focusItem{
				widget: btn, row: c.Row, col: c.Col, section: c.Section,
				onActivate: func() { btn.Activate() },
			})
		}
	}

	if sw := s.hintsSw; sw != nil {
		c := b.One()
		items = append(items, focusItem{
			widget: sw, row: c.Row, col: c.Col, section: c.Section,
			onActivate: func() { sw.SetActive(!sw.Active()) },
		})
	}

	s.appendQuickbarFocus(b, &items)
	s.rumble.appendFocus(b, &items)

	// One section per card, so each group is its own bumper target; the
	// FIRMWARE card keeps the historical name. A read-only row has nothing to
	// operate and gets no item.
	for _, row := range s.rows {
		section := "toggles"
		if row.group != "" {
			section = "toggles:" + row.group
		}
		c := b.Section(section).One()
		switch {
		case row.sw != nil:
			sw := row.sw
			items = append(items, focusItem{
				widget: sw, row: c.Row, col: c.Col, section: c.Section,
				onActivate: func() { sw.SetActive(!sw.Active()) },
			})
		case row.dd != nil:
			btn := row.dd.btn
			items = append(items, focusItem{
				widget: btn, row: c.Row, col: c.Col, section: c.Section,
				onActivate: func() { btn.Activate() },
			})
		case row.scale != nil:
			left, right, get, set := scaleAdjust(row.scale, row.scale.Adjustment().StepIncrement())
			items = append(items, focusItem{
				widget: row.scale, row: c.Row, col: c.Col, section: c.Section,
				editable: true,
				onLeft:   left, onRight: right,
				getValue: get, setValue: set,
			})
		}
	}

	items = append(items, s.host.errBar.focusItem())
	s.focusItems = items
	logFocusList(s.host.focusName("settings"), items)
}

// settingsViews returns every settings page that has been built. There is only
// ever the window's — the drawer has no settings page — but the helper matches
// customViews so that a second instance is an addition here and not a new sync
// path.
func (w *Window) settingsViews() []*settingsView {
	if w.mainWin != nil && w.mainWin.settings != nil {
		return []*settingsView{w.mainWin.settings}
	}
	return nil
}

// syncSettings re-syncs every settings page that has been built.
func (w *Window) syncSettings() {
	for _, s := range w.settingsViews() {
		s.sync()
	}
}
