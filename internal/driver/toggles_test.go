package driver

// toggles_test.go — the toggle kinds' value rules, the description check,
// and the wire mirror.

import (
	"reflect"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
)

func TestToggleKinds(t *testing.T) {
	choice := ToggleSpec{ID: "c", Kind: ToggleChoice, Choices: []ToggleChoiceValue{{0, "Performance"}, {3, "Power saver"}}}
	rng := ToggleSpec{ID: "r", Kind: ToggleRange, Min: 400, Max: 3000, Step: 100, Unit: "MHz"}
	for _, tc := range []struct {
		spec ToggleSpec
		ok   []int
		bad  []int
		text string
	}{
		{ToggleSpec{Kind: ToggleBool}, []int{0, 1}, []int{2, -1}, "0 or 1"},
		{ToggleSpec{Kind: ToggleBool, Values: []int{0, 1, 2}}, []int{2}, []int{3}, "one of 0, 1, 2"},
		{choice, []int{0, 3}, []int{1, 2}, "0 (Performance) or 3 (Power saver)"},
		{rng, []int{400, 500, 3000}, []int{300, 450, 3100}, "from 400 to 3000 in steps of 100 MHz"},
		{ToggleSpec{Kind: ToggleRange, Min: -5, Max: 5}, []int{-5, 0, 5}, []int{6}, "from -5 to 5"},
		{ToggleSpec{Kind: ToggleBool, ReadOnly: true}, nil, []int{0, 1}, "nothing: it is read-only"},
		{ToggleSpec{Kind: "dial"}, nil, []int{0, 1}, ""},
	} {
		for _, v := range tc.ok {
			if !tc.spec.Accepts(v) {
				t.Errorf("%+v refused %d", tc.spec, v)
			}
		}
		for _, v := range tc.bad {
			if tc.spec.Accepts(v) {
				t.Errorf("%+v accepted %d", tc.spec, v)
			}
		}
		if tc.text != "" && tc.spec.ValuesText() != tc.text {
			t.Errorf("ValuesText = %q, want %q", tc.spec.ValuesText(), tc.text)
		}
	}
}

func TestToggleCheck(t *testing.T) {
	for _, tc := range []struct {
		spec ToggleSpec
		want string // "" for valid
	}{
		{ToggleSpec{Kind: ToggleBool}, ""},
		{ToggleSpec{Kind: ToggleChoice, Choices: []ToggleChoiceValue{{0, "A"}, {1, "B"}}}, ""},
		{ToggleSpec{Kind: ToggleRange, Min: 400, Max: 3000, Step: 100}, ""},
		{ToggleSpec{Kind: ToggleRange, Min: 0, Max: 10}, ""},
		{ToggleSpec{Kind: "dial"}, "unknown kind"},
		{ToggleSpec{Kind: ToggleBool, Min: 1, Max: 2}, "no choices or range"},
		{ToggleSpec{Kind: ToggleChoice}, "needs choices"},
		{ToggleSpec{Kind: ToggleChoice, Choices: []ToggleChoiceValue{{0, ""}}}, "no label"},
		{ToggleSpec{Kind: ToggleChoice, Choices: []ToggleChoiceValue{{0, "A"}, {0, "B"}}}, "not distinct"},
		{ToggleSpec{Kind: ToggleChoice, Choices: []ToggleChoiceValue{{0, "A"}, {1, "A"}}}, "not distinct"},
		{ToggleSpec{Kind: ToggleRange, Min: 5, Max: 5}, "slider"},
		{ToggleSpec{Kind: ToggleRange, Min: 0, Max: 10, Step: 3}, "slider"},
		{ToggleSpec{Kind: ToggleRange, Min: 0, Max: 10, Step: -1}, "slider"},
		{ToggleSpec{Kind: ToggleChoice, Choices: []ToggleChoiceValue{{0, "A"}}, Values: []int{0}}, "a bool's"},
		{ToggleSpec{Kind: ToggleBool, Slot: "cpu-boost", Replace: true, Quick: true}, ""},
		{ToggleSpec{Kind: ToggleBool, Slot: "CPU Boost"}, "not a control id"},
		{ToggleSpec{Kind: ToggleBool, Slot: `x"y`}, "not a control id"},
		{ToggleSpec{Kind: ToggleBool, Replace: true}, "need a slot"},
		{ToggleSpec{Kind: ToggleBool, Quick: true}, "need a slot"},
	} {
		err := tc.spec.Check()
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%+v: %v", tc.spec, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%+v: %v, want %q", tc.spec, err, tc.want)
		}
	}
}

// TestToggleInfoMirrorsTheSpec: every api.ToggleInfo field survives the
// round trip through a ToggleSpec, so a field added to one without the
// other fails here rather than vanishing from the wire.
func TestToggleInfoMirrorsTheSpec(t *testing.T) {
	info := api.ToggleInfo{
		ID: "p.x", Label: "X", Kind: "range", Description: "d", Values: []int{1},
		Choices: []api.ToggleChoice{{Value: 1, Label: "One"}},
		Min:     1, Max: 9, Step: 2, Unit: "MHz", ReadOnly: true, Group: "G", Tunable: true, Source: "plugin:p",
		Slot: "cpu-boost", Replace: true, Quick: true,
	}
	v := reflect.ValueOf(info)
	for i := range v.NumField() {
		if v.Field(i).IsZero() {
			t.Fatalf("the fixture leaves api.ToggleInfo.%s zero: set it, and carry it in Info and SpecOf", v.Type().Field(i).Name)
		}
	}
	if got := SpecOf(info).Info(); !reflect.DeepEqual(got, info) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got, info)
	}
	if got := (ToggleSpec{ID: "x", Kind: ToggleBool}).Info().Source; got != ToggleSourceCore {
		t.Errorf("an empty source served as %q", got)
	}
}
