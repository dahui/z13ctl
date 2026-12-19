package plughost

// instance.go — one plugin: its process, the line protocol over its pipes,
// and the restart loop.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"sync"
	"syscall"
	"time"

	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

// State is where an instance is in its life.
type State string

// Instance states.
const (
	StateStarting State = "starting" // spawned, hello not yet answered
	StateUp       State = "up"
	StateDown     State = "down"    // exited or killed; a restart is scheduled
	StateStopped  State = "stopped" // for good: shut down, or a fault a restart cannot fix
)

// instance is one running (or restarting) plugin.
type instance struct {
	id    string
	m     plugin.Manifest
	hello apiplugin.Hello
	h     *Host

	mu       sync.Mutex
	state    State
	reason   string // why it is down or stopped
	p        *proc  // the current process; nil when none
	describe *apiplugin.Describe
	upSince  time.Time
	restarts int // consecutive, for the backoff
	total    int // restarts since the daemon started
	nextID   uint64
	pending  map[uint64]chan apiplugin.Message
	presses  map[string][]chan<- driver.ButtonEvent
	retry    *time.Timer
	// scheduled says a restart is pending, so a second failure path (the
	// process dying during the handshake it was failing anyway) does not
	// arm another.
	scheduled bool
}

// proc is one process of an instance.
type proc struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	wmu    sync.Mutex    // serializes lines on stdin
	exited chan struct{} // closed once the process is reaped
}

// errPermanent marks a start failure a restart cannot fix.
type errPermanent struct{ error }

func permanent(format string, args ...any) error {
	return errPermanent{fmt.Errorf(format, args...)}
}

// start spawns the plugin and runs the handshake. It returns once the
// instance is up, or why it is not (an errPermanent when it never will be).
func (in *instance) start() error {
	in.mu.Lock()
	if in.state == StateStopped {
		in.mu.Unlock()
		return errors.New(in.reason)
	}
	in.state = StateStarting
	in.mu.Unlock()

	p, err := in.spawn()
	if err != nil {
		return err
	}
	in.mu.Lock()
	if in.state == StateStopped {
		// Stopped while spawning: this process is not wanted.
		reason := in.reason
		in.mu.Unlock()
		_ = p.stdin.Close()
		terminate(p)
		return errors.New(reason)
	}
	in.p = p
	in.mu.Unlock()

	raw, err := in.call(apiplugin.OpHello, in.hello)
	if err != nil {
		var coded *codedError
		if errors.As(err, &coded) && coded.code == apiplugin.CodeProtocol {
			return permanent("handshake refused: %s", coded.msg)
		}
		return fmt.Errorf("handshake: %w", err)
	}
	var res apiplugin.HelloResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return permanent("handshake answer: %v", err)
	}
	if res.Protocol != apiplugin.Protocol || res.Plugin != in.id {
		return permanent("handshake answered as plugin %q, protocol %d", res.Plugin, res.Protocol)
	}
	for class := range in.hello.Classes {
		if !slices.Contains(res.Describe.Classes, class) && res.Describe.Unavailable[class] == "" {
			return permanent("the device file gives it %s, which it does not serve", class)
		}
	}

	in.mu.Lock()
	defer in.mu.Unlock()
	if in.describe != nil && !reflect.DeepEqual(*in.describe, res.Describe) {
		// Clients were told what the first one said; device-get is static.
		return permanent("it describes itself differently after a restart")
	}
	if in.describe == nil {
		d := res.Describe
		in.describe = &d
	}
	if in.state == StateStopped {
		return errors.New(in.reason)
	}
	in.state, in.reason, in.upSince = StateUp, "", in.h.now()
	return nil
}

// spawn starts the process and its reader and stderr logger.
func (in *instance) spawn() (*proc, error) {
	prog, args := in.m.Command()
	cmd := exec.Command(prog, args...)
	cmd.Dir = in.m.Dir
	// Its own process group, so a terminal's ^C reaches the daemon, which
	// then stops its plugins in order, rather than every plugin at once.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil, permanent("cannot run %s: %v", prog, err)
		}
		return nil, err
	}
	p := &proc{cmd: cmd, stdin: stdin, exited: make(chan struct{})}
	logged := make(chan struct{})
	go func() {
		defer close(logged)
		in.logStderr(stderr)
	}()
	go func() {
		err := in.read(p, stdout)
		<-logged
		_ = cmd.Wait()
		close(p.exited)
		in.lost(p, err)
	}()
	return p, nil
}

// read handles the plugin's stdout until it ends: responses to their
// callers, presses to their watchers.
func (in *instance) read(p *proc, r io.Reader) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), apiplugin.MaxLine+1)
	for sc.Scan() {
		var m apiplugin.Message
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			in.kill(p, "it wrote a line that is not a message")
			return err
		}
		switch {
		case m.IsResponse():
			in.mu.Lock()
			ch := in.pending[m.ID]
			delete(in.pending, m.ID)
			in.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case m.IsNotification() && m.Op == apiplugin.OpButton:
			var b apiplugin.Button
			if json.Unmarshal(m.Args, &b) == nil {
				in.press(b.ID)
			}
		}
	}
	if err := sc.Err(); err != nil {
		in.kill(p, "it wrote a line longer than the protocol allows")
		return err
	}
	return io.EOF
}

// press delivers a button press to the watchers of that button. A press of a
// button the device file did not give the plugin is dropped.
func (in *instance) press(id string) {
	in.mu.Lock()
	watchers := slices.Clone(in.presses[id])
	in.mu.Unlock()
	for _, ch := range watchers {
		select {
		case ch <- driver.ButtonEvent{ID: id}:
		default: // the daemon is behind; a press is not worth blocking the reader
		}
	}
}

// lost runs when p's process is gone: every call waiting on it fails, and
// unless the instance is stopped a restart is scheduled.
func (in *instance) lost(p *proc, err error) {
	in.mu.Lock()
	if in.p != p {
		in.mu.Unlock()
		return
	}
	in.p = nil
	if in.state == StateStopped {
		in.failPendingLocked()
		in.mu.Unlock()
		return
	}
	reason := ""
	if p != nil {
		reason = fmt.Sprintf("it exited (%v)", exitStatus(p.cmd, err))
	}
	wasUp := in.downLocked(reason)
	in.scheduleLocked()
	in.mu.Unlock()
	in.announceDown(wasUp)
}

// downLocked marks the instance down, unless it already is or is stopped,
// failing every call waiting on it; reason is kept only when none is set.
// It reports whether the instance was up, for announceDown. Requires in.mu.
func (in *instance) downLocked(reason string) (wasUp bool) {
	in.failPendingLocked()
	if in.state == StateDown || in.state == StateStopped {
		return false
	}
	wasUp = in.state == StateUp
	if wasUp && in.h.now().Sub(in.upSince) >= in.h.opts.healthyAfter() {
		in.restarts = 0
	}
	if in.reason == "" {
		in.reason = reason
	}
	in.state = StateDown
	return wasUp
}

// failPendingLocked fails every call waiting on the instance. Requires in.mu.
func (in *instance) failPendingLocked() {
	for id, ch := range in.pending {
		close(ch)
		delete(in.pending, id)
	}
}

// announceDown tells the daemon an instance that was up is down. On its own
// goroutine: the caller may be a call that timed out under the daemon's
// hardware lock, which the daemon's handler takes.
func (in *instance) announceDown(wasUp bool) {
	if wasUp && in.h.opts.OnDown != nil {
		go in.h.opts.OnDown(in.id)
	}
}

// scheduleLocked arms the next restart, unless one is armed or the instance
// is stopped. Requires in.mu.
func (in *instance) scheduleLocked() {
	if in.scheduled || in.state == StateStopped {
		return
	}
	delay := in.h.opts.backoff(in.restarts)
	in.restarts++
	in.total++
	in.scheduled = true
	in.retry = time.AfterFunc(delay, in.restart)
	in.h.log().Warn("plugin down", "plugin", in.id, "reason", in.reason, "restart_in", delay)
}

// restart is the scheduled retry after the instance went down.
func (in *instance) restart() {
	in.mu.Lock()
	in.scheduled = false
	in.mu.Unlock()
	err := in.start()
	var perm errPermanent
	switch {
	case err == nil:
		in.h.log().Info("plugin restarted", "plugin", in.id)
		if in.h.opts.OnRestart != nil {
			go in.h.opts.OnRestart(in.id)
		}
	case errors.As(err, &perm):
		in.stop(err.Error())
	default:
		in.mu.Lock()
		p := in.p
		in.reason = err.Error()
		if p == nil {
			// Never spawned, or already lost: arm the next try here (a no-op
			// when lost() armed it).
			if in.state != StateStopped {
				in.state = StateDown
			}
			in.scheduleLocked()
		}
		in.mu.Unlock()
		if p != nil {
			in.kill(p, err.Error()) // lost() arms the next try
		}
	}
}

// call sends one request and waits for its answer, up to the op's deadline
// (capped by the host's sleep deadline). Missing it takes the instance down.
func (in *instance) call(op string, args any) (json.RawMessage, error) {
	timeout := in.h.timeout(op)
	if timeout <= 0 {
		return nil, fmt.Errorf("plugin %s: no time left for %s before sleep", in.id, op)
	}
	in.mu.Lock()
	p := in.p
	if p == nil || (in.state != StateUp && op != apiplugin.OpHello) {
		reason := in.reason
		in.mu.Unlock()
		return nil, fmt.Errorf("plugin %s is not running (%s)", in.id, reason)
	}
	in.nextID++
	id := in.nextID
	ch := make(chan apiplugin.Message, 1)
	if in.pending == nil {
		in.pending = map[uint64]chan apiplugin.Message{}
	}
	in.pending[id] = ch
	in.mu.Unlock()

	if err := in.send(p, apiplugin.Message{ID: id, Op: op}, args); err != nil {
		in.forget(id)
		return nil, fmt.Errorf("plugin %s: %w", in.id, err)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("plugin %s exited during %s", in.id, op)
		}
		if !m.OK {
			return nil, responseError(in.id, m)
		}
		return m.Result, nil
	case <-timer.C:
		in.forget(id)
		in.kill(p, fmt.Sprintf("it missed the %v deadline for %s", timeout, op))
		return nil, fmt.Errorf("plugin %s did not answer %s within %v", in.id, op, timeout)
	}
}

func (in *instance) forget(id uint64) {
	in.mu.Lock()
	delete(in.pending, id)
	in.mu.Unlock()
}

// send writes one message to p, with args marshalled in.
func (in *instance) send(p *proc, m apiplugin.Message, args any) error {
	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			return err
		}
		m.Args = raw
	}
	line, err := json.Marshal(m)
	if err != nil {
		return err
	}
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_, err = p.stdin.Write(append(line, '\n'))
	return err
}

// notify sends a notification if the instance is up; best effort.
func (in *instance) notify(op string) {
	in.mu.Lock()
	p, up := in.p, in.state == StateUp
	in.mu.Unlock()
	if p != nil && up {
		_ = in.send(p, apiplugin.Message{Op: op}, nil)
	}
}

// kill ends p: SIGTERM, then SIGKILL if it has not exited after the grace.
// The instance is down from this moment, so every call fails at once rather
// than waiting on a process that is going; the reader then sees the end of
// stdout and lost() schedules the restart.
func (in *instance) kill(p *proc, reason string) {
	in.mu.Lock()
	wasUp := false
	if in.p == p && in.state != StateStopped {
		in.reason = reason
		wasUp = in.downLocked(reason)
	}
	in.mu.Unlock()
	terminate(p)
	in.announceDown(wasUp)
}

func terminate(p *proc) {
	if p == nil || p.cmd.Process == nil {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	go func() {
		select {
		case <-p.exited:
		case <-time.After(terminateGrace):
			_ = p.cmd.Process.Kill()
		}
	}()
}

// stop shuts the instance down for good: the shutdown notification, stdin
// closed, then SIGTERM and SIGKILL if it does not exit. It returns once the
// process is gone.
func (in *instance) stop(reason string) {
	in.mu.Lock()
	if in.retry != nil {
		in.retry.Stop()
	}
	already := in.state == StateStopped
	in.state, in.reason = StateStopped, reason
	p := in.p
	in.mu.Unlock()
	if !already {
		in.h.log().Info("plugin stopped", "plugin", in.id, "reason", reason)
	}
	if p == nil {
		return
	}
	_ = in.send(p, apiplugin.Message{Op: apiplugin.OpShutdown}, nil)
	_ = p.stdin.Close()
	select {
	case <-p.exited:
		return
	case <-time.After(shutdownGrace):
	}
	terminate(p)
	<-p.exited
}

// watch registers ch for presses of button id until stop is called.
func (in *instance) watch(id string, ch chan<- driver.ButtonEvent) (stop func()) {
	in.mu.Lock()
	if in.presses == nil {
		in.presses = map[string][]chan<- driver.ButtonEvent{}
	}
	in.presses[id] = append(in.presses[id], ch)
	in.mu.Unlock()
	return func() {
		in.mu.Lock()
		defer in.mu.Unlock()
		in.presses[id] = slices.DeleteFunc(in.presses[id], func(c chan<- driver.ButtonEvent) bool { return c == ch })
	}
}

// logStderr copies the plugin's stderr to the daemon's log, a line per
// record, at most stderrBurst lines per stderrWindow: a plugin printing in a
// loop must not fill the journal.
func (in *instance) logStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	var windowStart time.Time
	lines, dropped := 0, 0
	for sc.Scan() {
		now := in.h.now()
		if now.Sub(windowStart) >= stderrWindow {
			if dropped > 0 {
				in.h.log().Warn("plugin output suppressed", "plugin", in.id, "lines", dropped)
			}
			windowStart, lines, dropped = now, 0, 0
		}
		if lines >= stderrBurst {
			dropped++
			continue
		}
		lines++
		in.h.log().Info("plugin says", "plugin", in.id, "line", sc.Text())
	}
}

// The stderr rate limit.
const (
	stderrBurst  = 20
	stderrWindow = 10 * time.Second
)

// exitStatus describes how the process ended.
func exitStatus(cmd *exec.Cmd, readErr error) string {
	if cmd.ProcessState != nil {
		return cmd.ProcessState.String()
	}
	if readErr != nil {
		return readErr.Error()
	}
	return "unknown"
}

// codedError is a failed response that carried a code.
type codedError struct{ code, msg string }

func (e *codedError) Error() string { return e.msg }

// responseError turns a failed response into the error a driver caller
// expects: the protocol's codes become the driver sentinels.
func responseError(id string, m apiplugin.Message) error {
	switch m.Code {
	case apiplugin.CodeUnsupported:
		return driver.ErrUnsupported
	case apiplugin.CodeNotOffered:
		return fmt.Errorf("%w: %s", driver.ErrProfileNotOffered, m.Error)
	case "":
		return fmt.Errorf("plugin %s: %s", id, m.Error)
	}
	return &codedError{code: m.Code, msg: fmt.Sprintf("plugin %s: %s", id, m.Error)}
}

// logger is the host's, for instance code.
func (h *Host) log() *slog.Logger {
	if h.opts.Log != nil {
		return h.opts.Log
	}
	return slog.Default()
}
