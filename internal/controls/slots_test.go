package controls

import (
	"slices"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/settingsui"
)

// slotDoc is a Z13-shaped document: CPU boost and lighting driven by
// voltaire, no TDP slider, and a plugin's toggles in three slots.
func slotDoc() *api.DeviceInfo {
	return &api.DeviceInfo{
		CPU:      &api.CPUInfo{Boost: true},
		Lighting: &api.LightingInfo{},
		Profiles: &api.ProfileInfo{},
		Toggles: []api.ToggleInfo{
			{ID: "boot_sound", Kind: api.ToggleKindBool, Source: "core"},
			{ID: "p.epp", Kind: api.ToggleKindChoice, Choices: []api.ToggleChoice{{Value: 0, Label: "A"}},
				Slot: "cpu-boost", Replace: true, Quick: true, Source: "plugin:p"},
			{ID: "p.min", Kind: api.ToggleKindRange, Min: 400, Max: 3000, Slot: "cpu-boost", Source: "plugin:p"},
			{ID: "rgb.fx", Kind: api.ToggleKindBool, Slot: "lighting", Replace: true, Quick: true, Source: "plugin:rgb"},
			{ID: "p.tdp", Kind: api.ToggleKindRange, Min: 5, Max: 30, Slot: "tdp", Quick: true, Source: "plugin:p"},
			{ID: "p.later", Kind: api.ToggleKindBool, Slot: "a-future-slot", Source: "plugin:p"},
		},
	}
}

func ids(rows []settingsui.Row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.ID)
	}
	return out
}

func control(t *testing.T, id string) Control {
	t.Helper()
	c, ok := Lookup(id)
	if !ok {
		t.Fatalf("no control %q", id)
	}
	return c
}

// TestAReplaceNeverHidesWhatVoltaireDrives: CPU boost is voltaire's own, so
// a plugin asking to replace it is drawn beside it; lighting served by the
// asking plugin is replaced; by another plugin, it is not.
func TestAReplaceNeverHidesWhatVoltaireDrives(t *testing.T) {
	doc := slotDoc()
	boost := SlotOf(doc, nil, control(t, "cpu-boost"))
	if !slices.Equal(ids(boost.Rows), []string{"p.epp", "p.min"}) || boost.Replace {
		t.Errorf("cpu-boost slot %v replace %v: want both rows, beside the switch", ids(boost.Rows), boost.Replace)
	}

	doc.ServedBy = map[string]string{"lighting": "rgb"}
	if s := SlotOf(doc, nil, control(t, "lighting")); !s.Replace {
		t.Error("the plugin serving lighting could not replace its editor")
	}
	doc.ServedBy = map[string]string{"lighting": "someone-else"}
	if s := SlotOf(doc, nil, control(t, "lighting")); s.Replace {
		t.Error("a plugin replaced lighting another plugin serves")
	}
	// No class: nothing but voltaire serves autoswitch, so nothing replaces it.
	doc.Toggles = append(doc.Toggles, api.ToggleInfo{ID: "p.auto", Kind: api.ToggleKindBool,
		Slot: "autoswitch", Replace: true, Source: "plugin:p"})
	doc.Battery = &api.BatteryInfo{}
	if s := SlotOf(doc, nil, control(t, "autoswitch")); s.Replace || len(s.Rows) != 1 {
		t.Errorf("autoswitch slot %+v: drawn beside, never replacing", s)
	}
}

// TestASlotFillsAnAbsentControl: with no TDP slider on the device, the
// plugin's toggle is the slot's whole content on the dashboard; the drawer
// offers the toggle itself, not an empty TDP entry.
func TestASlotFillsAnAbsentControl(t *testing.T) {
	doc := slotDoc()
	tdp := control(t, "tdp")
	if Supports(doc, tdp) {
		t.Fatal("the fixture has a TDP slider")
	}
	s := SlotOf(doc, nil, tdp)
	if !s.Replace || !slices.Equal(ids(s.Rows), []string{"p.tdp"}) {
		t.Errorf("tdp slot %+v", s)
	}
	if InDrawer(doc, tdp) {
		t.Error("the drawer offers a TDP entry with nothing of its own to draw")
	}
	list := []string{"tdp", "p.tdp", "cpu-boost"}
	got, complaints := Resolve(Config{Quickbar: QuickbarConfig{Controls: &list}}, doc)
	if want := []string{"p.tdp", "cpu-boost"}; !slices.Equal(IDsOf(got), want) || len(complaints) != 0 {
		t.Errorf("resolved %v (%v), want %v", IDsOf(got), complaints, want)
	}
}

// TestQuickTogglesAreDrawerEntries: a quick toggle is an entry of its own —
// in the default drawer right after its slot's control when that control is
// there by default, offered (hidden) in the editor otherwise, and a saved
// list naming a plugin that is gone is not a mistake.
func TestQuickTogglesAreDrawerEntries(t *testing.T) {
	doc := slotDoc()
	defaults, _ := Resolve(Config{}, doc)
	// lighting is in the default drawer, so its quick toggle follows it;
	// cpu-boost is opt-in, so p.epp is not shown; p.min is not quick.
	if got := IDsOf(defaults); !slices.Contains(got, "rgb.fx") || slices.Contains(got, "p.epp") || slices.Contains(got, "p.min") {
		t.Errorf("defaults %v", got)
	}
	if i := slices.Index(IDsOf(defaults), "rgb.fx"); i < 1 || IDsOf(defaults)[i-1] != "lighting" {
		t.Errorf("rgb.fx does not follow lighting: %v", IDsOf(defaults))
	}
	rows := EditorRows(nil, doc)
	at := indexOf(rows, "p.epp")
	if at < 0 || rows[at].Shown || !rows[at].Control.Toggle || rows[at].Control.Group != GroupPower {
		t.Errorf("p.epp in the editor: %+v", rows)
	}
	if indexOf(rows, "p.min") >= 0 {
		t.Error("a toggle not marked quick is offered for the drawer")
	}
	// The user turns it on and the plugin is later removed: no complaint,
	// and the saved choice survives an edit for when it returns.
	list := []string{"profile", "p.epp"}
	doc.Toggles = doc.Toggles[:1]
	got, complaints := Resolve(Config{Quickbar: QuickbarConfig{Controls: &list}}, doc)
	if !slices.Equal(IDsOf(got), []string{"profile"}) || len(complaints) != 0 {
		t.Errorf("resolved %v, complaints %v", IDsOf(got), complaints)
	}
	if saved := SavedList(EditorRows(&list, doc), &list, doc); saved == nil || !slices.Contains(*saved, "p.epp") {
		t.Errorf("saved %v: the absent plugin's choice was dropped", saved)
	}
}

// TestSlotted: a known slot takes the row out of its group card; an
// unknown one (a plugin written for a newer voltaire) leaves it there.
func TestSlotted(t *testing.T) {
	want := map[string]bool{"boot_sound": false, "p.epp": true, "p.min": true, "rgb.fx": true, "p.tdp": true, "p.later": false}
	for _, r := range settingsui.Rows(slotDoc(), nil) {
		if Slotted(r) != want[r.ID] {
			t.Errorf("%s: slotted %v", r.ID, Slotted(r))
		}
	}
}

// TestSlotsSignature: a surface rebuilds when a toggle comes, goes or moves,
// or a replace starts to apply, and not on a value change.
func TestSlotsSignature(t *testing.T) {
	doc := slotDoc()
	base := SlotsSignature(doc)
	if base == "" {
		t.Fatal("no signature for a document with slots")
	}
	if SlotsSignature(&api.DeviceInfo{Toggles: doc.Toggles[:1]}) != "" {
		t.Error("a document with no slots has a signature")
	}
	moved := slotDoc()
	moved.Toggles[2].Slot = "lighting"
	served := slotDoc()
	served.ServedBy = map[string]string{"lighting": "rgb"}
	for name, d := range map[string]*api.DeviceInfo{"moved": moved, "served": served} {
		if SlotsSignature(d) == base {
			t.Errorf("%s: signature unchanged", name)
		}
	}
	if s := SlotOf(doc, &api.State{Features: map[string]int{"p.min": 1200}}, control(t, "cpu-boost")); s.Rows[1].Value != 1200 {
		t.Errorf("slot rows carry no values: %+v", s.Rows[1])
	}
}
