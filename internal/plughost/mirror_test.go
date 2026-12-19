package plughost

import (
	"reflect"
	"testing"

	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// TestTheProtocolMirrorsTheDriverContract: every field of a driver type a
// plugin fills has a field in the protocol's mirror (by name, or under the
// name listed here), so a field added to the driver contract cannot be left
// unservable by plugins without this test saying so. Fields a plugin does
// not supply, because the device file or the daemon does, are listed with
// why.
func TestTheProtocolMirrorsTheDriverContract(t *testing.T) {
	for _, tc := range []struct {
		driver, mirror any
		renamed        map[string]string // driver field → mirror field
		notFromPlugin  map[string]string // driver field → who supplies it
	}{
		{driver.FanShape{}, apiplugin.FanShape{},
			map[string]string{"SleepReleaseSettle": "SleepReleaseSettleMS"}, nil},
		{driver.LightingCaps{}, apiplugin.LightingCaps{}, nil, nil},
		{driver.LightingZone{}, apiplugin.LightingZone{}, nil, nil},
		{driver.LightingMode{}, apiplugin.LightingMode{}, nil, nil},
		{driver.ToggleSpec{}, apiplugin.ToggleSpec{}, nil,
			map[string]string{"Source": "the host: plugin:<id>"}},
		{driver.BatteryStatus{}, apiplugin.BatteryStatus{}, nil, nil},
		{driver.BatteryCaps{}, apiplugin.BatteryCaps{}, nil, map[string]string{
			"ChargerSource":     "the device file's [battery] charger",
			"ChargingNeedsFlow": "the device file; a plugin reports its state itself",
		}},
		{driver.Sample{}, apiplugin.Sample{}, nil, nil},
		{driver.TelemetryInfo{}, apiplugin.TelemetryInfo{}, nil, nil},
	} {
		dt, mt := reflect.TypeOf(tc.driver), reflect.TypeOf(tc.mirror)
		for i := range dt.NumField() {
			name := dt.Field(i).Name
			if _, ok := tc.notFromPlugin[name]; ok {
				continue
			}
			want := name
			if r, ok := tc.renamed[name]; ok {
				want = r
			}
			if _, ok := mt.FieldByName(want); !ok {
				t.Errorf("driver.%s.%s has no field in apiplugin.%s", dt.Name(), name, mt.Name())
			}
		}
	}
}

// TestToggleSpecConvertsEveryField: a described toggle with every field set
// arrives with every driver field set, so a mirrored field cannot be
// dropped by the conversion.
func TestToggleSpecConvertsEveryField(t *testing.T) {
	in := apiplugin.ToggleSpec{
		ID: "x", Label: "X", Kind: apiplugin.KindRange, Description: "d", Values: []int{1},
		Choices: []apiplugin.ToggleChoice{{Value: 1, Label: "One"}},
		Min:     1, Max: 9, Step: 2, Unit: "MHz", ReadOnly: true, Group: "G", Tunable: true,
		Slot: "cpu-boost", Replace: true, Quick: true,
	}
	iv := reflect.ValueOf(in)
	for i := range iv.NumField() {
		if iv.Field(i).IsZero() {
			t.Fatalf("the fixture leaves apiplugin.ToggleSpec.%s zero", iv.Type().Field(i).Name)
		}
	}
	out := reflect.ValueOf(toggleSpec(in, "p.", "p"))
	for i := range out.NumField() {
		if out.Field(i).IsZero() {
			t.Errorf("driver.ToggleSpec.%s is not carried from the plugin's description", out.Type().Field(i).Name)
		}
	}
}
