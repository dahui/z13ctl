// Package plugin is the SDK for voltaire plugins: separate programs that give
// voltaire hardware support its compiled-in drivers lack.
//
// The voltaire daemon starts a plugin as a child process when the machine's
// device file gives it a capability (method = "plugin:<id>"), and speaks to
// it in newline-delimited JSON over the plugin's stdin and stdout (see
// Message). Nothing else starts one: the voltaire CLI and setup report a
// plugin-backed capability as unavailable when the daemon is not running.
//
// A plugin is a Plugin value handed to Serve from main:
//
//	func main() {
//		err := plugin.Serve(&plugin.Plugin{
//			ID:      "fakehw",
//			Init:    initFromParams,
//			Fans:    fans{},
//			Toggles: features{},
//		})
//		if err != nil {
//			log.Fatal(err)
//		}
//	}
//
// Serve answers the handshake, dispatches each request to the handler for its
// class and returns when the daemon is done with the plugin. Handlers run one
// at a time, in the order the requests arrive, unless Plugin.Concurrent is
// set, so a plugin needs no locking of its own.
//
// The daemon gives every request a deadline (one second for reads, three for
// writes, less while the machine is going to sleep). A plugin that misses one
// is stopped and restarted, and everything it served fails until it is back,
// so a handler must not block on anything slower than the hardware it talks
// to. Hardware state is the plugin's: the daemon re-applies what it owns
// after a restart, and does not touch the hardware when the plugin exits, so
// a plugin that must hand its hardware back to firmware does so in
// OnShutdown.
package plugin

// plugin.go — the Plugin value, its handler interfaces, and Serve.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"sync"
	"syscall"
)

// Errors a handler returns to give the daemon a code rather than a message.
var (
	// ErrUnsupported: this op is not implemented, or not on this machine.
	// The daemon skips it, as it does for a compiled-in driver.
	ErrUnsupported = errors.New("plugin: not supported")
	// ErrNotOffered: a profile name this plugin does not offer.
	ErrNotOffered = errors.New("plugin: profile not offered")
)

// Plugin is a plugin: its id, its handshake, and a handler for each class it
// serves. A nil handler is a class the plugin does not serve.
type Plugin struct {
	// ID is the plugin's id, as its manifest names it. Hello must name the
	// same id, or the handshake is refused.
	ID string

	// Init runs once, on the daemon's hello, with what the device file gives
	// the plugin: it finds the hardware (from Hello.Classes' params) and
	// returns the static description. Serve fills in Describe.Classes. host
	// is for pressing buttons, from Init's own goroutines or any other; a
	// press is accepted once Init has returned. An error refuses the
	// handshake: at daemon start the plugin is then stopped, its classes
	// unavailable with the error as the reason, until the daemon restarts or
	// reloads (a plugin that crashes after it was up is restarted instead).
	// Keep errors for faults; a class that cannot work on this machine
	// belongs in Describe.Unavailable. nil returns an empty description.
	Init func(h Hello, host *Host) (Describe, error)

	Fans      FanHandler
	Power     PowerHandler
	Profiles  ProfileHandler
	Lighting  LightingHandler
	Toggles   ToggleHandler
	Battery   BatteryHandler
	Rumble    RumbleHandler
	Telemetry TelemetryHandler

	// OnSleep and OnResume run on the daemon's sleep and resume
	// notifications, in order with the handlers. Either may be nil.
	OnSleep, OnResume func()
	// OnShutdown runs once when the plugin is done: on the daemon's
	// shutdown notification, when stdin closes, or on SIGTERM or SIGINT
	// (Serve only). It runs after the handler in flight returns. nil does
	// nothing.
	OnShutdown func()

	// Concurrent runs each request in its own goroutine instead of one at a
	// time. The plugin then does its own locking.
	Concurrent bool
}

// Handlers, one per class. Each method answers one op (wire.go).
type (
	// FanHandler serves the fans class.
	FanHandler interface {
		RPM() ([]int, error)
		Mode() (FanMode, error)
		// ApplyCurve sets a custom curve and verifies it took.
		ApplyCurve(points []FanCurvePoint) error
		LiveCurve() ([]FanCurvePoint, error)
		// Release hands the fans back to the firmware's own control.
		Release() error
	}
	// PowerHandler serves the power class. The daemon checks every limit
	// against the device file's envelope before Apply sees it.
	PowerHandler interface {
		Read() (TDPState, error)
		Apply(s TDPState) error
	}
	// ProfileHandler serves the profiles class.
	ProfileHandler interface {
		Get() (string, error)
		Set(name string) error
	}
	// LightingHandler serves the lighting class.
	LightingHandler interface {
		Apply(zone string, s LightingState) error
		Off(zone string) error
		SetBrightness(zone string, level int) error
		// PresentZones is the zones whose hardware is attached now.
		PresentZones() ([]string, error)
		// Reopen re-opens the hardware after a hotplug.
		Reopen() error
	}
	// ToggleHandler serves the toggles class. It may also implement
	// RebootPendingHandler and ReleaseHandler.
	ToggleHandler interface {
		Get(id string) (int, error)
		Set(id string, value int) error
	}
	// RebootPendingHandler reports whether a firmware setting waits on a
	// restart. A ToggleHandler that does not implement it cannot say, which
	// is not the same as nothing pending.
	RebootPendingHandler interface {
		PendingReboot() (bool, error)
	}
	// ReleaseHandler hands a tunable toggle back to whoever owned it before
	// the plugin first set it (power-profiles-daemon, the kernel's default):
	// the daemon calls it when no custom profile carries the value any more,
	// and only for a toggle it set. Switching to a firmware profile releases
	// before the profile is written, so power-profiles-daemon's own answer
	// to that write lands after yours.
	//
	// Restore what was there before your first write, and only where the
	// value is still the one you wrote: something else changing it since is
	// its owner taking it back. Keep what you captured where it survives your
	// own restart ($XDG_RUNTIME_DIR), since the daemon restarts a plugin that
	// fails and a restarted one would otherwise capture its own value.
	ReleaseHandler interface {
		Release(id string) error
	}
	// BatteryHandler serves the battery class.
	BatteryHandler interface {
		ChargeLimit() (int, error)
		SetChargeLimit(percent int) error
		Status() (BatteryStatus, error)
	}
	// RumbleHandler serves the rumble class.
	RumbleHandler interface {
		Get() (int, error)
		Set(v int) error
	}
	// TelemetryHandler serves the telemetry class.
	TelemetryHandler interface {
		Sample() (Sample, error)
	}
)

// Host is the plugin's side of the daemon: what a plugin sends unasked.
type Host struct{ s *server }

// Press tells the daemon the button with this id was pressed. The id must be
// one Init described; a press before Init returns, or after the plugin is
// done, is an error.
func (h *Host) Press(id string) error {
	h.s.mu.Lock()
	ready, ok := h.s.ready, slices.Contains(h.s.describe.Buttons, id)
	h.s.mu.Unlock()
	switch {
	case !ready:
		return errors.New("plugin: a press before the handshake finished, or after shutdown")
	case !ok:
		return fmt.Errorf("plugin: button %q was not described", id)
	}
	args, err := json.Marshal(Button{ID: id})
	if err != nil {
		return err
	}
	return h.s.send(Message{Op: OpButton, Args: args})
}

// Serve runs p on the process's stdin and stdout until the daemon is done
// with it. It moves os.Stdout to stderr first, so a stray print cannot
// corrupt the protocol: everything a plugin writes there, and to stderr,
// reaches the daemon's log.
func Serve(p *Plugin) error {
	out := os.Stdout
	os.Stdout = os.Stderr
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return ServeIO(ctx, p, os.Stdin, out)
}

// ServeIO runs p on r and w until the shutdown notification, the end of r,
// or ctx being done, each of which returns nil once OnShutdown has run. A
// line longer than MaxLine, or a read error, returns that error (after
// OnShutdown).
func ServeIO(ctx context.Context, p *Plugin, r io.Reader, w io.Writer) error {
	s := &server{p: p, w: w}
	return s.run(ctx, r)
}

type server struct {
	p  *Plugin
	wm sync.Mutex // serializes lines on w
	w  io.Writer

	mu       sync.Mutex
	describe Describe
	ready    bool // hello answered, not yet shut down
	stopping bool
}

func (s *server) send(m Message) error {
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	s.wm.Lock()
	defer s.wm.Unlock()
	_, err = s.w.Write(append(line, '\n'))
	return err
}

func (s *server) run(ctx context.Context, r io.Reader) error {
	// Cancelled on return, so the reader does not outlive the server.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan Message)
	readErr := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 0, 64*1024), MaxLine+1)
		for sc.Scan() {
			var m Message
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				readErr <- fmt.Errorf("plugin: a line that is not a message: %w", err)
				return
			}
			select {
			case lines <- m:
			case <-ctx.Done():
				return
			}
		}
		readErr <- sc.Err() // nil at EOF
	}()

	var wg sync.WaitGroup
	queue := make(chan func(), 64)
	if !s.p.Concurrent {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range queue {
				job()
			}
		}()
	}
	do := func(job func()) {
		guarded := func() {
			s.mu.Lock()
			stopping := s.stopping
			s.mu.Unlock()
			if !stopping {
				job()
			}
		}
		if s.p.Concurrent {
			wg.Add(1)
			go func() { defer wg.Done(); guarded() }()
			return
		}
		queue <- guarded
	}

	err := s.loop(ctx, lines, readErr, do)

	s.mu.Lock()
	s.stopping, s.ready = true, false
	s.mu.Unlock()
	close(queue)
	wg.Wait()
	if s.p.OnShutdown != nil {
		s.p.OnShutdown()
	}
	return err
}

// loop reads messages until the plugin is done, handing each request and
// notification to do.
func (s *server) loop(ctx context.Context, lines <-chan Message, readErr <-chan error, do func(func())) error {
	helloed := false
	for {
		var m Message
		select {
		case <-ctx.Done():
			return nil
		case err := <-readErr:
			return err
		case m = <-lines:
		}
		switch {
		case m.IsNotification():
			switch m.Op {
			case OpShutdown:
				return nil
			case OpSleep:
				if f := s.p.OnSleep; f != nil {
					do(f)
				}
			case OpResume:
				if f := s.p.OnResume; f != nil {
					do(f)
				}
			}
			// Any other notification is one a later protocol added.
		case !m.IsRequest():
			// A response: the daemon sends none.
		case m.Op == OpHello:
			if helloed {
				_ = s.send(failure(m.ID, &codedError{CodeBadRequest, "hello was already answered"}))
				continue
			}
			res, err := s.hello(m.Args)
			if err != nil {
				_ = s.send(failure(m.ID, err))
				continue
			}
			helloed = true
			_ = s.send(success(m.ID, res))
		case !helloed:
			_ = s.send(failure(m.ID, &codedError{CodeBadRequest, "a request before hello"}))
		default:
			do(func() {
				res, err := s.dispatch(m.Op, m.Args)
				if err != nil {
					_ = s.send(failure(m.ID, err))
					return
				}
				_ = s.send(success(m.ID, res))
			})
		}
	}
}

// hello checks the daemon's hello, runs Init and describes the plugin.
func (s *server) hello(raw json.RawMessage) (HelloResult, error) {
	h, err := decode[Hello](raw)
	if err != nil {
		return HelloResult{}, err
	}
	if h.Protocol != Protocol {
		return HelloResult{}, &codedError{CodeProtocol, fmt.Sprintf("protocol %d, this plugin speaks %d", h.Protocol, Protocol)}
	}
	if h.Plugin != s.p.ID {
		return HelloResult{}, &codedError{CodeProtocol, fmt.Sprintf("hello for plugin %q, this is %q", h.Plugin, s.p.ID)}
	}
	var d Describe
	if s.p.Init != nil {
		if d, err = s.p.Init(h, &Host{s: s}); err != nil {
			return HelloResult{}, err
		}
	}
	d.Classes = s.classes(d)
	s.mu.Lock()
	s.describe, s.ready = d, !s.stopping
	s.mu.Unlock()
	return HelloResult{Protocol: Protocol, Plugin: s.p.ID, Describe: d}, nil
}

// classes is every class p has a handler for, plus buttons when d presses
// any.
func (s *server) classes(d Describe) []string {
	var out []string
	for _, c := range []struct {
		name   string
		served bool
	}{
		{ClassFans, s.p.Fans != nil},
		{ClassPower, s.p.Power != nil},
		{ClassProfiles, s.p.Profiles != nil},
		{ClassLighting, s.p.Lighting != nil},
		{ClassToggles, s.p.Toggles != nil},
		{ClassBattery, s.p.Battery != nil},
		{ClassRumble, s.p.Rumble != nil},
		{ClassTelemetry, s.p.Telemetry != nil},
		{ClassButtons, len(d.Buttons) > 0},
	} {
		if c.served {
			out = append(out, c.name)
		}
	}
	return out
}

// dispatch runs one request on its class's handler.
func (s *server) dispatch(op string, raw json.RawMessage) (any, error) {
	p := s.p
	switch op {
	case OpFansRPM, OpFansMode, OpFansApply, OpFansLive, OpFansRelease:
		if p.Fans == nil {
			return nil, ErrUnsupported
		}
		return fans(p.Fans, op, raw)
	case OpPowerRead, OpPowerApply:
		if p.Power == nil {
			return nil, ErrUnsupported
		}
		if op == OpPowerRead {
			return p.Power.Read()
		}
		return with(raw, p.Power.Apply)
	case OpProfilesGet, OpProfilesSet:
		if p.Profiles == nil {
			return nil, ErrUnsupported
		}
		if op == OpProfilesGet {
			name, err := p.Profiles.Get()
			return Name{Name: name}, err
		}
		return with(raw, func(a Name) error { return p.Profiles.Set(a.Name) })
	case OpLightingApply, OpLightingOff, OpLightingBrightness, OpLightingPresent, OpLightingReopen:
		if p.Lighting == nil {
			return nil, ErrUnsupported
		}
		return lighting(p.Lighting, op, raw)
	case OpTogglesGet, OpTogglesSet, OpTogglesPending, OpTogglesRelease:
		if p.Toggles == nil {
			return nil, ErrUnsupported
		}
		return toggles(p.Toggles, op, raw)
	case OpBatteryLimit, OpBatterySetLimit, OpBatteryStatus:
		if p.Battery == nil {
			return nil, ErrUnsupported
		}
		switch op {
		case OpBatteryLimit:
			v, err := p.Battery.ChargeLimit()
			return Value{Value: v}, err
		case OpBatterySetLimit:
			return with(raw, func(a Value) error { return p.Battery.SetChargeLimit(a.Value) })
		}
		return p.Battery.Status()
	case OpRumbleGet, OpRumbleSet:
		if p.Rumble == nil {
			return nil, ErrUnsupported
		}
		if op == OpRumbleGet {
			v, err := p.Rumble.Get()
			return Value{Value: v}, err
		}
		return with(raw, func(a Value) error { return p.Rumble.Set(a.Value) })
	case OpTelemetrySample:
		if p.Telemetry == nil {
			return nil, ErrUnsupported
		}
		return p.Telemetry.Sample()
	}
	return nil, ErrUnsupported
}

func fans(f FanHandler, op string, raw json.RawMessage) (any, error) {
	switch op {
	case OpFansRPM:
		rpm, err := f.RPM()
		return RPM{RPM: rpm}, err
	case OpFansMode:
		m, err := f.Mode()
		return Mode{Mode: m}, err
	case OpFansApply:
		return with(raw, func(a Curve) error { return f.ApplyCurve(a.Points) })
	case OpFansLive:
		pts, err := f.LiveCurve()
		return Curve{Points: pts}, err
	}
	return nil, f.Release()
}

func lighting(l LightingHandler, op string, raw json.RawMessage) (any, error) {
	switch op {
	case OpLightingApply:
		return with(raw, func(a LightingApply) error { return l.Apply(a.Zone, a.State) })
	case OpLightingOff:
		return with(raw, func(a Zone) error { return l.Off(a.Zone) })
	case OpLightingBrightness:
		return with(raw, func(a Brightness) error { return l.SetBrightness(a.Zone, a.Level) })
	case OpLightingPresent:
		zones, err := l.PresentZones()
		return Zones{Zones: zones}, err
	}
	return nil, l.Reopen()
}

func toggles(t ToggleHandler, op string, raw json.RawMessage) (any, error) {
	switch op {
	case OpTogglesGet:
		a, err := decode[ID](raw)
		if err != nil {
			return nil, err
		}
		v, err := t.Get(a.ID)
		return Value{Value: v}, err
	case OpTogglesSet:
		return with(raw, func(a ToggleSet) error { return t.Set(a.ID, a.Value) })
	case OpTogglesRelease:
		r, ok := t.(ReleaseHandler)
		if !ok {
			return nil, ErrUnsupported
		}
		return with(raw, func(a ID) error { return r.Release(a.ID) })
	}
	rp, ok := t.(RebootPendingHandler)
	if !ok {
		return nil, ErrUnsupported
	}
	pending, err := rp.PendingReboot()
	return Pending{Pending: pending}, err
}

// with decodes raw as A and runs f on it, for an op with no result.
func with[A any](raw json.RawMessage, f func(A) error) (any, error) {
	a, err := decode[A](raw)
	if err != nil {
		return nil, err
	}
	return nil, f(a)
}

// decode reads an op's args; missing or malformed args are a bad request.
func decode[A any](raw json.RawMessage) (A, error) {
	var a A
	if len(raw) == 0 {
		return a, &codedError{CodeBadRequest, "missing args"}
	}
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, &codedError{CodeBadRequest, "malformed args: " + err.Error()}
	}
	return a, nil
}

// codedError is an error the response carries with a code.
type codedError struct{ code, msg string }

func (e *codedError) Error() string { return e.msg }

func success(id uint64, result any) Message {
	m := Message{ID: id, OK: true}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return failure(id, err)
		}
		m.Result = raw
	}
	return m
}

func failure(id uint64, err error) Message {
	m := Message{ID: id, Error: err.Error()}
	var coded *codedError
	switch {
	case errors.As(err, &coded):
		m.Code = coded.code
	case errors.Is(err, ErrUnsupported):
		m.Code = CodeUnsupported
	case errors.Is(err, ErrNotOffered):
		m.Code = CodeNotOffered
	}
	return m
}
