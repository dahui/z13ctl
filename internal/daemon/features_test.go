package daemon

// features_test.go — tunable toggles carried by custom profiles: set as an
// edit of the active profile, applied and handed back on activation, put
// back by the reconcile watcher, and released only when voltaire set them.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// memTunables adds a plugin's two tunables to memToggles, with a release
// that puts back the value it found (system), as a plugin does.
type memTunables struct {
	*memToggles
	system  map[string]int
	failSet map[string]bool
}

func (t *memTunables) Set(id string, v int) error {
	if t.failSet[id] {
		return errors.New("plugin down")
	}
	return t.memToggles.Set(id, v)
}

func (t *memTunables) Release(id string) error {
	t.log.write("release %s", id)
	t.values[id] = t.system[id]
	return nil
}

// tunableDaemon is fakeDaemon with p.epp (a choice) and p.min (a range)
// beside the Z13's firmware switches, both at the system's values.
func tunableDaemon(t *testing.T) (*Daemon, *hwLog, *memTunables) {
	t.Helper()
	d, log := fakeDaemon(t)
	mt := d.hw.Toggles.(*memToggles)
	mt.specs = append(mt.specs,
		driver.ToggleSpec{ID: "p.epp", Kind: driver.ToggleChoice, Tunable: true,
			Choices: []driver.ToggleChoiceValue{{Value: 0, Label: "Performance"}, {Value: 1, Label: "Balanced"}, {Value: 2, Label: "Power"}}},
		driver.ToggleSpec{ID: "p.min", Kind: driver.ToggleRange, Tunable: true, Min: 400, Max: 3000, Step: 100},
	)
	mt.values["p.epp"], mt.values["p.min"] = 1, 400
	tt := &memTunables{memToggles: mt, system: map[string]int{"p.epp": 1, "p.min": 400}, failSet: map[string]bool{}}
	d.hw.Toggles = tt
	return d, log, tt
}

func ok(t *testing.T, d *Daemon, req request) {
	t.Helper()
	if resp := d.dispatch(req); !resp.OK {
		t.Fatalf("%s %s: %s", req.Cmd, req.ID, resp.Error)
	}
}

func since(log *hwLog, n int) []string { return log.all()[n:] }

// TestATunableSetIsAProfileEdit: on a firmware profile a bare set makes and
// activates "custom" holding only that value, as a TDP set does; on a named
// profile that is not running it is stored and nothing is written; a
// machine setting refuses a profile.
func TestATunableSetIsAProfileEdit(t *testing.T) {
	d, log, tt := tunableDaemon(t)
	d.state.CustomProfiles = map[string]api.CustomProfile{
		api.DefaultCustomProfile: {TDP: &api.TDPState{PL1SPL: 60, PL2SPPT: 60, FPPT: 60}},
		"battery":                {TDP: &api.TDPState{PL1SPL: 20, PL2SPPT: 32, FPPT: 45}},
	}
	ok(t, d, request{Cmd: api.CmdFeature, ID: "p.epp", Set: "2"})
	if got := d.state.Profile; got != api.DefaultCustomProfile {
		t.Errorf("profile %q, want custom", got)
	}
	if p := d.state.CustomProfiles[api.DefaultCustomProfile]; p.TDP != nil || p.Features["p.epp"] != 2 || len(p.Features) != 1 {
		t.Errorf("custom = %+v, want only the edit (decision 0083)", p)
	}
	if tt.values["p.epp"] != 2 {
		t.Errorf("p.epp = %d, want 2 written", tt.values["p.epp"])
	}

	n := len(log.all())
	ok(t, d, request{Cmd: api.CmdFeature, ID: "p.min", Set: "1200", Profile: "battery"})
	if w := since(log, n); len(w) != 0 {
		t.Errorf("an edit of a profile that is not running wrote %v", w)
	}
	if p := d.state.CustomProfiles["battery"]; p.Features["p.min"] != 1200 || p.TDP == nil {
		t.Errorf("battery = %+v", p)
	}
	if resp := d.dispatch(request{Cmd: api.CmdFeature, ID: "panel_overdrive", Set: "1", Profile: "battery"}); resp.OK ||
		!strings.Contains(resp.Error, "not of a profile") {
		t.Errorf("a firmware switch took a profile: %+v", resp)
	}
}

// TestActivationAppliesAndHandsBack: a profile's values are set; one it does
// not carry is handed back; a firmware profile hands everything back before
// its own write, so power-profiles-daemon's answer to that write lands last.
func TestActivationAppliesAndHandsBack(t *testing.T) {
	d, log, tt := tunableDaemon(t)
	d.state.CustomProfiles = map[string]api.CustomProfile{
		"fast":  {Features: map[string]int{"p.epp": 0, "p.min": 2000}},
		"chill": {Features: map[string]int{"p.epp": 2}},
	}
	ok(t, d, request{Cmd: api.CmdProfile, Set: "fast"})
	if tt.values["p.epp"] != 0 || tt.values["p.min"] != 2000 {
		t.Errorf("after fast: %v", tt.values)
	}
	n := len(log.all())
	ok(t, d, request{Cmd: api.CmdProfile, Set: "chill"})
	if w := since(log, n); !slices.Contains(w, "toggle p.epp=2") || !slices.Contains(w, "release p.min") {
		t.Errorf("fast → chill wrote %v, want p.epp set and p.min handed back", w)
	}
	if tt.values["p.min"] != 400 {
		t.Errorf("p.min = %d, want the system's 400 back", tt.values["p.min"])
	}

	n = len(log.all())
	ok(t, d, request{Cmd: api.CmdProfile, Set: "quiet"})
	w := since(log, n)
	rel, prof := slices.Index(w, "release p.epp"), slices.Index(w, "profile quiet")
	if rel < 0 || prof < 0 || rel > prof {
		t.Errorf("chill → quiet wrote %v, want p.epp handed back before the profile write", w)
	}
	if slices.Contains(w, "release p.min") {
		t.Errorf("handed back p.min twice: %v", w)
	}
}

// TestOnlyWhatVoltaireSetIsHandedBack: a carried value that never applied is
// not released, and a firmware-to-firmware switch releases nothing.
func TestOnlyWhatVoltaireSetIsHandedBack(t *testing.T) {
	d, log, tt := tunableDaemon(t)
	tt.failSet["p.min"] = true
	d.state.CustomProfiles = map[string]api.CustomProfile{"fast": {Features: map[string]int{"p.epp": 0, "p.min": 2000}}}
	ok(t, d, request{Cmd: api.CmdProfile, Set: "fast"})
	n := len(log.all())
	ok(t, d, request{Cmd: api.CmdProfile, Set: "quiet"})
	ok(t, d, request{Cmd: api.CmdProfile, Set: "balanced"})
	w := since(log, n)
	if slices.Contains(w, "release p.min") || strings.Count(strings.Join(w, ","), "release p.") != 1 {
		t.Errorf("wrote %v, want p.epp alone handed back, once", w)
	}
}

// TestReconcilePutsACarriedValueBack: something else changes a carried value
// (power-profiles-daemon writing EPP), and the watcher writes it back; one
// that failed to apply is applied once its plugin answers; nothing happens
// while suspending or on a firmware profile.
func TestReconcilePutsACarriedValueBack(t *testing.T) {
	d, log, tt := tunableDaemon(t)
	tt.failSet["p.min"] = true
	d.state.CustomProfiles = map[string]api.CustomProfile{"fast": {Features: map[string]int{"p.epp": 0, "p.min": 2000}}}
	ok(t, d, request{Cmd: api.CmdProfile, Set: "fast"})

	tt.values["p.epp"] = 1 // PPD's balance_performance
	tt.failSet["p.min"] = false
	d.suspending = true
	n := len(log.all())
	d.reassertFeatures()
	if w := since(log, n); len(w) != 0 {
		t.Errorf("wrote %v while suspending", w)
	}
	d.suspending = false
	d.reassertFeatures()
	if tt.values["p.epp"] != 0 || tt.values["p.min"] != 2000 || !d.featuresApplied["p.min"] {
		t.Errorf("after reconcile: %v (applied %v)", tt.values, d.featuresApplied)
	}
	n = len(log.all())
	d.reassertFeatures()
	if w := since(log, n); len(w) != 0 {
		t.Errorf("an unchanged value was rewritten: %v", w)
	}

	ok(t, d, request{Cmd: api.CmdProfile, Set: "quiet"})
	tt.values["p.epp"] = 2
	n = len(log.all())
	d.reassertFeatures()
	if w := since(log, n); len(w) != 0 {
		t.Errorf("a firmware profile's value was overwritten: %v", w)
	}
}

// TestFeatureReset: on the live profile the value goes and is handed back;
// on a firmware profile there is nothing to reset and no "custom" appears.
func TestFeatureReset(t *testing.T) {
	d, log, tt := tunableDaemon(t)
	d.state.Profile = "balanced"
	ok(t, d, request{Cmd: api.CmdFeatureReset, ID: "p.epp"})
	if _, made := d.state.CustomProfiles[api.DefaultCustomProfile]; made || d.state.Profile != "balanced" {
		t.Errorf("a reset on a firmware profile made custom: %q %v", d.state.Profile, d.state.CustomProfiles)
	}
	ok(t, d, request{Cmd: api.CmdFeature, ID: "p.epp", Set: "0"})
	ok(t, d, request{Cmd: api.CmdFeature, ID: "p.min", Set: "1500"})
	n := len(log.all())
	ok(t, d, request{Cmd: api.CmdFeatureReset, ID: "p.epp"})
	if w := since(log, n); !slices.Equal(w, []string{"release p.epp"}) || tt.values["p.epp"] != 1 {
		t.Errorf("reset wrote %v, p.epp %d", w, tt.values["p.epp"])
	}
	if p := d.state.CustomProfiles[api.DefaultCustomProfile]; len(p.Features) != 1 || p.Features["p.min"] != 1500 {
		t.Errorf("custom = %+v", p)
	}
	if resp := d.dispatch(request{Cmd: api.CmdFeatureReset, ID: "boot_sound"}); resp.OK {
		t.Error("a firmware switch was reset as a tunable")
	}
}

// TestAProfileOfTunablesAloneActivates: Features count as settings.
func TestAProfileOfTunablesAloneActivates(t *testing.T) {
	if (api.CustomProfile{Features: map[string]int{"p.epp": 0}}).Empty() {
		t.Error("a profile carrying a tunable reads as empty")
	}
	p := api.CustomProfile{Features: map[string]int{"p.epp": 0}}
	c := cloneCustomProfile(p)
	c.Features["p.epp"] = 2
	if p.Features["p.epp"] != 0 {
		t.Error("cloneCustomProfile shares the Features map")
	}
}

// TestResetsToStockHandBack: tdp-reset and tuning-reset land on a firmware
// profile by their own route, and hand the tunables back like every other;
// tuning-reset also forgets them, tdp-reset keeps them for a later recall.
func TestResetsToStockHandBack(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		kept bool
	}{{api.CmdTDPReset, true}, {api.CmdTuningReset, false}} {
		t.Run(tc.cmd, func(t *testing.T) {
			d, log, tt := tunableDaemon(t)
			d.state.CustomProfiles = map[string]api.CustomProfile{"fast": {Features: map[string]int{"p.epp": 0}}}
			ok(t, d, request{Cmd: api.CmdProfile, Set: "fast"})
			n := len(log.all())
			ok(t, d, request{Cmd: tc.cmd})
			w := since(log, n)
			rel, prof := slices.Index(w, "release p.epp"), slices.IndexFunc(w, func(s string) bool { return strings.HasPrefix(s, "profile ") })
			if rel < 0 || prof < 0 || rel > prof || tt.values["p.epp"] != 1 {
				t.Errorf("wrote %v, want p.epp handed back before the profile write", w)
			}
			if _, kept := d.state.CustomProfiles["fast"].Features["p.epp"]; kept != tc.kept {
				t.Errorf("fast's p.epp kept = %v, want %v", kept, tc.kept)
			}
		})
	}
}

// TestResettingAValueThatNeverAppliedHandsNothingBack: the profile carries
// p.min, but its plugin refused the write, so the system's value was never
// replaced and there is nothing to hand back.
func TestResettingAValueThatNeverAppliedHandsNothingBack(t *testing.T) {
	d, log, tt := tunableDaemon(t)
	tt.failSet["p.min"] = true
	d.state.CustomProfiles = map[string]api.CustomProfile{"fast": {Features: map[string]int{"p.min": 2000}}}
	ok(t, d, request{Cmd: api.CmdProfile, Set: "fast"})
	n := len(log.all())
	ok(t, d, request{Cmd: api.CmdFeatureReset, ID: "p.min"})
	if w := since(log, n); len(w) != 0 {
		t.Errorf("wrote %v for a value voltaire never set", w)
	}
	if _, kept := d.state.CustomProfiles["fast"].Features["p.min"]; kept {
		t.Error("the reset left the value in the profile")
	}
}
