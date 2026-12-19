// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

// Package settingsui is the settings page's rules: which firmware-toggle rows
// a device offers, what each says, and what its switch is allowed to claim.
//
// It is a separate package for the reason every rule on the GUI side is: the
// drawer needs cgo and GTK4 headers, so `make test` cannot compile it, and
// anything left in there is permanently unverifiable. What lives here is the
// row resolution; what stays in internal/gui is a label, a switch, and a send.
//
// # The rows are device data, not a written list
//
// This page exists to render api.DeviceInfo.Toggles generically. The drawer's
// bottom bar names its two switches — "Panel Overdrive", "Boot Sound" — as GTK
// literals, with their warning text written beside them, which is exactly why a
// device with a different set of toggles could not be described at all. Here
// the label, the prose and the id all come from the document, so a device that
// declares three toggles gets three rows and one that declares none gets a page
// that says so.
package settingsui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2"
)

// Row is one toggle, ready to render: a switch, a dropdown, a slider, or
// read-only text, by Kind.
//
// Value and Known are separate for the reason the daemon omits an
// unreadable toggle from api.State.Features rather than reporting zero: zero
// is "off", which is a claim about the hardware. A control that cannot read
// its own value has to be able to show that it does not know, and the caller
// renders Known == false as an insensitive row — which the gamepad focus grid
// then skips, since a control that cannot be operated is one a controller
// should not land on.
type Row struct {
	ID          string // the wire id for the feature commands
	Label       string // human-readable name, never empty
	Description string // prose beside the control; empty when the device offers none
	Kind        string // api.ToggleKindBool, ToggleKindChoice or ToggleKindRange
	Choices     []api.ToggleChoice
	Min, Max    int
	Step        int // at least 1
	Unit        string
	ReadOnly    bool   // drawn as text, never written
	Tunable     bool   // a custom profile may carry it
	Group       string // "" for the device's firmware switches
	Slot        string // the control it is drawn with (internal/controls), "" for its group card
	Quick       bool   // drawn in the drawer's slot too, not only the full window
	Value       int    // the current value, meaningful only when Known
	On          bool   // a switch's Value != 0
	Known       bool   // whether the current value could be read at all
}

// Rows returns the toggle rows for a device, with each row's current value
// filled in from the state, in document order.
//
// doc is the capability document and st the most recent get-state; either may
// be nil. A nil document yields no rows — unlike the capability questions
// elsewhere, where nil means "the daemon did not answer, so keep everything",
// there is no fallback list to keep here: the rows *are* the document. A nil
// state yields rows whose values are all unknown, which is the honest state of
// a page built before the first sync.
//
// A toggle this build cannot draw is skipped rather than guessed at: an
// unknown kind, a choice with no choices, a range with nothing between its
// ends. An enumerated toggle drawn as a switch would misrepresent it, and
// writing to it would send a 0 or a 1 to something that means neither.
func Rows(doc *api.DeviceInfo, st *api.State) []Row {
	if doc == nil {
		return nil
	}
	var out []Row
	for _, t := range doc.Toggles {
		if !drawable(t) {
			continue
		}
		r := Row{ID: t.ID, Label: t.Label, Description: t.Description, Kind: t.Kind,
			Choices: t.Choices, Min: t.Min, Max: t.Max, Step: max(t.Step, 1), Unit: t.Unit,
			ReadOnly: t.ReadOnly, Tunable: t.Tunable, Group: t.Group, Slot: t.Slot, Quick: t.Quick}
		if r.Label == "" {
			// A device that declares an id and no label still gets a usable
			// row: the id is terse but true, where a blank label is a switch
			// with nothing to say what it does.
			r.Label = t.ID
		}
		if st != nil {
			if v, ok := st.Features[t.ID]; ok {
				r.Value, r.On, r.Known = v, v != 0, true
			}
		}
		out = append(out, r)
	}
	return out
}

// drawable reports whether this build can draw t.
func drawable(t api.ToggleInfo) bool {
	switch t.Kind {
	case api.ToggleKindBool:
		return true
	case api.ToggleKindChoice:
		return len(t.Choices) > 0
	case api.ToggleKindRange:
		return t.Min < t.Max
	}
	return false
}

// Group is one card's worth of rows.
type Group struct {
	Heading string // the card's heading, upper case like every section label
	Name    string // the group as the document names it; "" for FIRMWARE
	Rows    []Row
}

// FirmwareHeading is the card holding the toggles no group claims: the
// device's firmware switches.
const FirmwareHeading = "FIRMWARE"

// Groups splits rows into cards: the firmware switches (no group) first,
// whether or not there are any, then each named group in the order its first
// row appears.
func Groups(rows []Row) []Group {
	out := []Group{{Heading: FirmwareHeading}}
	for _, r := range rows {
		i := 0
		if r.Group != "" {
			i = slices.IndexFunc(out, func(g Group) bool { return g.Name == r.Group })
			if i < 0 {
				out = append(out, Group{Heading: strings.ToUpper(r.Group), Name: r.Group})
				i = len(out) - 1
			}
		}
		out[i].Rows = append(out[i].Rows, r)
	}
	return out
}

// Signature identifies the rows a document draws — ids, kinds, shapes and
// groups, never values — so the page rebuilds its rows only when a new
// document draws different ones.
func Signature(doc *api.DeviceInfo) string { return RowsSignature(Rows(doc, nil)) }

// RowsSignature identifies rows by everything that shapes their widgets, not
// by their values: equal signatures draw the same widgets.
func RowsSignature(rows []Row) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&b, "%s|%s|%s|%s|%v|%d|%d|%d|%s|%v|%s|%s|%v\n", r.ID, r.Kind, r.Label, r.Description,
			r.Choices, r.Min, r.Max, r.Step, r.Unit, r.ReadOnly, r.Group, r.Slot, r.Quick)
	}
	return b.String()
}

// Snap is the legal value nearest x for a range row: on a step from Min,
// within Min and Max. A slider drags through every value between; what it
// sends must be one the daemon accepts.
func Snap(r Row, x float64) int {
	step := max(r.Step, 1)
	v := r.Min + int(math.Round((x-float64(r.Min))/float64(step)))*step
	return min(max(v, r.Min), r.Max-(r.Max-r.Min)%step)
}

// ValueText is a row's value as text: a read-only row's readout, and a
// slider's. A choice shows its label, falling back to the number when the
// value is none of the choices; a range shows the number and unit; a switch
// says On or Off. "" while the value is unknown.
func ValueText(r Row) string {
	if !r.Known {
		return ""
	}
	switch r.Kind {
	case api.ToggleKindChoice:
		for _, c := range r.Choices {
			if c.Value == r.Value {
				return c.Label
			}
		}
		return strconv.Itoa(r.Value)
	case api.ToggleKindRange:
		if r.Unit != "" {
			return fmt.Sprintf("%d %s", r.Value, r.Unit)
		}
		return strconv.Itoa(r.Value)
	}
	if r.On {
		return "On"
	}
	return "Off"
}

// EmptyReason is the text to show in place of an empty row set, saying which
// kind of nothing this is.
//
// Three of them are distinguishable and they call for different responses from
// the user, which is the whole reason this is not one string: a daemon that was
// down when the window opened is fixed by starting it, a device with no
// firmware toggles is fixed by nothing, and a device whose toggles are all of
// some kind this build cannot render is a voltaire limitation and should say
// so rather than claiming the machine has no settings.
//
// It speaks for the FIRMWARE card, so only the toggles no group claims count.
// Returns "" when there is nothing to explain — the caller has rows to draw.
func EmptyReason(doc *api.DeviceInfo) string {
	ungrouped := func(r Row) bool { return r.Group == "" }
	if slices.ContainsFunc(Rows(doc, nil), ungrouped) {
		return ""
	}
	switch {
	case doc == nil:
		return "The voltaire daemon was not running when this window opened, " +
			"so its list of firmware settings is unknown. Start the daemon and reopen."
	case slices.ContainsFunc(doc.Toggles, func(t api.ToggleInfo) bool { return t.Group == "" }):
		return "This device's firmware settings are of a kind this version of " +
			"voltaire cannot show yet."
	default:
		return "This device exposes no firmware settings voltaire can change."
	}
}

// ShowFirmwareCard reports whether the Settings page builds its FIRMWARE card.
// A device whose document lists no ungrouped toggles has nothing for it to
// hold, and the page's other cards are reason enough to keep the page — so
// the card goes, rather than staying to explain its own emptiness. A nil
// document keeps it: the daemon did not answer, and EmptyReason's "start the
// daemon" is the one empty state the user can act on.
func ShowFirmwareCard(doc *api.DeviceInfo) bool {
	return doc == nil || slices.ContainsFunc(doc.Toggles, func(t api.ToggleInfo) bool { return t.Group == "" })
}

// RebootNotice is the banner text for a firmware setting that is waiting on a
// restart, or "" when there is nothing to say.
//
// It is gated on a *known* true, which is the whole point of api.State's
// PendingReboot being a pointer. Absent means the device cannot say — no
// firmware interface, a pre-2.0 daemon, or a failed read — and drawing
// "everything is applied" from that would be a claim nothing established. The
// banner appears only when the firmware positively reports something pending.
//
// The wording avoids naming which setting, because the firmware does not say:
// asus-armoury exposes one flag for the whole interface, not one per attribute.
// Promising more than that would send the user looking for a row to fix.
func RebootNotice(st *api.State) string {
	if st == nil || st.PendingReboot == nil || !*st.PendingReboot {
		return ""
	}
	return "A firmware setting has changed and takes effect after a restart."
}
