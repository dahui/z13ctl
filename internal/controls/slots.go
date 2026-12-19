package controls

// slots.go — a plugin's toggles drawn with one of these controls instead of
// in their group card on the Settings tab (api.ToggleInfo.Slot): beside the
// control, or in its place. The full window draws every toggle in a slot;
// the drawer draws the ones marked quick, in the slot of a control the
// user's quickbar shows.
//
// The rule that keeps this honest: a toggle may take a control's place only
// where voltaire does not drive that control itself — its capability is
// absent from the device, or the toggle's own plugin serves it
// (api.DeviceInfo.ServedBy). Hiding a control voltaire still restores and
// reconciles would leave two things writing one setting with only one of
// them on screen, so elsewhere the toggle is drawn beside it.

import (
	"strings"

	"github.com/dahui/voltaire/api/v2"
	"github.com/dahui/voltaire/v2/internal/settingsui"
)

// Slot is what one control's slot holds on this device.
type Slot struct {
	// Rows are the toggles drawn with the control, in document order, with
	// their values from the state.
	Rows []settingsui.Row
	// Replace is whether the control's own widgets give way to Rows: its
	// capability is absent, or a toggle asked to replace it and its plugin
	// serves the control's class.
	Replace bool
}

// Quick is the rows the drawer draws: those marked quick.
func (s Slot) Quick() []settingsui.Row {
	var out []settingsui.Row
	for _, r := range s.Rows {
		if r.Quick {
			out = append(out, r)
		}
	}
	return out
}

// SlotOf is what control c's slot holds on this device. session is the
// client's own capabilities, as for Supports.
func SlotOf(info *api.DeviceInfo, st *api.State, c Control, session ...Capability) Slot {
	if info == nil {
		return Slot{}
	}
	var s Slot
	builtIn := Supports(info, c, session...)
	for _, r := range settingsui.Rows(info, st) {
		if r.Slot != c.ID {
			continue
		}
		s.Rows = append(s.Rows, r)
		if t, ok := toggle(info, r.ID); ok && t.Replace && (!builtIn || servesClass(info, c.Class, t.Source)) {
			s.Replace = true
		}
	}
	if len(s.Rows) > 0 && !builtIn {
		s.Replace = true
	}
	return s
}

// Slotted reports whether row r is drawn in a control's slot, and so not in
// its group card. A slot this build does not know leaves the row in its
// group, so a plugin written for a newer voltaire still shows its controls.
func Slotted(r settingsui.Row) bool {
	_, ok := Lookup(r.Slot)
	return r.Slot != "" && ok
}

// Available reports whether control c has anything to draw on this device:
// its own widgets, or a plugin's toggles in its slot. It is Supports widened
// by the slot, for the drawer's resolution and the quickbar editor.
func Available(info *api.DeviceInfo, c Control, session ...Capability) bool {
	return Supports(info, c, session...) || len(SlotOf(info, nil, c, session...).Rows) > 0
}

// SlotsSignature identifies every slot's contents on this device, so a
// surface rebuilds its slots only when a plugin's toggles come, go or move.
func SlotsSignature(info *api.DeviceInfo, session ...Capability) string {
	var b strings.Builder
	for _, c := range defaultOrder {
		s := SlotOf(info, nil, c, session...)
		if len(s.Rows) == 0 {
			continue
		}
		b.WriteString(c.ID)
		if s.Replace {
			b.WriteString(" replaced")
		}
		b.WriteString("\n")
		b.WriteString(settingsui.RowsSignature(s.Rows))
	}
	return b.String()
}

// toggle is the document's toggle with this id.
func toggle(info *api.DeviceInfo, id string) (api.ToggleInfo, bool) {
	for _, t := range info.Toggles {
		if t.ID == id {
			return t, true
		}
	}
	return api.ToggleInfo{}, false
}

// servesClass reports whether the plugin a toggle came from (its Source,
// "plugin:<id>") serves class on this device.
func servesClass(info *api.DeviceInfo, class, source string) bool {
	id, ok := strings.CutPrefix(source, api.ToggleSourcePluginPrefix)
	return ok && class != "" && info.ServedBy[class] == id
}
