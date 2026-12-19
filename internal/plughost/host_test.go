package plughost

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	api "github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

// handheld gives the fakehw plugin every class it may serve.
const handheld = `
[device]
id = "fake-handheld"
model = "FH1"
[[device.match]]
vendor = "FAKE"
product = "Handheld One"

[fans]
method = "plugin:fakehw"
points = 8
temp_min = 30
temp_max = 100
[fans.params]
root = "/fake"

[power]
method = "plugin:fakehw"
tdp_min = 5
tdp_max_safe = 25
tdp_max_forced = 30
tdp_max_battery = 20
[power.stock_ppt]
quiet = { pl1 = 10, pl2 = 12, fppt = 15 }
balanced = { pl1 = 15, pl2 = 18, fppt = 20 }

[profiles]
method = "plugin:fakehw"
names = ["quiet", "balanced"]
default = "balanced"

[lighting]
method = "plugin:fakehw"

[toggles]
plugins = ["fakehw"]

[battery]
method = "plugin:fakehw"

[rumble]
method = "plugin:fakehw"

[telemetry]
method = "plugin:fakehw"

[[buttons]]
id = "home"
label = "Home button"
default = true
method = "plugin:fakehw"
`

func handheldConfig(t *testing.T) device.Config {
	t.Helper()
	c, err := device.ParseConfig([]byte(handheld))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// rig is a host running the helper plugin in one mode.
type rig struct {
	h               *Host
	state           string
	downs, restarts atomic.Int32
	onAC            atomic.Bool
	logs            *syncBuffer
	cfg             device.Config
}

// fast are options that keep the lifecycle tests short.
func newRig(t *testing.T, mode string, tweak func(*Options)) *rig {
	t.Helper()
	r := &rig{state: t.TempDir(), logs: &syncBuffer{b: &bytes.Buffer{}}, cfg: handheldConfig(t)}
	r.onAC.Store(true)
	t.Setenv("PLUGHOST_HELPER", mode)
	t.Setenv("PLUGHOST_STATE", r.state)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := plugin.Manifest{ID: "fakehw", Name: "Fake", Version: "1.0", Protocol: 1, Exec: []string{exe},
		Classes: []string{"fans", "power", "profiles", "lighting", "toggles", "battery", "rumble", "telemetry", "buttons"},
		Dir:     t.TempDir()}
	opts := Options{
		Log:       slog.New(slog.NewTextHandler(r.logs, nil)),
		OnDown:    func(string) { r.downs.Add(1) },
		OnRestart: func(string) { r.restarts.Add(1) },
		OnAC:      func() (bool, error) { return r.onAC.Load(), nil },
		Backoff:   []time.Duration{20 * time.Millisecond},
		Timeout: func(op string) time.Duration {
			if op == "hello" {
				return 5 * time.Second
			}
			return 300 * time.Millisecond
		},
	}
	if tweak != nil {
		tweak(&opts)
	}
	r.h = New(r.cfg, []plugin.Manifest{m}, opts)
	r.h.Start()
	t.Cleanup(r.h.Stop)
	return r
}

// syncBuffer is a bytes.Buffer safe for the logger's goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  *bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (r *rig) status(t *testing.T) Status {
	t.Helper()
	st := r.h.Status()
	if len(st) != 1 {
		t.Fatalf("status %+v", st)
	}
	return st[0]
}

// eventually waits up to five seconds for cond.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestEveryClassThroughTheDevice: the device assembled with the host has
// every capability, each a driver like any other, reaching the plugin.
func TestEveryClassThroughTheDevice(t *testing.T) {
	r := newRig(t, "ok", nil)
	d, aerr := device.AssembleWith(r.cfg, r.h)
	if aerr != nil {
		t.Fatal(aerr)
	}
	if len(d.Unavailable) != 0 {
		t.Fatalf("unavailable: %+v", d.Unavailable)
	}

	// Fans: the device file's shape, the plugin's PWM ceiling and labels.
	sh := d.Fans.Shape()
	if sh.Points != 8 || sh.PWMMax != 200 || !slices.Equal(sh.Labels, []string{"CPU fan"}) {
		t.Errorf("fan shape %+v", sh)
	}
	if rpm, rerr := d.Fans.ReadRPM(); rerr != nil || !slices.Equal(rpm, []int{1500}) {
		t.Errorf("ReadRPM = %v, %v", rpm, rerr)
	}
	var curve []api.FanCurvePoint
	for i := range 8 {
		curve = append(curve, api.FanCurvePoint{Temp: 30 + 10*i, PWM: 10 * i})
	}
	if err := d.Fans.ApplyCurve(curve); err != nil {
		t.Fatal(err)
	}
	if live, lerr := d.Fans.LiveCurve(); lerr != nil || !slices.Equal(live, curve) {
		t.Errorf("LiveCurve = %v, %v", live, lerr)
	}
	if rm, ok := d.Fans.(Remote); !ok || rm.PluginID() != "fakehw" {
		t.Error("the fans are not marked as a plugin's")
	}

	// Power, through the safety engine: the device file's envelope per
	// source, the plugin's interface name.
	if env := d.Power.Envelope(); env.TDPMaxSafe != 25 || env.Interface != "fakeadj" {
		t.Errorf("AC envelope %+v", env)
	}
	r.onAC.Store(false)
	if env := d.Power.Envelope(); env.TDPMaxForced != 20 {
		t.Errorf("battery envelope TDPMaxForced = %d, want the battery cap", env.TDPMaxForced)
	}
	r.onAC.Store(true)
	if err := d.Power.ApplyTDPSafely(api.TDPState{PL1SPL: 20, PL2SPPT: 20, FPPT: 20}, nil); err != nil {
		t.Fatal(err)
	}
	if s, err := d.Power.Read(); err != nil || s.PL1SPL != 20 {
		t.Errorf("power Read = %+v, %v", s, err)
	}

	// Profiles: the file's names, the plugin's labels, its refusal coded.
	if n := d.Profiles.Names(); !slices.Equal(n, []string{"quiet", "balanced"}) || d.Profiles.Label("quiet") != "Hush" {
		t.Errorf("profiles %v, label %q", n, d.Profiles.Label("quiet"))
	}
	if err := d.Profiles.Set("turbo"); !errors.Is(err, driver.ErrProfileNotOffered) {
		t.Errorf("an unoffered profile: %v", err)
	}
	if err := d.Profiles.Set("quiet"); err != nil {
		t.Fatal(err)
	}
	if p, _ := d.Profiles.Get(); p != "quiet" {
		t.Errorf("profile %q", p)
	}

	// Lighting: the plugin's caps.
	if c := d.Lighting.Caps(); len(c.Zones) != 1 || c.Zones[0].Name != "ring" || c.BrightnessMax != 3 {
		t.Errorf("lighting caps %+v", c)
	}
	if err := d.Lighting.Apply("ring", api.LightingState{Enabled: true, Mode: "static", Color: "ff0000"}); err != nil {
		t.Fatal(err)
	}
	if z := d.Lighting.PresentZones(); !slices.Equal(z, []string{"ring"}) {
		t.Errorf("present zones %v", z)
	}

	// A feature plugin's toggles, namespaced and sourced.
	list := d.Toggles.List()
	if len(list) != 2 || list[0].ID != "fakehw.glow" || list[0].Source != "plugin:fakehw" {
		t.Fatalf("toggles %+v", list)
	}
	if l := list[1]; l.ID != "fakehw.level" || l.Kind != driver.ToggleRange || l.Min != 400 || l.Max != 3000 ||
		l.Step != 100 || l.Unit != "MHz" || l.Group != "Frequency" || !l.Tunable {
		t.Errorf("the range came through as %+v", l)
	}
	if _, err := d.Toggles.Get("glow"); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("the bare id answered: %v", err)
	}

	// Buttons: a press arrives on the watcher.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	presses := make(chan driver.ButtonEvent, 4)
	go func() { _ = d.Buttons.Watch(ctx, presses) }()
	time.Sleep(20 * time.Millisecond) // let the watch register
	if err := d.Toggles.Set("fakehw.glow", 1); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-presses:
		if ev.ID != "home" {
			t.Errorf("press %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Error("no press arrived")
	}
	if v, err := d.Toggles.Get("fakehw.glow"); err != nil || v != 1 {
		t.Errorf("glow = %d, %v", v, err)
	}
	rel, ok := d.Toggles.(driver.ToggleReleaser)
	if !ok {
		t.Fatal("plugin toggles cannot be released")
	}
	if err := rel.Release("fakehw.glow"); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.Toggles.Get("fakehw.glow"); v != 0 {
		t.Errorf("glow = %d after release, want the plugin's 0", v)
	}
	if err := rel.Release("fakehw.level"); !errors.Is(err, driver.ErrUnsupported) {
		t.Errorf("releasing a toggle the plugin does not release = %v, want unsupported", err)
	}

	// Battery: the file's caps, the plugin's readings.
	if s, err := d.Battery.Status(); err != nil || s.Capacity != 64 || s.Charger != driver.ChargerUSBC ||
		s.State != driver.BatteryStateCharging {
		t.Errorf("battery %+v, %v", s, err)
	}

	// Rumble: the plugin's range, enforced here too.
	if lo, hi, _ := d.Rumble.Range(); lo != 0 || hi != 5 {
		t.Errorf("rumble range %d..%d", lo, hi)
	}
	if err := d.Rumble.Set(9); err == nil {
		t.Error("a rumble strength past the range reached the plugin")
	}

	// Telemetry: what is declared, and only that.
	s, err := d.Telemetry.Sample()
	if err != nil {
		t.Fatal(err)
	}
	if s.TempC != 55 || s.PackagePowerW != 12.5 || s.GPUTempC != 0 || s.RPM != nil {
		t.Errorf("sample %+v: want the declared power and temperature, no GPU or RPM", s)
	}
	if d.Telemetry.Info().HistorySeconds != device.DefaultHistorySeconds {
		t.Errorf("history %d", d.Telemetry.Info().HistorySeconds)
	}

	// The plugin's stderr reached the log.
	if !strings.Contains(r.logs.String(), "helper start 1") {
		t.Errorf("stderr not logged: %s", r.logs.String())
	}
}

// TestAMissedDeadlineTakesThePluginDown: a call that is not answered in time
// fails, takes the plugin down so the next call fails at once, and the
// plugin is restarted and works again.
func TestAMissedDeadlineTakesThePluginDown(t *testing.T) {
	r := newRig(t, "hang-once", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := d.Fans.ReadRPM(); err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("a hung call: %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the hung call took %v, past its deadline", took)
	}
	start = time.Now()
	if _, err := d.Fans.ReadMode(); err == nil {
		t.Error("a call while the plugin is down succeeded")
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("a call while down took %v: it should fail at once", took)
	}
	eventually(t, "the restart", func() bool { return r.restarts.Load() == 1 })
	eventually(t, "OnDown", func() bool { return r.downs.Load() == 1 })
	if rpm, err := d.Fans.ReadRPM(); err != nil || rpm[0] != 1500 {
		t.Errorf("after the restart: %v, %v", rpm, err)
	}
	if st := r.status(t); st.State != StateUp || st.Restarts != 1 || st.PID == 0 {
		t.Errorf("status %+v", st)
	}
}

// TestACrashRestarts: a plugin that exits mid-call fails that call, and is
// back after the backoff.
func TestACrashRestarts(t *testing.T) {
	r := newRig(t, "crash-once", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Fans.ReadRPM(); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("a crashing call: %v", err)
	}
	eventually(t, "the restart", func() bool { return r.restarts.Load() == 1 })
	if _, err := d.Fans.ReadRPM(); err != nil {
		t.Errorf("after the restart: %v", err)
	}
}

// TestADifferentDescriptionStopsForGood: clients were told what the first
// handshake said, so a restart that says otherwise is not taken back.
func TestADifferentDescriptionStopsForGood(t *testing.T) {
	r := newRig(t, "change", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.Fans.ReadRPM() // exits on the first start
	eventually(t, "the stop", func() bool { return r.status(t).State == StateStopped })
	if st := r.status(t); !strings.Contains(st.Reason, "differently") {
		t.Errorf("status %+v", st)
	}
	if _, err := d.Fans.ReadRPM(); err == nil {
		t.Error("a stopped plugin answered")
	}
	time.Sleep(100 * time.Millisecond)
	if r.restarts.Load() != 0 {
		t.Error("a plugin that changed its description was taken back")
	}
}

// TestARefusedRestartIsNotRetried: a restart whose handshake is refused
// (another plugin's id) is a fault no retry fixes, so the plugin stays
// stopped rather than restarting forever.
func TestARefusedRestartIsNotRetried(t *testing.T) {
	r := newRig(t, "renamed", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.Fans.ReadRPM() // exits on the first start
	eventually(t, "the stop", func() bool { return r.status(t).State == StateStopped })
	time.Sleep(200 * time.Millisecond) // ten backoffs' worth
	if st := r.status(t); st.State != StateStopped || st.Restarts != 1 || !strings.Contains(st.Reason, "someone-else") {
		t.Errorf("status %+v: want stopped after one restart", st)
	}
}

// TestPluginsThatCannotStart: another plugin's id, a program that is not
// there, and a plugin that is not installed each leave the capabilities
// unavailable with the reason, and the device still assembles.
func TestPluginsThatCannotStart(t *testing.T) {
	r := newRig(t, "other-id", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	if d.Fans != nil || !strings.Contains(d.Missing("fans", ""), "did not start") {
		t.Errorf("fans %v, missing %q", d.Fans, d.Missing("fans", ""))
	}
	if st := r.status(t); st.State != StateStopped || !strings.Contains(st.Reason, "someone-else") {
		t.Errorf("status %+v", st)
	}

	h := New(r.cfg, []plugin.Manifest{{ID: "fakehw", Exec: []string{"/nonexistent/fakehw"}, Dir: t.TempDir()}}, Options{})
	h.Start()
	defer h.Stop()
	if _, err := h.Fans("fakehw", *r.cfg.Fans); !strings.Contains(err.Error(), "cannot run") {
		t.Errorf("a missing program: %v", err)
	}

	h = New(r.cfg, nil, Options{})
	h.Start()
	var u *device.UnavailableError
	if _, err := h.Fans("fakehw", *r.cfg.Fans); !errors.As(err, &u) || !strings.Contains(u.Reason, "not installed") {
		t.Errorf("a plugin that is not installed: %v", err)
	}
	if st := h.Status(); len(st) != 1 || st[0].State != StateStopped {
		t.Errorf("status %+v", st)
	}
}

// TestAClassThePluginCannotServeHere: one the plugin reports unavailable on
// this machine is absent with its reason; the rest are served.
func TestAClassThePluginCannotServeHere(t *testing.T) {
	r := newRig(t, "no-lighting", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	if d.Lighting != nil || d.Missing("lighting", "") != "the ring controller is not attached" {
		t.Errorf("lighting %v, missing %q", d.Lighting, d.Missing("lighting", ""))
	}
	if d.Fans == nil {
		t.Error("the fans went with the lighting")
	}

	// A fan curve of another length fails closed, as a compiled-in
	// driver's mismatch does.
	cfg := r.cfg
	fansCfg := *cfg.Fans
	fansCfg.Points = 6
	cfg.Fans = &fansCfg
	d, err = device.AssembleWith(cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	if d.Fans != nil || !strings.Contains(d.Missing("fans", ""), "8 fan curve points, and the device file 6") {
		t.Errorf("a point-count mismatch: fans %v, missing %q", d.Fans, d.Missing("fans", ""))
	}
}

// TestAToggleNoClientCanDrawIsRefused: a choice with no choices makes the
// plugin's toggles unavailable, with the reason, rather than reach a client
// that would have to guess.
func TestAToggleNoClientCanDrawIsRefused(t *testing.T) {
	r := newRig(t, "bad-toggle", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	if d.Toggles != nil {
		t.Errorf("toggles served: %+v", d.Toggles.List())
	}
	if why := d.Missing("features:fakehw", ""); !strings.Contains(why, "a choice needs choices") {
		t.Errorf("missing %q", why)
	}
}

// TestAClassThePluginDoesNotServe: a device file giving the plugin a class it
// neither serves nor reports unavailable is a packaging fault no restart
// fixes.
func TestAClassThePluginDoesNotServe(t *testing.T) {
	r := newRig(t, "no-battery", nil)
	if st := r.status(t); st.State != StateStopped || !strings.Contains(st.Reason, "gives it battery") {
		t.Errorf("status %+v", st)
	}
}

// TestCapDeadlines: past the sleep deadline a call fails at once, without
// taking the plugin down; lifting the cap restores it.
func TestCapDeadlines(t *testing.T) {
	r := newRig(t, "ok", nil)
	d, err := device.AssembleWith(r.cfg, r.h)
	if err != nil {
		t.Fatal(err)
	}
	r.h.CapDeadlines(time.Now().Add(-time.Second))
	if _, err := d.Fans.ReadRPM(); err == nil || !strings.Contains(err.Error(), "no time left") {
		t.Errorf("past the cap: %v", err)
	}
	r.h.CapDeadlines(time.Time{})
	if _, err := d.Fans.ReadRPM(); err != nil {
		t.Errorf("with the cap lifted: %v", err)
	}
	if r.downs.Load() != 0 {
		t.Error("the cap took the plugin down")
	}
}

// TestStopIsGraceful: a plugin is told to shut down and gets to run its
// OnShutdown; one that will not exit is killed.
func TestStopIsGraceful(t *testing.T) {
	r := newRig(t, "ok", nil)
	r.h.Stop()
	if _, err := os.Stat(filepath.Join(r.state, "shutdown")); err != nil {
		t.Errorf("OnShutdown did not run: %v", err)
	}
	if st := r.status(t); st.State != StateStopped || st.PID != 0 {
		t.Errorf("status %+v", st)
	}
	if r.downs.Load() != 0 || r.restarts.Load() != 0 {
		t.Error("a stop was treated as a crash")
	}

	hung := newRig(t, "hang", nil)
	d, err := device.AssembleWith(hung.cfg, hung.h)
	if err != nil {
		t.Fatal(err)
	}
	// A call stuck in the plugin, then the stop: the SDK waits for the
	// handler, so only SIGKILL ends it.
	go func() { _, _ = d.Fans.ReadRPM() }()
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	hung.h.Stop()
	if took := time.Since(start); took > shutdownGrace+terminateGrace+2*time.Second {
		t.Errorf("stopping a hung plugin took %v", took)
	}
}

func TestOpTimeouts(t *testing.T) {
	for op, want := range map[string]time.Duration{
		"hello": helloTimeout, "fans.rpm": readTimeout, "fans.apply": writeTimeout,
		"fans.release": releaseTimeout, "lighting.apply": lightingTimeout,
		"telemetry.sample": sampleTimeout, "power.apply": writeTimeout, "something.new": defaultOpTimeout,
	} {
		if got := opTimeout(op); got != want {
			t.Errorf("%s: %v, want %v", op, got, want)
		}
	}
}

// TestStderrIsRateLimited: a plugin printing in a loop gets a burst of lines
// into the log, then a count of what was dropped.
func TestStderrIsRateLimited(t *testing.T) {
	var logs bytes.Buffer
	now := time.Unix(1000, 0)
	h := &Host{opts: Options{Log: slog.New(slog.NewTextHandler(&logs, nil))}, nowFn: func() time.Time { return now }}
	in := &instance{id: "chatty", h: h}
	// 50 lines in one window, then the clock moves on and one more comes.
	in.logStderr(&chunks{parts: []string{strings.Repeat("spam\n", 50), "later\n"},
		between: func() { now = now.Add(stderrWindow) }})
	out := logs.String()
	if n := strings.Count(out, "line=spam"); n != stderrBurst {
		t.Errorf("%d lines logged, want %d", n, stderrBurst)
	}
	if !strings.Contains(out, "plugin output suppressed") || !strings.Contains(out, "lines=30") {
		t.Errorf("the dropped lines were not counted:\n%s", out)
	}
	if !strings.Contains(out, "line=later") {
		t.Error("a line in the next window was dropped")
	}
}

// chunks is a reader returning each part in turn, running between before
// every part after the first.
type chunks struct {
	parts   []string
	between func()
	n       int
}

func (c *chunks) Read(p []byte) (int, error) {
	if c.n >= len(c.parts) {
		return 0, io.EOF
	}
	if c.n > 0 {
		c.between()
	}
	n := copy(p, c.parts[c.n])
	c.n++
	return n, nil
}

// TestAFeaturePluginGetsItsParams: [toggles.plugin_params.<id>] reaches the
// plugin's hello as its toggles block's params; without it the block is
// empty.
func TestAFeaturePluginGetsItsParams(t *testing.T) {
	cfg := device.Config{Device: device.Meta{ID: "x"}, Toggles: &device.TogglesConfig{
		Plugins:      []string{"glow", "dim"},
		PluginParams: map[string]map[string]any{"glow": {"root": "/tmp/glow"}},
	}}
	if got := helloFor(cfg, "glow").Classes["toggles"].Params["root"]; got != "/tmp/glow" {
		t.Errorf("glow's params root = %v", got)
	}
	if b, ok := helloFor(cfg, "dim").Classes["toggles"]; !ok || b.Params != nil {
		t.Errorf("dim's toggles block = %+v, %v", b, ok)
	}
}
