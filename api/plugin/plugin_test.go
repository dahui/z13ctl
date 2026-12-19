package plugin_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

// rig is the daemon's side of a plugin served over pipes.
type rig struct {
	t      *testing.T
	in     *io.PipeWriter // the plugin's stdin
	out    *bufio.Scanner // the plugin's stdout
	done   chan error     // ServeIO's return
	nextID uint64
	notes  []plugin.Message // notifications read while waiting for a response
}

func serve(t *testing.T, ctx context.Context, p *plugin.Plugin) *rig {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	r := &rig{t: t, in: inW, out: bufio.NewScanner(outR), done: make(chan error, 1)}
	r.out.Buffer(nil, plugin.MaxLine+1)
	go func() {
		err := plugin.ServeIO(ctx, p, inR, outW)
		_ = outW.Close()
		r.done <- err
	}()
	t.Cleanup(func() { _ = inW.Close(); _ = outR.Close() })
	return r
}

func (r *rig) write(m plugin.Message) {
	r.t.Helper()
	line, err := json.Marshal(m)
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := r.in.Write(append(line, '\n')); err != nil {
		r.t.Fatalf("write %s: %v", m.Op, err)
	}
}

// read returns the next line the plugin writes.
func (r *rig) read() plugin.Message {
	r.t.Helper()
	if !r.out.Scan() {
		r.t.Fatalf("the plugin's stdout ended: %v", r.out.Err())
	}
	var m plugin.Message
	if err := json.Unmarshal(r.out.Bytes(), &m); err != nil {
		r.t.Fatalf("a line that is not a message: %s", r.out.Bytes())
	}
	return m
}

// send writes a request and returns its id.
func (r *rig) send(op string, args any) uint64 {
	r.t.Helper()
	r.nextID++
	m := plugin.Message{ID: r.nextID, Op: op}
	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			r.t.Fatal(err)
		}
		m.Args = raw
	}
	r.write(m)
	return r.nextID
}

// call sends a request and waits for its response.
func (r *rig) call(op string, args any) plugin.Message {
	r.t.Helper()
	id := r.send(op, args)
	for {
		m := r.read()
		if m.IsNotification() {
			r.notes = append(r.notes, m)
			continue
		}
		if m.ID != id {
			r.t.Fatalf("%s: response to %d, want %d", op, m.ID, id)
		}
		return m
	}
}

func (r *rig) notify(op string) { r.t.Helper(); r.write(plugin.Message{Op: op}) }

func (r *rig) hello(id string) plugin.Message {
	r.t.Helper()
	return r.call(plugin.OpHello, plugin.Hello{Protocol: plugin.Protocol, Plugin: id, Device: "dev",
		Classes: map[string]plugin.Block{"fans": {Params: map[string]any{"root": "/tmp/x"}}}})
}

// wait returns ServeIO's error, failing if it does not return.
func (r *rig) wait() error {
	r.t.Helper()
	select {
	case err := <-r.done:
		return err
	case <-time.After(5 * time.Second):
		r.t.Fatal("ServeIO did not return")
		return nil
	}
}

// hw is a handler for every class, recording each call.
type hw struct {
	mu    sync.Mutex
	calls []string
	err   error // what every handler returns
}

func (h *hw) note(format string, args ...any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, fmt.Sprintf(format, args...))
	return h.err
}

func (h *hw) log() []string { h.mu.Lock(); defer h.mu.Unlock(); return slices.Clone(h.calls) }

func (h *hw) RPM() ([]int, error)           { return []int{1200, 1300}, h.note("rpm") }
func (h *hw) Mode() (plugin.FanMode, error) { return plugin.FanModeCustom, h.note("mode") }
func (h *hw) ApplyCurve(p []plugin.FanCurvePoint) error {
	return h.note("curve %v", p)
}
func (h *hw) LiveCurve() ([]plugin.FanCurvePoint, error) {
	return []plugin.FanCurvePoint{{Temp: 30, PWM: 10}}, h.note("live")
}
func (h *hw) Release() error                 { return h.note("release") }
func (h *hw) Read() (plugin.TDPState, error) { return plugin.TDPState{PL1SPL: 25}, h.note("read") }
func (h *hw) Apply(s plugin.TDPState) error  { return h.note("tdp %d", s.PL1SPL) }
func (h *hw) Get() (string, error)           { return "quiet", h.note("profile") }
func (h *hw) Set(name string) error          { return h.note("set %s", name) }
func (h *hw) ChargeLimit() (int, error)      { return 80, h.note("limit") }
func (h *hw) SetChargeLimit(p int) error     { return h.note("set limit %d", p) }
func (h *hw) Status() (plugin.BatteryStatus, error) {
	return plugin.BatteryStatus{Capacity: 55, State: "charging"}, h.note("status")
}
func (h *hw) Sample() (plugin.Sample, error) { return plugin.Sample{TempC: 61}, h.note("sample") }

// The lighting, toggle and rumble handlers share method names with others,
// so they are their own types over the same log.
type light struct{ *hw }

func (l light) Apply(zone string, s plugin.LightingState) error {
	return l.note("light %s %s", zone, s.Mode)
}
func (l light) Off(zone string) error               { return l.note("off %s", zone) }
func (l light) SetBrightness(z string, n int) error { return l.note("bright %s %d", z, n) }
func (l light) PresentZones() ([]string, error)     { return []string{"ring"}, l.note("present") }
func (l light) Reopen() error                       { return l.note("reopen") }

type toggle struct{ *hw }

func (t toggle) Get(id string) (int, error)   { return 1, t.note("get %s", id) }
func (t toggle) Set(id string, v int) error   { return t.note("toggle %s %d", id, v) }
func (t toggle) PendingReboot() (bool, error) { return true, t.note("pending") }

type rumble struct{ *hw }

func (r rumble) Get() (int, error) { return 70, r.note("rumble") }
func (r rumble) Set(v int) error   { return r.note("rumble %d", v) }

func everything(h *hw) *plugin.Plugin {
	return &plugin.Plugin{
		ID: "fakehw", Fans: h, Power: h, Profiles: h, Lighting: light{h}, Toggles: toggle{h},
		Battery: h, Rumble: rumble{h}, Telemetry: h,
	}
}

// TestHandshake: hello reaches Init with what the device file gives the
// plugin, and the answer names every class the plugin has a handler for.
func TestHandshake(t *testing.T) {
	var got plugin.Hello
	p := &plugin.Plugin{
		ID:   "fakehw",
		Fans: &hw{},
		Init: func(h plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
			got = h
			return plugin.Describe{Fans: &plugin.FanShape{Points: 8}, Buttons: []string{"qam"}}, nil
		},
		Toggles: toggle{&hw{}},
	}
	r := serve(t, context.Background(), p)
	m := r.hello("fakehw")
	if !m.OK {
		t.Fatalf("hello refused: %s", m.Error)
	}
	var res plugin.HelloResult
	if err := json.Unmarshal(m.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.Protocol != plugin.Protocol || res.Plugin != "fakehw" || res.Describe.Fans.Points != 8 {
		t.Errorf("hello result %+v", res)
	}
	if want := []string{"fans", "toggles", "buttons"}; !slices.Equal(res.Describe.Classes, want) {
		t.Errorf("classes %v, want %v", res.Describe.Classes, want)
	}
	if got.Device != "dev" || got.Classes["fans"].Params["root"] != "/tmp/x" {
		t.Errorf("Init saw %+v", got)
	}
}

// TestHelloRefusals: the handshake is refused, with a code the daemon acts
// on, for another protocol or another plugin's id; a request before it or a
// second hello is a bad request; Init failing refuses it until a retry works.
func TestHelloRefusals(t *testing.T) {
	fail := true
	p := &plugin.Plugin{ID: "fakehw", Init: func(plugin.Hello, *plugin.Host) (plugin.Describe, error) {
		if fail {
			return plugin.Describe{}, errors.New("no hardware yet")
		}
		return plugin.Describe{}, nil
	}}
	r := serve(t, context.Background(), p)
	if m := r.call(plugin.OpFansRPM, nil); m.OK || m.Code != plugin.CodeBadRequest {
		t.Errorf("a request before hello: %+v", m)
	}
	if m := r.call(plugin.OpHello, plugin.Hello{Protocol: 2, Plugin: "fakehw"}); m.OK || m.Code != plugin.CodeProtocol {
		t.Errorf("protocol 2: %+v", m)
	}
	if m := r.hello("other"); m.OK || m.Code != plugin.CodeProtocol {
		t.Errorf("another plugin's hello: %+v", m)
	}
	if m := r.hello("fakehw"); m.OK || m.Code != "" || m.Error != "no hardware yet" {
		t.Errorf("Init failing: %+v", m)
	}
	fail = false
	if m := r.hello("fakehw"); !m.OK {
		t.Errorf("a retried hello after Init failed: %+v", m)
	}
	if m := r.hello("fakehw"); m.OK || m.Code != plugin.CodeBadRequest {
		t.Errorf("a second hello: %+v", m)
	}
}

// TestEveryOpReachesItsHandler: each op decodes its args, calls its handler,
// and answers with the handler's result.
func TestEveryOpReachesItsHandler(t *testing.T) {
	h := &hw{}
	r := serve(t, context.Background(), everything(h))
	r.hello("fakehw")
	for _, tc := range []struct {
		op     string
		args   any
		call   string
		result string
	}{
		{plugin.OpFansRPM, nil, "rpm", `{"rpm":[1200,1300]}`},
		{plugin.OpFansMode, nil, "mode", `{"mode":1}`},
		{plugin.OpFansApply, plugin.Curve{Points: []plugin.FanCurvePoint{{Temp: 40, PWM: 90}}}, "curve [{40 90}]", ``},
		{plugin.OpFansLive, nil, "live", `{"points":[{"temp":30,"pwm":10}]}`},
		{plugin.OpFansRelease, nil, "release", ``},
		{plugin.OpPowerRead, nil, "read", `{"pl1_spl":25,"pl2_sppt":0,"fppt":0,"apu_sppt":0,"platform_sppt":0}`},
		{plugin.OpPowerApply, plugin.TDPState{PL1SPL: 30}, "tdp 30", ``},
		{plugin.OpProfilesGet, nil, "profile", `{"name":"quiet"}`},
		{plugin.OpProfilesSet, plugin.Name{Name: "turbo"}, "set turbo", ``},
		{plugin.OpLightingApply, plugin.LightingApply{Zone: "ring", State: plugin.LightingState{Mode: "static"}}, "light ring static", ``},
		{plugin.OpLightingOff, plugin.Zone{Zone: "ring"}, "off ring", ``},
		{plugin.OpLightingBrightness, plugin.Brightness{Zone: "ring", Level: 2}, "bright ring 2", ``},
		{plugin.OpLightingPresent, nil, "present", `{"zones":["ring"]}`},
		{plugin.OpLightingReopen, nil, "reopen", ``},
		{plugin.OpTogglesGet, plugin.ID{ID: "glow"}, "get glow", `{"value":1}`},
		{plugin.OpTogglesSet, plugin.ToggleSet{ID: "glow", Value: 0}, "toggle glow 0", ``},
		{plugin.OpTogglesPending, nil, "pending", `{"pending":true}`},
		{plugin.OpBatteryLimit, nil, "limit", `{"value":80}`},
		{plugin.OpBatterySetLimit, plugin.Value{Value: 60}, "set limit 60", ``},
		{plugin.OpBatteryStatus, nil, "status", `{"capacity":55,"health_percent":0,"on_ac":false,"ac_known":false,"power_now_w":0,"state":"charging"}`},
		{plugin.OpRumbleGet, nil, "rumble", `{"value":70}`},
		{plugin.OpRumbleSet, plugin.Value{Value: 40}, "rumble 40", ``},
		{plugin.OpTelemetrySample, nil, "sample", `{"temp_c":61}`},
	} {
		before := len(h.log())
		m := r.call(tc.op, tc.args)
		if !m.OK {
			t.Errorf("%s: %s (%s)", tc.op, m.Error, m.Code)
			continue
		}
		if got := h.log()[before:]; len(got) != 1 || got[0] != tc.call {
			t.Errorf("%s: handler calls %q, want %q", tc.op, got, tc.call)
		}
		if string(m.Result) != tc.result {
			t.Errorf("%s: result %s, want %s", tc.op, m.Result, tc.result)
		}
	}
}

// TestErrorCodes: the two sentinels become codes, wrapped or not; any other
// error is a plain failure; an op the plugin does not serve, or does not
// know, is unsupported; bad args are a bad request.
func TestErrorCodes(t *testing.T) {
	h := &hw{}
	p := everything(h)
	p.Rumble = nil
	p.Toggles = struct{ plugin.ToggleHandler }{toggle{h}} // hides PendingReboot
	r := serve(t, context.Background(), p)
	r.hello("fakehw")
	for name, tc := range map[string]struct {
		err  error
		op   string
		args any
		code string
	}{
		"unsupported":            {plugin.ErrUnsupported, plugin.OpFansRPM, nil, plugin.CodeUnsupported},
		"wrapped not offered":    {fmt.Errorf("x: %w", plugin.ErrNotOffered), plugin.OpProfilesSet, plugin.Name{Name: "x"}, plugin.CodeNotOffered},
		"a plain failure":        {errors.New("EIO"), plugin.OpFansRPM, nil, ""},
		"a class not served":     {nil, plugin.OpRumbleGet, nil, plugin.CodeUnsupported},
		"an op not known":        {nil, "fans.spin", nil, plugin.CodeUnsupported},
		"no RebootPending":       {nil, plugin.OpTogglesPending, nil, plugin.CodeUnsupported},
		"missing args":           {nil, plugin.OpPowerApply, nil, plugin.CodeBadRequest},
		"args of the wrong type": {nil, plugin.OpPowerApply, "thirty", plugin.CodeBadRequest},
	} {
		h.err = tc.err
		m := r.call(tc.op, tc.args)
		if m.OK || m.Code != tc.code || m.Error == "" {
			t.Errorf("%s: %+v, want a failure with code %q", name, m, tc.code)
		}
	}
}

// TestHooksRunInOrderWithHandlers: sleep and resume run between the
// requests around them, not beside them.
func TestHooksRunInOrderWithHandlers(t *testing.T) {
	h := &hw{}
	p := everything(h)
	p.OnSleep = func() { _ = h.note("sleep") }
	p.OnResume = func() { _ = h.note("resume") }
	r := serve(t, context.Background(), p)
	r.hello("fakehw")
	r.call(plugin.OpFansRelease, nil)
	r.notify(plugin.OpSleep)
	r.notify(plugin.OpResume)
	r.call(plugin.OpFansRPM, nil)
	if got := h.log(); !slices.Equal(got, []string{"release", "sleep", "resume", "rpm"}) {
		t.Errorf("order %v", got)
	}
}

// TestEveryWayOutRunsOnShutdownOnce: the shutdown notification, stdin
// closing and the context ending each end ServeIO cleanly, OnShutdown once.
func TestEveryWayOutRunsOnShutdownOnce(t *testing.T) {
	for _, way := range []string{"notification", "eof", "context"} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		r := serve(t, ctx, &plugin.Plugin{ID: "fakehw", OnShutdown: func() { calls++ }})
		r.hello("fakehw")
		switch way {
		case "notification":
			r.notify(plugin.OpShutdown)
		case "eof":
			_ = r.in.Close()
		case "context":
			cancel()
		}
		if err := r.wait(); err != nil || calls != 1 {
			t.Errorf("%s: ServeIO = %v, OnShutdown ran %d times", way, err, calls)
		}
		cancel()
	}
}

// TestShutdownWaitsForTheHandlerInFlight: OnShutdown never runs beside a
// handler, which may be part-way through a hardware write.
func TestShutdownWaitsForTheHandlerInFlight(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{})
	var order []string
	var mu sync.Mutex
	add := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }
	p := &plugin.Plugin{ID: "fakehw",
		Fans:       blockingFans{started: started, release: release, done: func() { add("handler") }},
		OnShutdown: func() { add("shutdown") },
	}
	r := serve(t, context.Background(), p)
	r.hello("fakehw")
	r.send(plugin.OpFansRelease, nil)
	<-started
	// Queued behind the handler: once the shutdown is read it must not run.
	r.send(plugin.OpFansRPM, nil)
	r.notify(plugin.OpShutdown)
	go func() {
		// Drain the response so the handler's write does not block.
		for r.out.Scan() {
		}
	}()
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	early := slices.Clone(order)
	mu.Unlock()
	if len(early) != 0 {
		t.Errorf("before the handler returned: %v", early)
	}
	close(release)
	if err := r.wait(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(order, []string{"handler", "shutdown"}) {
		t.Errorf("order %v, want the handler in flight and nothing queued behind it", order)
	}
}

type blockingFans struct {
	plugin.FanHandler
	started, release chan struct{}
	done             func()
}

func (b blockingFans) Release() error {
	close(b.started)
	<-b.release
	b.done()
	return nil
}

func (b blockingFans) RPM() ([]int, error) { b.done(); return nil, nil }

// TestSerialUnlessConcurrent: by default a second request waits for the
// first handler; with Concurrent it does not.
func TestSerialUnlessConcurrent(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		release := make(chan struct{})
		started := make(chan struct{})
		p := &plugin.Plugin{ID: "fakehw", Concurrent: concurrent,
			Fans: blockingFans{started: started, release: release, done: func() {}}}
		r := serve(t, context.Background(), p)
		r.hello("fakehw")
		r.send(plugin.OpFansRelease, nil)
		<-started
		second := r.send(plugin.OpFansRPM, nil)
		got := make(chan plugin.Message, 2)
		go func() {
			for {
				if !r.out.Scan() {
					return
				}
				var m plugin.Message
				_ = json.Unmarshal(r.out.Bytes(), &m)
				got <- m
			}
		}()
		var answered bool
		select {
		case m := <-got:
			answered = m.ID == second
		case <-time.After(100 * time.Millisecond):
		}
		if answered != concurrent {
			t.Errorf("concurrent %v: the second request answered while the first ran: %v", concurrent, answered)
		}
		close(release)
		_ = r.in.Close()
		_ = r.wait()
	}
}

// TestPress: a press reaches the daemon as a notification, only for a
// described button, and only between the handshake and the shutdown.
func TestPress(t *testing.T) {
	var host *plugin.Host
	p := &plugin.Plugin{ID: "fakehw", Init: func(_ plugin.Hello, h *plugin.Host) (plugin.Describe, error) {
		host = h
		if err := h.Press("qam"); err == nil {
			t.Error("a press inside Init was accepted")
		}
		return plugin.Describe{Buttons: []string{"qam"}}, nil
	}}
	r := serve(t, context.Background(), p)
	r.hello("fakehw")
	// io.Pipe has no buffer, so the press blocks until it is read.
	pressed := make(chan error, 1)
	go func() { pressed <- host.Press("qam") }()
	m := r.read()
	if err := <-pressed; err != nil {
		t.Fatal(err)
	}
	if !m.IsNotification() || m.Op != plugin.OpButton || string(m.Args) != `{"id":"qam"}` {
		t.Errorf("the press arrived as %+v", m)
	}
	// An accepted press would block on the unread pipe.
	go func() { pressed <- host.Press("other") }()
	select {
	case err := <-pressed:
		if err == nil {
			t.Error("a press of an undescribed button was accepted")
		}
	case <-time.After(time.Second):
		t.Fatal("a press of an undescribed button was sent")
	}
	r.notify(plugin.OpShutdown)
	_ = r.wait()
	if err := host.Press("qam"); err == nil {
		t.Error("a press after shutdown was accepted")
	}
}

// TestALineTooLongEndsTheServer: the line cap is enforced, and the plugin
// still gets its OnShutdown.
func TestALineTooLongEndsTheServer(t *testing.T) {
	ran := false
	r := serve(t, context.Background(), &plugin.Plugin{ID: "fakehw", OnShutdown: func() { ran = true }})
	// A valid message, so only its length is wrong.
	pad := plugin.MaxLine - len(`{"op":"sleep","args":""}`) + 1
	line := `{"op":"sleep","args":"` + strings.Repeat("x", pad) + `"}` + "\n"
	go func() { _, _ = r.in.Write([]byte(line)) }()
	if err := r.wait(); !errors.Is(err, bufio.ErrTooLong) || !ran {
		t.Errorf("ServeIO = %v, OnShutdown ran %v", err, ran)
	}
}

// TestWireNamesAreComplete: every field of every type on the wire has a JSON
// name, and no two in one type share one, so a field cannot silently travel
// under Go's default name or shadow another.
func TestWireNamesAreComplete(t *testing.T) {
	for _, v := range []any{
		plugin.Message{}, plugin.Hello{}, plugin.Block{}, plugin.HelloResult{}, plugin.Describe{},
		plugin.FanShape{}, plugin.PowerHints{}, plugin.ProfileInfo{}, plugin.LightingCaps{},
		plugin.LightingZone{}, plugin.LightingMode{}, plugin.ToggleSpec{}, plugin.BatteryCaps{},
		plugin.BatteryStatus{}, plugin.RumbleRange{}, plugin.TelemetryInfo{}, plugin.Sample{},
		plugin.RPM{}, plugin.Mode{}, plugin.Curve{}, plugin.Name{}, plugin.Zone{},
		plugin.LightingApply{}, plugin.Brightness{}, plugin.Zones{}, plugin.ID{},
		plugin.ToggleSet{}, plugin.Value{}, plugin.Pending{}, plugin.Button{},
	} {
		typ := reflect.TypeOf(v)
		seen := map[string]bool{}
		for i := range typ.NumField() {
			f := typ.Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "" || name == "-" {
				t.Errorf("%s.%s has no JSON name", typ.Name(), f.Name)
				continue
			}
			if name != strings.ToLower(name) {
				t.Errorf("%s.%s: JSON name %q is not lower case", typ.Name(), f.Name, name)
			}
			if seen[name] {
				t.Errorf("%s: two fields named %q", typ.Name(), name)
			}
			seen[name] = true
		}
	}
}
