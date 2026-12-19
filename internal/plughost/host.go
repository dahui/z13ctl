// Package plughost runs plugins for the daemon: one child process per plugin
// the matched device file names, spoken to over its stdin and stdout in the
// api/plugin protocol, and wrapped in adaptors that implement the same
// internal/driver interfaces as a compiled-in driver. Assembly, the handlers,
// the safety engine and every client cannot tell the two apart.
//
// The rules that make an external process safe to put behind those
// interfaces live here:
//
//   - Every call has a deadline (timeouts.go). Missing one stops the process
//     and every call fails at once until it is back, so a sequence under the
//     daemon's hardware lock pays for one timeout at most. While the machine
//     is going to sleep the deadlines are capped to what is left
//     (CapDeadlines).
//   - A plugin that exits or is stopped is restarted with backoff, and the
//     daemon is told (Options.OnDown, OnRestart) so it can make the hardware
//     safe and re-apply what it owns.
//   - What a plugin describes at its first handshake is what clients are
//     told for the daemon's life; a restart that describes itself differently
//     stops it for good.
//   - The numbers are the device file's: fan shape, power envelope, battery
//     range. A plugin adds what only it can know and narrows nothing it
//     should not.
//
// Only the daemon creates a Host. The CLI and setup assemble without one, so
// they never start a plugin.
package plughost

// host.go — the Host: which plugins the device needs, starting and stopping
// them, and device.PluginProvider.

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"sync"
	"time"

	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

// Options tune a Host. The zero value is the daemon's.
type Options struct {
	Log *slog.Logger // default slog.Default()

	// OnDown runs when a plugin that was up goes down, on a goroutine of its
	// own (never the caller's whose call timed out, which may hold the
	// daemon's hardware lock). The daemon makes the hardware safe there: a
	// custom TDP above the safe limit with the fans' plugin gone.
	OnDown func(plugin string)
	// OnRestart runs, on a goroutine of its own, once a plugin that went down
	// is back, so the daemon re-applies what it owns (lighting, charge limit,
	// rumble; the reconcile watcher repairs fan curve and limits).
	OnRestart func(plugin string)

	// OnAC reports whether mains power is attached, for a plugin power
	// limiter's per-source envelope; nil means always AC.
	OnAC func() (bool, error)

	// Backoff is the restart delays, the last repeating; nil for the daemon's
	// (0.5 s doubling to 16 s, then 30 s). HealthyAfter is how long a plugin
	// must stay up for its backoff to start over (default 2 minutes).
	Backoff      []time.Duration
	HealthyAfter time.Duration
	// Timeout overrides the per-op deadline, for tests; nil uses opTimeout.
	Timeout func(op string) time.Duration
}

var defaultBackoff = []time.Duration{
	500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second,
	8 * time.Second, 16 * time.Second, 30 * time.Second,
}

func (o *Options) backoff(n int) time.Duration {
	b := o.Backoff
	if len(b) == 0 {
		b = defaultBackoff
	}
	return b[min(n, len(b)-1)]
}

func (o *Options) healthyAfter() time.Duration {
	if o.HealthyAfter > 0 {
		return o.HealthyAfter
	}
	return 2 * time.Minute
}

// Host runs the plugins one device file names. Start, Stop, CapDeadlines,
// Sleep, Resume and Status do nothing on a nil Host, so a daemon (or test)
// without one needs no checks.
type Host struct {
	opts      Options
	cfg       device.Config
	instances map[string]*instance
	missing   map[string]string // plugin id → why it has no instance
	features  map[string]bool   // plugins bound as feature providers

	mu    sync.Mutex
	until time.Time // CapDeadlines' cap; zero for none
	nowFn func() time.Time
}

// New prepares a Host for cfg's plugins, from the installed ones. A plugin
// cfg names that is not installed has no instance, and its capabilities are
// unavailable with that reason. Nothing is started until Start.
func New(cfg device.Config, installed []plugin.Manifest, opts Options) *Host {
	h := &Host{
		opts: opts, cfg: cfg, nowFn: time.Now,
		instances: map[string]*instance{},
		missing:   map[string]string{},
		features:  map[string]bool{},
	}
	if cfg.Toggles != nil {
		for _, id := range cfg.Toggles.Plugins {
			h.features[id] = true
		}
	}
	for id := range cfg.PluginClasses() {
		i := slices.IndexFunc(installed, func(m plugin.Manifest) bool { return m.ID == id })
		if i < 0 {
			h.missing[id] = fmt.Sprintf("the %s plugin is not installed", id)
			continue
		}
		h.instances[id] = &instance{id: id, m: installed[i], hello: helloFor(cfg, id), h: h}
	}
	return h
}

// helloFor is what the handshake tells plugin id: the device and the blocks
// the device file gives it. A button's params go under its id, since the
// buttons class is several blocks.
func helloFor(cfg device.Config, id string) apiplugin.Hello {
	h := apiplugin.Hello{Protocol: apiplugin.Protocol, Plugin: id, Device: cfg.Device.ID, Classes: map[string]apiplugin.Block{}}
	give := func(class, method string, params map[string]any) {
		if got, ok := device.PluginOf(method); ok && got == id {
			h.Classes[class] = apiplugin.Block{Params: params}
		}
	}
	if c := cfg.Fans; c != nil {
		give(apiplugin.ClassFans, c.Method, c.Params)
	}
	if c := cfg.Power; c != nil {
		give(apiplugin.ClassPower, c.Method, c.Params)
	}
	if c := cfg.Profiles; c != nil {
		give(apiplugin.ClassProfiles, c.Method, c.Params)
	}
	if c := cfg.Lighting; c != nil {
		give(apiplugin.ClassLighting, c.Method, c.Params)
	}
	if c := cfg.Toggles; c != nil {
		give(apiplugin.ClassToggles, c.Method, c.Params)
		if slices.Contains(c.Plugins, id) {
			h.Classes[apiplugin.ClassToggles] = apiplugin.Block{Params: c.PluginParams[id]}
		}
	}
	if c := cfg.Battery; c != nil {
		give(apiplugin.ClassBattery, c.Method, c.Params)
	}
	if c := cfg.Rumble; c != nil {
		give(apiplugin.ClassRumble, c.Method, c.Params)
	}
	if c := cfg.Telemetry; c != nil {
		give(apiplugin.ClassTelemetry, c.Method, c.Params)
	}
	var buttons apiplugin.Block
	for _, b := range cfg.Buttons {
		if got, ok := device.PluginOf(b.Method); ok && got == id {
			buttons.Buttons = append(buttons.Buttons, b.ID)
			if len(b.Params) > 0 {
				if buttons.Params == nil {
					buttons.Params = map[string]any{}
				}
				buttons.Params[b.ID] = b.Params
			}
		}
	}
	if len(buttons.Buttons) > 0 {
		h.Classes[apiplugin.ClassButtons] = buttons
	}
	return h
}

// Start starts every plugin and waits for each handshake (they run in
// parallel). A plugin that does not come up is stopped for good: its
// capabilities are unavailable, with the reason, until the daemon restarts.
func (h *Host) Start() {
	if h == nil {
		return
	}
	var wg sync.WaitGroup
	for _, in := range h.instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := in.start(); err != nil {
				in.stop(fmt.Sprintf("it did not start: %v", err))
				return
			}
			h.log().Info("plugin up", "plugin", in.id, "version", in.m.Version)
		}()
	}
	wg.Wait()
}

// Stop shuts every plugin down and waits for them to exit. Nothing is done
// to the hardware: a plugin that must hand it back does so itself.
func (h *Host) Stop() {
	if h == nil {
		return
	}
	var wg sync.WaitGroup
	for _, in := range h.instances {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in.stop("the daemon is stopping")
		}()
	}
	wg.Wait()
}

// CapDeadlines caps every call's deadline to until, for the sleep path,
// which must finish inside logind's delay; the zero time lifts the cap.
func (h *Host) CapDeadlines(until time.Time) {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.until = until
	h.mu.Unlock()
}

// Sleep tells every running plugin the machine is about to suspend.
func (h *Host) Sleep() { h.notify(apiplugin.OpSleep) }

// Resume tells every running plugin the machine has resumed.
func (h *Host) Resume() { h.notify(apiplugin.OpResume) }

func (h *Host) notify(op string) {
	if h == nil {
		return
	}
	for _, in := range h.instances {
		in.notify(op)
	}
}

// Status is one plugin's state, for `voltaire plugins status`.
type Status struct {
	ID       string
	Version  string
	Packaged bool
	State    State
	Reason   string // why it is down or stopped, or why it has no instance
	Restarts int
	PID      int
	UpSince  time.Time
}

// Status lists every plugin the device file names, by id.
func (h *Host) Status() []Status {
	if h == nil {
		return nil
	}
	var out []Status
	for id, in := range h.instances {
		in.mu.Lock()
		s := Status{ID: id, Version: in.m.Version, Packaged: in.m.Packaged, State: in.state,
			Reason: in.reason, Restarts: in.total}
		if in.state == StateUp {
			s.UpSince = in.upSince
			if in.p != nil && in.p.cmd.Process != nil {
				s.PID = in.p.cmd.Process.Pid
			}
		}
		in.mu.Unlock()
		out = append(out, s)
	}
	for id, reason := range h.missing {
		out = append(out, Status{ID: id, State: StateStopped, Reason: reason})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (h *Host) now() time.Time { return h.nowFn() }

// timeout is op's deadline under the current cap.
func (h *Host) timeout(op string) time.Duration {
	t := opTimeout(op)
	if h.opts.Timeout != nil {
		t = h.opts.Timeout(op)
	}
	h.mu.Lock()
	until := h.until
	h.mu.Unlock()
	if !until.IsZero() {
		t = min(t, until.Sub(h.now()))
	}
	return t
}

// bound returns the running instance serving class for plugin id and what it
// described, or an *device.UnavailableError saying why there is none.
func (h *Host) bound(id, class string) (*instance, apiplugin.Describe, error) {
	unavailable := func(format string, args ...any) error {
		return &device.UnavailableError{Reason: fmt.Sprintf(format, args...)}
	}
	if reason, ok := h.missing[id]; ok {
		return nil, apiplugin.Describe{}, unavailable("%s", reason)
	}
	in := h.instances[id]
	if in == nil {
		return nil, apiplugin.Describe{}, unavailable("the device file does not give the %s plugin %s", id, class)
	}
	in.mu.Lock()
	d, state, reason := in.describe, in.state, in.reason
	in.mu.Unlock()
	if d == nil {
		if state == "" {
			reason = "it has not been started"
		}
		return nil, apiplugin.Describe{}, unavailable("the %s plugin is not running: %s", id, reason)
	}
	if why := d.Unavailable[class]; why != "" {
		return nil, apiplugin.Describe{}, unavailable("%s", why)
	}
	if !slices.Contains(d.Classes, class) {
		return nil, apiplugin.Describe{}, unavailable("the %s plugin does not serve %s", id, class)
	}
	return in, *d, nil
}

// errNoDescription is a served class whose describe block is missing.
var errNoDescription = errors.New("described nothing for it")
