package plughost

import (
	"reflect"
	"testing"

	apiplugin "github.com/dahui/voltaire/api/v2/plugin"
	"github.com/dahui/voltaire/v2/internal/driver"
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
