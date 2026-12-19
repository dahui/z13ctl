package daemon

// reload.go — taking up changed device files and plugins without a restart
// from outside. SIGHUP (systemctl reload), the reload command and a watch on
// the files all end in requestReload, which checks the new files load, hands
// back what a departing plugin set, and stops the daemon as SIGTERM would but
// with its sockets kept open. Run returns a *Reexec, and the caller runs the
// daemon's binary again in place: the same PID, so systemd sees nothing
// stop, and the ordinary startup assembles the device from the new files.
//
// A restart from outside cannot do this. The unit's Restart=on-failure does
// not restart a clean exit, a daemon run by hand has no supervisor at all,
// and exiting with a failure to get restarted would log a crash per reload
// and run into systemd's start limit. Rebuilding the device inside the
// running daemon would be a second way to assemble everything the safety
// engine relies on, beside the startup every test and hardware run covers.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	sddaemon "github.com/coreos/go-systemd/v22/daemon"
	"golang.org/x/sys/unix"

	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

const (
	// listenFDsEnv carries the listening sockets' descriptors into the new
	// image, comma-separated; listenUnlinkEnv says the daemon made them
	// itself, so the new image removes their paths when it stops, as the
	// first one would have.
	listenFDsEnv    = "VOLTAIRE_LISTEN_FDS"
	listenUnlinkEnv = "VOLTAIRE_LISTEN_UNLINK"

	// reloadPoll is how often the watch looks at the files. A change is
	// taken up once it has held for one more look, so an editor's or an
	// installer's run of writes is one reload.
	reloadPoll = 2 * time.Second
	// reloadReplyGrace lets the reload command's reply reach the client
	// before the daemon stops.
	reloadReplyGrace = 200 * time.Millisecond
)

var (
	errReload       = errors.New("reloading")
	errUnchanged    = errors.New("nothing has changed")
	errSuspending   = errors.New("the machine is going to sleep; try again after it wakes")
	errReloadQueued = errors.New("a reload is already under way")
)

// catalogLoad is one reading of the device data: the file matching this
// machine, the plugins installed, what was left out and why, and the
// fingerprint of the files read.
type catalogLoad struct {
	cfg       device.Config
	installed []plugin.Manifest
	problems  []string
	fp        string
}

// forcedMachine is `voltaire daemon --machine`: the device file to run
// instead of the one this machine matches. Set once, before Run assembles
// anything; a reload re-execs with the same arguments and so keeps it.
var forcedMachine string

// loadCatalog reads the device data as startup does: the file this machine
// matches (an ordinary one by DMI, else generic-amd by CPU), or the one
// --machine names. A machine nothing matches is device.ErrUnknownDevice, which
// stops startup and refuses a reload. A var so tests can stand in for the
// disk.
var loadCatalog = func() (catalogLoad, error) {
	fp := plugin.Fingerprint(plugin.PackagedDir, plugin.UserDir(), device.UserDir())
	cat, installed, problems, err := plugin.Catalog(plugin.PackagedDir, plugin.UserDir(), device.UserDir())
	if err != nil {
		return catalogLoad{}, err
	}
	var c device.Config
	if forcedMachine != "" {
		c, err = cat.ByID(forcedMachine)
	} else {
		c, err = cat.Match()
	}
	if err != nil {
		return catalogLoad{}, err
	}
	l := catalogLoad{cfg: c, installed: installed, fp: fp}
	for _, p := range problems {
		l.problems = append(l.problems, p.Error())
	}
	return l, nil
}

// configFingerprint is the watch's look at the files. A var for tests.
var configFingerprint = func() string {
	return plugin.Fingerprint(plugin.PackagedDir, plugin.UserDir(), device.UserDir())
}

// reloader is the daemon's reload bookkeeping. Its lock is taken alone,
// never with hwMu or d.mu held; requestReload takes those inside it.
type reloader struct {
	mu sync.Mutex
	// loadedFP and problems describe what the running daemon was assembled
	// from: a reload needs a change from the first and refuses anything new
	// in the second.
	loadedFP string
	problems []string
	// refusedFP is the last fingerprint a reload refused (when refused is
	// set), so the watch does not retry the same broken file every poll. A
	// separate flag, since "" is a real fingerprint: no plugins and no files.
	refusedFP string
	refused   bool
	// handoff is set once a reload is committed to: the sockets the new
	// image takes over.
	handoff *Reexec
	// stop cancels Run's context with errReload as the cause.
	stop context.CancelCauseFunc
}

func (r *reloader) fingerprints() (loaded string, refused *string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.refused {
		fp := r.refusedFP
		refused = &fp
	}
	return r.loadedFP, refused
}

// refuse remembers fp as refused. Caller holds r.mu.
func (r *reloader) refuse(fp string) { r.refusedFP, r.refused = fp, true }

// pending is the handoff once a reload is committed to, nil otherwise.
func (r *reloader) pending() *Reexec {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.handoff
}

// requestReload checks the device data and, when it can be taken up,
// prepares the daemon to stop for it; the caller then calls beginReload. An
// explicit request reloads even when nothing changed (a plugin's program can
// be replaced in a way its file times do not show); the watch's does not.
// The new files are refused when they leave out anything the running ones
// did not: a broken overlay is otherwise skipped with a warning, and taking
// it up would quietly drop an override the user relies on.
func (d *Daemon) requestReload(why string, explicit bool) error {
	r := &d.reload
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handoff != nil {
		return errReloadQueued
	}
	next, err := loadCatalog()
	if err != nil {
		r.refuse(configFingerprint())
		return fmt.Errorf("the device files do not load: %w", err)
	}
	if !explicit && next.fp == r.loadedFP {
		return errUnchanged
	}
	if bad := newProblems(r.problems, next.problems); len(bad) > 0 {
		r.refuse(next.fp)
		return fmt.Errorf("the running device data is kept, since the new files leave out: %s", strings.Join(bad, "; "))
	}

	d.hwMu.Lock()
	defer d.hwMu.Unlock()
	d.mu.Lock()
	suspending := d.suspending
	d.mu.Unlock()
	if suspending {
		return errSuspending
	}
	files, err := d.listenerFiles()
	if err != nil {
		return fmt.Errorf("keeping the sockets open: %w", err)
	}
	for _, id := range departingFeatures(d.featuresApplied, togglePlugins(next)) {
		d.releaseFeature(id)
	}
	r.handoff = &Reexec{files: files, unlink: d.ownSockets}
	slog.Info("reloading", "why", why, "device", next.cfg.Device.ID, "source", next.cfg.Source())
	return nil
}

// beginReload stops the daemon for the reload requestReload prepared.
func (d *Daemon) beginReload() {
	var ts unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts)
	usec := ts.Nano() / 1000
	_, _ = sddaemon.SdNotify(false, fmt.Sprintf("RELOADING=1\nMONOTONIC_USEC=%d", usec))
	if d.reload.stop != nil {
		d.reload.stop(errReload)
	}
}

// reloadNow is a reload from the signal or the watch: requested, then begun.
func (d *Daemon) reloadNow(why string, explicit bool) {
	err := d.requestReload(why, explicit)
	switch {
	case err == nil:
		d.beginReload()
	case errors.Is(err, errUnchanged), errors.Is(err, errReloadQueued):
	case errors.Is(err, errSuspending):
		slog.Info("reload postponed", "why", why, "reason", err)
	default:
		slog.Warn("reload refused", "why", why, "err", err)
	}
}

// handleReload is the reload command: checked and prepared before it
// answers, so the client hears why a reload was refused; the daemon stops
// just after the reply.
func (d *Daemon) handleReload() response {
	if err := d.requestReload("requested", true); err != nil {
		return response{OK: false, Error: err.Error()}
	}
	time.AfterFunc(reloadReplyGrace, d.beginReload)
	return response{OK: true, Value: "reloading"}
}

// watchReload takes SIGHUP and watches the device files and plugins until
// ctx is done.
func (d *Daemon) watchReload(ctx context.Context) {
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP)
	defer signal.Stop(hup)
	tick := time.NewTicker(reloadPoll)
	defer tick.Stop()
	var last string
	for {
		select {
		case <-ctx.Done():
			return
		case <-hup:
			d.reloadNow("SIGHUP", true)
		case <-tick.C:
			fp := configFingerprint()
			loaded, refused := d.reload.fingerprints()
			take := changeToTakeUp(fp, last, loaded, refused)
			last = fp
			if take {
				d.reloadNow("device files or plugins changed", false)
			}
		}
	}
}

// changeToTakeUp is the watch's rule: the files now (fp) differ from what
// the daemon runs (loaded), they have held since the last look (last), and
// they are not what a reload last refused (refused, nil when none was),
// which waits for the next edit rather than failing every poll.
func changeToTakeUp(fp, last, loaded string, refused *string) bool {
	return fp == last && fp != loaded && (refused == nil || fp != *refused)
}

// newProblems is what next leaves out that the running data did not.
func newProblems(running, next []string) []string {
	var out []string
	for _, p := range next {
		if !slices.Contains(running, p) {
			out = append(out, p)
		}
	}
	return out
}

// togglePlugins is the plugins whose features the next daemon offers: named
// for toggles by the file it matches, and installed.
func togglePlugins(l catalogLoad) map[string]bool {
	out := map[string]bool{}
	for id, classes := range l.cfg.PluginClasses() {
		installed := slices.ContainsFunc(l.installed, func(m plugin.Manifest) bool { return m.ID == id })
		if installed && slices.Contains(classes, "toggles") {
			out[id] = true
		}
	}
	return out
}

// departingFeatures is the values voltaire set through a plugin the next
// daemon will not run (a feature's id is "<plugin>.<name>"), in id order.
// They are handed back while that plugin still runs; the next daemon could
// not, and the values would otherwise stay as voltaire last set them.
func departingFeatures(applied, keep map[string]bool) []string {
	var out []string
	for id := range applied {
		if p, _, ok := strings.Cut(id, "."); ok && !keep[p] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// listenerFiles duplicates the listening sockets for the new image and stops
// them removing their paths when Run closes them.
func (d *Daemon) listenerFiles() ([]*os.File, error) {
	var files []*os.File
	for _, ln := range d.listeners {
		ul, ok := ln.(*net.UnixListener)
		if !ok {
			return nil, fmt.Errorf("a listener of type %T", ln)
		}
		f, err := ul.File()
		if err != nil {
			for _, f := range files {
				_ = f.Close()
			}
			return nil, err
		}
		files = append(files, f)
	}
	for _, ln := range d.listeners {
		ln.(*net.UnixListener).SetUnlinkOnClose(false)
	}
	return files, nil
}

// Reexec is what Run returns when it stopped for a reload: the sockets to
// carry into the daemon's next image.
type Reexec struct {
	files  []*os.File
	unlink bool
}

func (r *Reexec) Error() string { return "the daemon stopped to reload" }

// Exec runs the daemon's binary again in this process, with the same
// arguments, handing it the sockets. It returns only if that fails, and then
// the sockets are closed and the caller should exit with an error, so a
// supervisor restarts it. A binary replaced since the daemon started (an
// upgrade) is the one that runs.
func (r *Reexec) Exec() error {
	fds := make([]string, len(r.files))
	for i, f := range r.files {
		fd := f.Fd()
		if _, err := unix.FcntlInt(fd, unix.F_SETFD, 0); err != nil {
			return fmt.Errorf("handing over the sockets: %w", err)
		}
		fds[i] = strconv.FormatUint(uint64(fd), 10)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, listenFDsEnv+"=") || strings.HasPrefix(kv, listenUnlinkEnv+"=")
	})
	env = append(env, listenFDsEnv+"="+strings.Join(fds, ","))
	if r.unlink {
		env = append(env, listenUnlinkEnv+"=1")
	}
	err = syscall.Exec(exe, os.Args, env)
	runtime.KeepAlive(r.files)
	for _, f := range r.files {
		_ = f.Close()
	}
	return fmt.Errorf("running %s again: %w", exe, err)
}

// carriedFDs is the descriptors a reload handed over, nil when this daemon
// was not started by one.
func carriedFDs() []int {
	v := os.Getenv(listenFDsEnv)
	if v == "" {
		return nil
	}
	var out []int
	for _, s := range strings.Split(v, ",") {
		if fd, err := strconv.Atoi(s); err == nil && fd > 2 {
			out = append(out, fd)
		}
	}
	return out
}

// closeInheritedOnExec marks every listening socket this process was handed
// — by systemd's socket activation or a reload — close-on-exec, before any
// plugin starts. They arrive without it, and a plugin inheriting one could
// accept a client's connection as if it were the daemon.
func closeInheritedOnExec() {
	fds := carriedFDs()
	if pid, err := strconv.Atoi(os.Getenv("LISTEN_PID")); err == nil && pid == os.Getpid() {
		if n, err := strconv.Atoi(os.Getenv("LISTEN_FDS")); err == nil {
			for fd := 3; fd < 3+n; fd++ {
				fds = append(fds, fd)
			}
		}
	}
	for _, fd := range fds {
		syscall.CloseOnExec(fd)
	}
}

// carriedListeners takes the sockets a reload handed over, and reports
// whether there were any. The environment is cleared either way, so a
// later reload or a plugin never sees it.
func carriedListeners() (lns []net.Listener, unlink bool) {
	fds := carriedFDs()
	unlink = os.Getenv(listenUnlinkEnv) == "1"
	_ = os.Unsetenv(listenFDsEnv)
	_ = os.Unsetenv(listenUnlinkEnv)
	for _, fd := range fds {
		f := os.NewFile(uintptr(fd), "voltaire-socket")
		ln, err := net.FileListener(f)
		_ = f.Close()
		if err != nil {
			slog.Warn("a socket handed over by the reload could not be used", "fd", fd, "err", err)
			continue
		}
		if ul, ok := ln.(*net.UnixListener); ok {
			ul.SetUnlinkOnClose(unlink)
		}
		lns = append(lns, ln)
	}
	return lns, unlink
}
