// Copyright 2026 Jeff Hagadorn
// SPDX-License-Identifier: Apache-2.0

package lighting

import (
	"testing"

	"github.com/voltaire-app/voltaire/api/v2"
)

func TestResolveMode(t *testing.T) {
	tests := []struct {
		name string
		ls   api.LightingState
		want string
	}{
		{
			// The daemon keeps the previous mode recorded while disabled so that
			// re-enabling restores it. The drawer must still show "off" — showing
			// "breathe" as active while the keyboard is dark is a lie, and it is
			// what made a disabled zone come back looking enabled after a reboot.
			name: "disabled keeps its mode but shows off",
			ls:   api.LightingState{Enabled: false, Mode: "breathe"},
			want: ModeOff,
		},
		{
			name: "disabled with no mode",
			ls:   api.LightingState{Enabled: false},
			want: ModeOff,
		},
		{
			name: "enabled uses its mode",
			ls:   api.LightingState{Enabled: true, Mode: "cycle"},
			want: "cycle",
		},
		{
			// A per-zone entry can legitimately be stored with only some fields
			// set, which used to leave no mode button selected at all.
			name: "enabled with no mode falls back to the default",
			ls:   api.LightingState{Enabled: true},
			want: DefaultMode,
		},
		{
			// A newer daemon may know modes this build does not; pass them through
			// rather than substituting a default the user did not choose.
			name: "unknown mode passes through when enabled",
			ls:   api.LightingState{Enabled: true, Mode: "future-effect"},
			want: "future-effect",
		},
		{
			name: "zero state reads as off",
			ls:   api.LightingState{},
			want: ModeOff,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResolveMode(tt.ls); got != tt.want {
				t.Errorf("ResolveMode(%+v) = %q, want %q", tt.ls, got, tt.want)
			}
		})
	}
}

func TestResolveSpeed(t *testing.T) {
	if got := ResolveSpeed(api.LightingState{Speed: "fast"}); got != "fast" {
		t.Errorf("ResolveSpeed = %q, want fast", got)
	}
	if got := ResolveSpeed(api.LightingState{}); got != DefaultSpeed {
		t.Errorf("ResolveSpeed with no speed = %q, want %q", got, DefaultSpeed)
	}
}

func TestControlsForKnownModes(t *testing.T) {
	tests := []struct {
		mode string
		want Controls
	}{
		{mode: "static", want: Controls{Color1: true, Brightness: true}},
		{mode: "breathe", want: Controls{Color1: true, Color2: true, Speed: true, Brightness: true}},
		{mode: "cycle", want: Controls{Speed: true, Brightness: true}},
		{mode: "rainbow", want: Controls{Speed: true, Brightness: true}},
		{mode: "strobe", want: Controls{Color1: true, Speed: true, Brightness: true}},
		{mode: ModeOff, want: Controls{}},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			if got := fallback.ControlsFor(tt.mode); got != tt.want {
				t.Errorf("ControlsFor(%q) = %+v, want %+v", tt.mode, got, tt.want)
			}
		})
	}
}

// Hiding every control for a mode this build does not recognise would make it look
// broken; a newer daemon's mode should still be operable.
func TestControlsForUnknownModeShowsEverything(t *testing.T) {
	got := fallback.ControlsFor("future-effect")
	want := Controls{Color1: true, Color2: true, Speed: true, Brightness: true}
	if got != want {
		t.Errorf("ControlsFor(unknown) = %+v, want %+v", got, want)
	}
	if fallback.ControlsFor("") != want {
		t.Errorf("ControlsFor(empty) should also show everything")
	}
}

// Off must hide everything: leaving a colour swatch or the brightness slider live
// while lighting is disabled invites edits that cannot take effect.
func TestOffHidesEveryControl(t *testing.T) {
	if got := fallback.ControlsFor(ModeOff); got != (Controls{}) {
		t.Errorf("ControlsFor(off) = %+v, want all false", got)
	}
}

// The fallback is what the drawer shows with no daemon; it must say what the
// Z13's daemon would. Every mode that animates needs a speed control and vice
// versa.
func TestAnimatedModesHaveSpeed(t *testing.T) {
	animated := map[string]bool{"breathe": true, "cycle": true, "rainbow": true, "strobe": true}
	for _, m := range fallback.Modes {
		if animated[m.Name] != m.Speed {
			t.Errorf("mode %q: animated=%v but Speed=%v", m.Name, animated[m.Name], m.Speed)
		}
	}
}

func TestKnownMode(t *testing.T) {
	for _, mode := range []string{"static", "breathe", "cycle", "rainbow", "strobe", ModeOff} {
		if !fallback.knownMode(mode) {
			t.Errorf("KnownMode(%q) = false, want true", mode)
		}
	}
	for _, mode := range []string{"", "future-effect", "STATIC"} {
		if fallback.knownMode(mode) {
			t.Errorf("KnownMode(%q) = true, want false", mode)
		}
	}
}

// The controls come from the document: a device that describes a mode as
// taking two colours gets two swatches, whatever this build thinks the name
// means, and its own zones, speeds and scale.
func TestCapsFromTheDocument(t *testing.T) {
	doc := &api.DeviceInfo{Lighting: &api.LightingInfo{
		Zones:  []string{"logo", "rear"},
		Labels: []string{"Logo", ""},
		Modes: []api.LightingMode{
			{Name: "static", Label: "Solid", Color: true, Color2: true},
			{Name: "comet", Label: "Comet", Speed: true},
		},
		Speeds:        []string{"normal"},
		BrightnessMax: 10,
	}}
	c := CapsFrom(doc)
	if len(c.Zones) != 2 || c.Zones[0] != (Zone{"logo", "Logo"}) || c.Zones[1] != (Zone{"rear", "Rear"}) {
		t.Errorf("zones = %+v", c.Zones)
	}
	if got := c.ControlsFor("static"); !got.Color2 {
		t.Errorf("static on this device takes two colours; got %+v", got)
	}
	if got := c.ModeNames(); len(got) != 3 || got[1] != "comet" || got[2] != ModeOff {
		t.Errorf("ModeNames = %v", got)
	}
	if c.Label("static") != "Solid" || c.BrightnessName(7) != "7" || c.BrightnessName(0) != "Off" {
		t.Errorf("labels: %q %q", c.Label("static"), c.BrightnessName(7))
	}
	if fallback.BrightnessName(2) != "Medium" {
		t.Errorf("four-level names lost")
	}

	// Served names win, one per level; a list of the wrong length is ignored
	// rather than misaligned against the scale.
	named := CapsFrom(&api.DeviceInfo{Lighting: &api.LightingInfo{
		Zones: []string{"logo"}, BrightnessMax: 2, BrightnessNames: []string{"off", "dim", "bright"},
	}})
	if named.BrightnessName(1) != "Dim" || named.BrightnessName(2) != "Bright" || named.BrightnessName(0) != "Off" {
		t.Errorf("served names: %q %q", named.BrightnessName(1), named.BrightnessName(2))
	}
	short := CapsFrom(&api.DeviceInfo{Lighting: &api.LightingInfo{
		Zones: []string{"logo"}, BrightnessMax: 2, BrightnessNames: []string{"off", "on"},
	}})
	if short.BrightnessName(1) != "1" {
		t.Errorf("mis-sized names should give the number, got %q", short.BrightnessName(1))
	}
	// A four-level scale whose daemon names nothing still gets the Aura names
	// it always had — but only on four levels.
	if got := CapsFrom(&api.DeviceInfo{Lighting: &api.LightingInfo{Zones: []string{"k"}, BrightnessMax: 3}}).BrightnessName(3); got != "High" {
		t.Errorf("unnamed four-level scale = %q, want High", got)
	}

	// A daemon older than the fields: zones only. The rest is the fallback.
	old := CapsFrom(&api.DeviceInfo{Lighting: &api.LightingInfo{Zones: []string{"keyboard", "lightbar"}}})
	if len(old.Modes) != 5 || old.BrightnessMax != 3 || old.Zones[1].Label != "Lightbar" {
		t.Errorf("older daemon caps = %+v", old)
	}
	// No daemon: the fallback. A device with no lighting: nothing.
	if got := CapsFrom(nil); len(got.Zones) != 2 {
		t.Errorf("no document = %+v, want the fallback", got)
	}
	if got := CapsFrom(&api.DeviceInfo{}); len(got.Zones) != 0 || len(got.Modes) != 0 {
		t.Errorf("no lighting section = %+v, want nothing", got)
	}
}

func TestStateForZone(t *testing.T) {
	global := api.LightingState{Enabled: true, Mode: "static", Color: "FF0000"}
	kb := api.LightingState{Enabled: true, Mode: "breathe", Color: "00FF00"}

	s := &api.State{
		Lighting: global,
		Devices:  map[string]api.LightingState{"keyboard": kb},
	}

	if got := StateForZone(s, "keyboard"); got.Mode != "breathe" {
		t.Errorf("keyboard zone = %+v, want the per-device entry", got)
	}
	// A zone with no per-device entry falls back to the global state.
	if got := StateForZone(s, "lightbar"); got.Mode != "static" {
		t.Errorf("lightbar zone = %+v, want the global entry", got)
	}
	// Nil state must not panic, and must read as disabled.
	got := StateForZone(nil, "keyboard")
	if got != (api.LightingState{}) {
		t.Errorf("StateForZone(nil) = %+v, want the zero state", got)
	}
	if ResolveMode(got) != ModeOff {
		t.Error("the zero state should resolve to off")
	}
}

// A per-device entry stored as disabled must win over an enabled global one, or
// turning off one zone would appear to have failed.
func TestStateForZonePrefersADisabledDeviceEntry(t *testing.T) {
	s := &api.State{
		Lighting: api.LightingState{Enabled: true, Mode: "static"},
		Devices:  map[string]api.LightingState{"lightbar": {Enabled: false}},
	}
	if got := ResolveMode(StateForZone(s, "lightbar")); got != ModeOff {
		t.Errorf("disabled lightbar resolved to %q, want off", got)
	}
}

func TestResolveBrightness(t *testing.T) {
	tests := []struct {
		name string
		ls   api.LightingState
		want int
	}{
		{
			// The exact state a z13ctl 1.x per-zone off writes: LightingState{Enabled:
			// false}, every other field zeroed. Adopting the 0 sent brightness 0 on
			// the next apply, which is the hardware's off level — so re-enabling a
			// zone left the keyboard dark while reporting success.
			name: "disabled with everything zeroed",
			ls:   api.LightingState{Enabled: false},
			want: DefaultBrightness,
		},
		{
			// What `brightness 0` stores on every daemon version: a real effect
			// at the off level. Coming back at 0 is the same trap as above.
			name: "disabled at a stored zero",
			ls:   api.LightingState{Enabled: false, Mode: "breathe", Brightness: 0},
			want: DefaultBrightness,
		},
		{
			// An off that kept the zone's level (any all-device off; a per-zone
			// off from z13ctl 1.4.3 / voltaire 2.0): turning the zone back on
			// resumes it rather than jumping to the default.
			name: "disabled at a stored level comes back at that level",
			ls:   api.LightingState{Enabled: false, Mode: "breathe", Brightness: 1},
			want: 1,
		},
		{
			name: "enabled passes its value through",
			ls:   api.LightingState{Enabled: true, Brightness: 2},
			want: 2,
		},
		{
			name: "enabled at maximum",
			ls:   api.LightingState{Enabled: true, Brightness: 3},
			want: 3,
		},
		{
			// A deliberate slider choice on an enabled zone. Substituting here would
			// misreport the hardware, which is the opposite failure.
			name: "enabled at zero is the user's choice",
			ls:   api.LightingState{Enabled: true, Brightness: 0},
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResolveBrightness(tt.ls); got != tt.want {
				t.Errorf("ResolveBrightness(%+v) = %d, want %d", tt.ls, got, tt.want)
			}
		})
	}
}

// TestResolveBrightnessNeverDarkensAnOffZone is the property that matters: for any
// state the drawer shows as off, the slider must offer a level that actually lights
// the keyboard when the user picks a mode.
func TestResolveBrightnessNeverDarkensAnOffZone(t *testing.T) {
	for stored := -1; stored <= 4; stored++ {
		ls := api.LightingState{Enabled: false, Brightness: stored}
		if got := ResolveBrightness(ls); got <= 0 {
			t.Errorf("stored %d: ResolveBrightness = %d, which leaves the zone dark "+
				"when re-enabled", stored, got)
		}
	}
}

// The zero LightingState is what StateForZone returns when the daemon has told us
// nothing, so it goes down the same path.
func TestResolveBrightnessOfZeroValue(t *testing.T) {
	if got := ResolveBrightness(api.LightingState{}); got != DefaultBrightness {
		t.Errorf("ResolveBrightness(zero) = %d, want %d", got, DefaultBrightness)
	}
}
