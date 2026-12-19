// Package daemon implements the voltaire long-running daemon: Unix socket server,
// hardware device management, state persistence, and Armoury Crate button watcher.
//
// Designed as a systemd user service using two units:
//   - voltaire.socket  — systemd manages the socket fd (socket activation)
//   - voltaire.service — Type=notify, Restart=on-failure
//
// Can also be run directly for development: voltaire daemon.
//
// The daemon socket client (Send*, Subscribe, SocketPath) lives in the public
// api package: github.com/voltaire-app/voltaire/api/v2.
package daemon

// daemon.go — Daemon struct, Run function, socket listener, and subscriber management.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-systemd/v22/activation"
	sddaemon "github.com/coreos/go-systemd/v22/daemon"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/plughost"
	"github.com/voltaire-app/voltaire/v2/internal/telemetryring"
)

// Daemon holds the runtime state for the long-running voltaire process.
type Daemon struct {
	// hwMu serializes hardware *mutation sequences* — fan mode, PPT, profile —
	// against each other. d.mu guards state only, and every mutating handler
	// deliberately does its hardware I/O outside it, so without hwMu the
	// reconcile watcher could interleave its SetBothFanCurves with a handler's
	// ResetAllFanCurves and the fans would keep whichever mode landed last.
	//
	// Lock order is hwMu then d.mu. Never acquire hwMu while holding d.mu.
	hwMu sync.Mutex

	// hw is the assembled device: the per-class drivers the device data
	// selected for this machine, with power control wrapped in the safety
	// engine. Set once by Run before any watcher or handler can run (tests
	// inject it), read-only afterwards, so it needs no lock. A nil capability
	// field means the device does not have it. hw itself is never nil: Run
	// assembles before anything reads it, and a test wanting a device with no
	// capabilities uses &device.Device{} (75 nil checks went with this rule).
	//
	// The one exception to "read-only" is the lighting driver's *internal*
	// state: Reopen swaps its HID handle, so every hw.Lighting call — reads
	// included — happens under d.mu, exactly as the old d.dev field did.
	hw *device.Device

	// plugins runs the plugins the device file names (plugins.go); never
	// nil after Run's assembly, and empty on a device that names none.
	plugins *plughost.Host

	mu    sync.Mutex
	state api.State

	// ipCarried is the button InputPlumber currently carries to us over DBus,
	// "" when none (inputplumber.go). Guarded by mu. ipKick asks the route
	// watcher to re-check; ipDone closes once it has taken its mapping out on
	// shutdown. Both nil when the watcher is not running.
	ipCarried string
	ipKick    chan struct{}
	ipDone    chan struct{}

	// icpt is the gamepad-intercept state (intercept.go). It carries its own
	// lock, taken only around InputPlumber calls and never with hwMu or mu.
	icpt interceptor

	// suspending is set by releaseVolatileState and cleared by
	// restoreVolatileState. It stands the reconcile watcher down for the window
	// between PrepareForSleep(true) and the freeze, where re-enabling the custom
	// curve would undo the release that lets the EC stop the fans.
	suspending bool

	// featuresApplied is the tunable toggles voltaire has set and not handed
	// back (features.go): only those are released when no profile carries
	// them. Guarded by hwMu.
	featuresApplied map[string]bool

	// reload is the reload bookkeeping (reload.go); listeners are the
	// sockets Run serves, and ownSockets says the daemon made them itself
	// rather than systemd.
	reload     reloader
	listeners  []net.Listener
	ownSockets bool

	// suspendGen increments on every transition into suspending. The reconcile
	// watcher uses it to tell one suspend from the next, which a bool cannot do:
	// its stand-down budget is per-suspend, and on a machine that flaps
	// sleep→wake→sleep faster than the 2s poll the watcher may never observe an
	// idle tick to reset on. Without this the budget accumulated across suspends
	// and eventually expired *inside* a real pre-freeze window.
	suspendGen int

	// ecWedged is set by restoreVolatileState when the resume wait timed out on an
	// EC that is present but not answering, and cleared only by a probe that reads
	// cleanly. While it is set nothing may reach the EC through asus-wmi or
	// asus-armoury: such a call blocks in acpi_evaluate_object holding the ACPI
	// global mutex, and every other ACPI consumer piles up behind it until the
	// machine hard-locks. Skipping the resume apply alone is not enough — the
	// reconcile watcher would make the same writes two seconds later, and the
	// telemetry sampler reads fan RPM over WMI every second — so every watcher,
	// the socket dispatcher and get-state consult it.
	ecWedged bool

	// chargeOnceTopSince is when a one-time charge was first seen at 99 % or
	// more on mains without the pack saying it is full; zero otherwise. Read
	// and written by chargeOnceTick under hwMu (chargeonce.go).
	chargeOnceTopSince time.Time

	// policyWritten is set by watchPolicyWrites whenever the kernel reports a
	// thermal policy write — a platform_profile write or a fan release,
	// same-value ones included — and consumed by the next reconcile tick. Atomic
	// because the watcher sets it without d.mu.
	policyWritten atomic.Bool

	// ownProfileWrite is the platform_profile value the daemon itself wrote
	// since the last reconcile tick ("" if none), set by setPlatformProfile and
	// consumed by the tick. A profile change matching it is the daemon's own
	// switch: the re-apply it causes is routine, where a change nobody here made
	// is worth a warning. Atomic for the same reason as policyWritten.
	ownProfileWrite atomic.Pointer[string]

	// envCache is the last power envelope read while the EC answered, which env
	// serves while it does not, and for envCacheTTL after the read. Guarded by mu.
	envCache   *driver.PowerEnvelope
	envCacheAt time.Time
	envCacheAC int // the source envCache was read on (1 AC, -1 battery/unknown), when the device's envelope differs by source; 0 otherwise

	// telemetry is the sampler's history ring, sized by Run from the device's
	// declared window. It carries its own lock and is never read directly —
	// history() substitutes an empty ring for the Daemons tests build as struct
	// literals.
	telemetry *telemetryring.Ring

	// rates holds the previous counter readings the sampler derives rates
	// from; the sampler goroutine's alone (see rates in telemetry.go).
	rates rates

	subs hub // long-lived connections subscribed to events

	// buttonCh carries the moment of each hardware-button press. It is a
	// timestamp rather than a bare signal because the press *timing* is what
	// distinguishes a single press from a double one; see button.go.
	buttonCh chan time.Time

	// sleepRelease is false under --no-sleep-release: the fans keep the custom
	// curve through sleep. Set once by Run before any watcher starts, and read-only
	// afterwards, which is what makes it safe to read without a lock.
	sleepRelease bool
}

// Options configures the daemon. A zero value disables both watchers, so callers
// state what they want rather than relying on positional bools — Run(ctx, true,
// false) said nothing about which flag was which.
type Options struct {
	// WatchButton starts the Armoury Crate button watcher (--no-button clears it).
	WatchButton bool
	// SleepRelease hands the fans back to the firmware before sleep, so the EC
	// stops them (--no-sleep-release clears it).
	SleepRelease bool
	// Machine runs the device file with this id instead of the one this
	// machine matches (--machine), as setup's flag of the same name does.
	Machine string
}

// assembleDevice matches this machine against the device data — the
// embedded files, then those installed plugins ship — and assembles its
// drivers (generic-amd on an AMD machine no file describes; a machine
// nothing matches is refused with device.ErrUnknownDevice). A
// plugin or plugin device file that cannot be used is logged and left out.
// Assembly fails on a machine nothing matches, or on a build defect (a
// device file naming a factory this binary does not register); either is
// worth refusing to start over.
//
// The plugins the matched file names are started (and their handshakes
// awaited) before assembly, since a plugin-backed driver is built from what
// its plugin described; the caller stops them.
func assembleDevice(opts plughost.Options) (*device.Device, *plughost.Host, catalogLoad, error) {
	l, err := loadCatalog()
	if err != nil {
		return nil, nil, catalogLoad{}, err
	}
	c := l.cfg
	for _, p := range l.problems {
		slog.Warn("plugin left out", "err", p)
	}
	if c.Source() != "embedded" {
		slog.Info("device file from outside voltaire", "path", c.Source())
	}
	if o := c.Overrides(); len(o) > 0 {
		slog.Warn("device data overridden: what it changes is at the user's own risk",
			"device", c.Device.ID, "files", o, "changed", c.Changed())
	}
	switch {
	case forcedMachine != "":
		slog.Warn("running the device file --machine names, not this machine's", "device", c.Device.ID, "machine", device.Identity())
	case c.Device.Fallback:
		slog.Warn("no device file for this machine; using "+c.Device.Name, "machine", device.Identity())
	}
	host := plughost.New(c, l.installed, opts)
	host.Start()
	hw, err := device.AssembleForSession(c, device.GamingMode, host)
	if err != nil {
		host.Stop()
		return nil, nil, catalogLoad{}, err
	}
	return hw, host, l, nil
}

// Run starts the daemon and blocks until ctx is cancelled. It opens HID devices,
// restores the last-saved state, starts the button watcher, and serves the
// Unix socket. When it stopped for a reload (reload.go) it returns a *Reexec,
// which the caller runs.
func Run(ctx context.Context, opts Options) error {
	// Before any plugin starts, so none inherits a listening socket.
	closeInheritedOnExec()
	forcedMachine = opts.Machine
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	d := &Daemon{
		buttonCh:     make(chan time.Time, 4),
		sleepRelease: opts.SleepRelease,
	}
	d.reload.stop = stop

	if !opts.SleepRelease {
		slog.Info("pre-sleep fan release disabled; the custom curve stays in force through sleep")
	}

	hw, host, loaded, err := assembleDevice(d.pluginOptions())
	if err != nil {
		return fmt.Errorf("assembling device drivers: %w", err)
	}
	d.reload.loadedFP, d.reload.problems = loaded.fp, loaded.problems
	// Deferred first, so it runs last: the plugins outlive every other
	// shutdown step that may still call into them.
	defer host.Stop()
	d.hw, d.plugins = hw, host
	d.telemetry = newTelemetryRing(hw)
	slog.Info("device assembled", "id", hw.ID, "model", hw.Model)
	for _, u := range hw.Unavailable {
		slog.Warn("device capability unavailable on this machine", "capability", u.Capability, "reason", u.Reason)
	}

	d.state = loadState()
	// Same class of 2.0 migration as loadState's own: the daemon is the only
	// part of voltaire that runs as each user, so it is the only one that can
	// tidy a per-user enable of the pre-2.0 units.
	cleanStaleUnitLinks()

	lightingOpened := false
	if d.hw.Lighting != nil {
		// The driver may hold an open HID handle (its own, or one swapped in by
		// the hotplug watcher later), so close whatever it holds at shutdown.
		defer func() {
			d.mu.Lock()
			if c, ok := d.hw.Lighting.(io.Closer); ok {
				_ = c.Close()
			}
			d.mu.Unlock()
		}()
		d.mu.Lock()
		reopenErr := d.hw.Lighting.Reopen()
		if reopenErr == nil {
			lightingOpened = true
			if applyErr := d.applyLightingState(); applyErr != nil {
				slog.Warn("failed to restore lighting state", "err", applyErr)
			}
		}
		d.mu.Unlock()
		if reopenErr != nil {
			slog.Warn("lighting device not opened; the hotplug watcher will retry", "err", reopenErr)
		}
	}

	// Probe the EC before anything below touches it. A daemon restarted after a
	// bad resume — the natural thing to try — would otherwise write
	// platform_profile, PPT, the battery limit and the custom profile into an EC
	// that is not answering, with the latch that would have stopped it lost along
	// with the old process. Lighting above is hidraw and has already gone out.
	//
	// ENOENT stays ecAbsent here: there is no pre-sleep evidence of a battery, so
	// a batteryless machine boots exactly as before. Once the reconcile watcher's
	// probe reads cleanly it restores a custom profile in full. A firmware profile
	// needs nothing: platform_profile is firmware state and survives the restart.
	// The one thing not recovered is a startup autoswitch, which the power-source
	// watcher then picks up at the next real AC/battery transition.
	if d.probeEC() == ecWedged {
		d.ecWedged = true
		slog.Error("EC not answering at startup; leaving power and fan settings alone until it responds")
	} else {
		d.restoreHardwareAtStartup()
	}

	switch {
	case !opts.WatchButton:
		slog.Info("hardware button watcher disabled")
	case d.hw.Buttons == nil:
		slog.Info("no hardware button on this device")
	default:
		go d.watchButtons(ctx)
		if d.usesInputPlumber() {
			d.ipKick, d.ipDone = make(chan struct{}, 1), make(chan struct{})
			go d.watchInputPlumber(ctx)
		}
	}

	go d.watchResume(ctx)

	// A predecessor killed while holding the controller left a marker; give
	// the controller back before the socket opens, so no client can take it
	// (and write a fresh marker) first. Returns at once with no marker.
	restoreStaleIntercept()

	go d.watchHotplug(ctx, lightingOpened)

	// State-driven, so it is a no-op on a machine that never uses a custom
	// profile; register it unconditionally.
	go d.watchReconcile(ctx)

	// Tells the reconcile watcher about profile writes and fan releases that
	// leave no other trace: each one resets the power limits (z13ctl issue #22).
	// Inert on a device whose profile driver names no attributes to watch.
	go d.watchPolicyWrites(ctx)

	// Likewise inert until autoswitch is configured.
	go d.watchPowerSource(ctx)

	// Inert until a one-time charge to full is started.
	go d.watchChargeOnce(ctx)

	// Inert on a device with no telemetry source or no declared history; the
	// tick decides, so there is one place to read the rule.
	go d.watchTelemetry(ctx)

	lns, err := d.getListeners()
	if err != nil {
		return fmt.Errorf("socket: %w", err)
	}
	d.listeners = lns
	closeAll := func() {
		for _, ln := range lns {
			_ = ln.Close()
		}
	}
	defer closeAll()

	if _, notifyErr := sddaemon.SdNotify(false, sddaemon.SdNotifyReady); notifyErr != nil {
		slog.Warn("sd_notify READY failed", "err", notifyErr)
	}
	addrs := make([]string, len(lns))
	for i, ln := range lns {
		addrs[i] = ln.Addr().String()
	}
	slog.Info("voltaire daemon ready", "sockets", strings.Join(addrs, ", "))

	go d.broadcastLoop(ctx)

	// SIGHUP, the reload command and a watch on the device files and plugins.
	go d.watchReload(ctx)

	go func() {
		<-ctx.Done()
		// A reload is not a stop: the next image tells systemd it is ready.
		if !errors.Is(context.Cause(ctx), errReload) {
			_, _ = sddaemon.SdNotify(false, sddaemon.SdNotifyStopping)
		}
		closeAll()
	}()

	// One accept loop per listener; every connection is answered identically,
	// so a client cannot tell the canonical socket from the legacy one. The
	// first accept error wins and takes the daemon down (the deferred closeAll
	// unblocks the sibling loops), except during shutdown, where the closes
	// above surface here as expected errors.
	errc := make(chan error, len(lns)+1)
	go d.watchSession(ctx, errc)
	for _, ln := range lns {
		go func(ln net.Listener) {
			for {
				conn, acceptErr := ln.Accept()
				if acceptErr != nil {
					errc <- acceptErr
					return
				}
				go d.handleConn(conn)
			}
		}(ln)
	}
	err = <-errc
	if errors.Is(err, errSessionChanged) {
		// No InputPlumber cleanup: nothing cancelled its context, and the
		// daemon systemd starts next re-applies the same mapping.
		return err
	}
	if ctx.Err() != nil {
		d.icpt.stop(ipCleanup)
		d.waitInputPlumberCleanup()
		if re := d.reload.pending(); re != nil && errors.Is(context.Cause(ctx), errReload) {
			return re
		}
		return nil
	}
	return fmt.Errorf("accept: %w", err)
}

// restoreChargeLimit puts the saved battery charge limit back at startup: the
// device's maximum while a one-time charge to full is in progress
// (chargeonce.go), the user's limit otherwise. Not while the limit is Steam's:
// Gaming Mode turns the capability off but keeps the driver, which would write
// regardless. Part of restoreHardwareAtStartup, so it takes no locks either.
func (d *Daemon) restoreChargeLimit() {
	bat := d.chargeLimitControl()
	if bat == nil || d.state.Battery == 0 {
		return
	}
	limit := d.state.Battery
	if d.state.ChargeOnce {
		limit = bat.Caps().ChargeLimitMax
	}
	if err := bat.SetChargeLimit(limit); err != nil {
		slog.Warn("failed to restore battery limit", "err", err)
		return
	}
	slog.Info("battery limit restored", "limit", limit, "charge_once", d.state.ChargeOnce)
}

// restoreHardwareAtStartup puts the saved profile, power limits, battery limit
// and firmware toggles back when the daemon starts. Run() calls it only once the
// EC has answered, and before any watcher starts, so it runs single-threaded
// and takes no locks — which is also why nothing else may call it.
func (d *Daemon) restoreHardwareAtStartup() {
	// Resolve the power source before restoring anything, so a machine that was
	// on AC when the daemon stopped and is on battery now lands on the battery
	// profile directly. The watcher deliberately does not act on its first
	// observation: the restore below already skips a redundant platform_profile
	// write, and that write costs a WMI fan-controller reset (see the comment on
	// the restore).
	leftCustom, autoswitched := false, false
	if onAC, known := d.acPower(); known {
		if target := autoswitchTarget(d.state, d.firmwareProfiles(), onAC); target != "" {
			slog.Info("autoswitch: selecting startup profile", "source", sourceName(onAC), "profile", target)
			leftCustom = d.state.InCustomProfile() && !d.state.IsCustomProfile(target)
			d.state.Profile = target
			autoswitched = true
		}
	}

	// A daemon restart does not reset the fan controller or the Curve Optimizer
	// — both are hardware state that outlives the process — so a custom profile
	// that was in force is still in force now. If autoswitch has just moved us
	// off it onto a firmware profile, release them, exactly as applyStockHW
	// would. Without this the machine keeps running the old profile's fan curve
	// and undervolt while the daemon reports a firmware profile, and the
	// reconcile watcher stays inert because the profile is no longer custom.
	// The fans are released below, by HandBackToFirmware, so that a high limit
	// the custom profile left behind comes down before its floor does.
	if leftCustom && d.uvApplied() {
		if uvErr := d.hw.Undervolt.Reset(); uvErr != nil {
			slog.Warn("failed to reset undervolt leaving the custom profile", "err", uvErr)
		}
	}
	// A slider device's undervolt setting is written again below (or by
	// applyCustomHW under a profile with no offset of its own): after a reboot
	// it is gone, and after a daemon restart writing the same offset again is
	// harmless, so the Active flag the state file carried is not trusted.
	d.deviceUndervoltLost()

	// Restore stock profile if saved, but only if it differs from the
	// kernel's current profile. Writing the same value to platform_profile
	// still triggers a WMI call that resets the fan controller, briefly
	// stopping fans — harmful on daemon restart where the profile hasn't
	// changed. Skip custom profiles — they are never written to
	// platform_profile; their fan curves and TDP are restored separately below.
	// Gated on IsStockProfile, not on "not custom": a state file naming a profile
	// that is neither — one deleted by hand, or lost in a downgrade — would
	// otherwise be written straight to platform_profile, where the kernel rejects
	// it. Only a firmware profile name may ever reach that attribute.
	if d.isFirmwareProfile(d.state.Profile) {
		if current := d.profileHW(); current != d.state.Profile {
			if profileErr := d.setPlatformProfile(d.state.Profile); profileErr != nil {
				slog.Warn("failed to restore profile", "err", profileErr)
			} else {
				slog.Info("profile restored", "profile", d.state.Profile)
			}
		}
		// Restore the profile's limits even when platform_profile already
		// matches. The stock row alone used to be written here, and it is looser
		// than the firmware's own limits, so every login left the stock profile
		// running hotter than the firmware runs it (quiet at ~60 W rather than
		// 40). HandBackToFirmware ends with a fan release, which re-applies the
		// firmware's limits; a redundant release on fans already at auto does
		// not disturb them (measured: no RPM dip under load), unlike the
		// same-value platform_profile write guarded against above.
		//
		// The release is ours to make only when the fans are already on auto or
		// the curve is the custom profile's we just left. A curve another tool
		// set while we sat on a firmware profile is not, so it is left alone
		// and only the row is written, which at least replaces the stale boot
		// cache in the PPT attributes.
		owned := leftCustom || d.hw.Fans == nil
		if !owned {
			mode, modeErr := d.hw.Fans.ReadMode()
			owned = modeErr == nil && mode == driver.FanModeAuto
		}
		switch {
		case d.hw.PowerSlider:
			// A slider device writes only what the user set: the firmware's
			// own limits are already in force at boot (the OXP's EC presets),
			// and with nothing remembered there is nothing to write — no
			// speculative SMU write at startup.
			if _, err := d.applyDeviceTDP("startup"); err != nil {
				slog.Warn("failed to re-apply the remembered TDP", "err", err)
			}
			// Likewise only an offset the user set: none, no SMU write.
			if _, err := d.applyDeviceUndervolt("startup"); err != nil {
				slog.Warn("failed to re-apply the undervolt setting", "err", err)
			}
		case owned:
			if err := d.handBack(d.state.Profile); err != nil {
				slog.Warn("failed to restore the firmware profile's power limits", "profile", d.state.Profile, "err", err)
			}
		default:
			d.restoreStockPPT(d.state.Profile)
		}
	}

	d.restoreChargeLimit()

	// Restore panel overdrive if enabled (firmware may not persist this across reboot).
	if d.state.PanelOverdrive != 0 && d.hw.Toggles != nil {
		if poErr := d.hw.Toggles.Set("panel_overdrive", d.state.PanelOverdrive); poErr != nil {
			slog.Warn("failed to restore panel overdrive", "err", poErr)
		} else {
			slog.Info("panel overdrive restored", "value", d.state.PanelOverdrive)
		}
	}

	// Restore CPU boost. cpufreq comes up boosting on every boot regardless of
	// what the user last chose, so this is the whole reason the setting is kept
	// in state at all — without the replay, "boost off" is a decision that
	// silently expires overnight. Only a stored *false* is acted on: a nil
	// means the user never expressed a preference, and writing the default back
	// would be voltaire claiming a setting it was never given.
	if d.state.CPUBoost != nil && !*d.state.CPUBoost && d.hw.CPUBoost != nil {
		if bErr := d.hw.CPUBoost.Set(false); bErr != nil {
			slog.Warn("failed to restore cpu boost", "err", bErr)
		} else {
			slog.Info("cpu boost restored", "on", false)
		}
	}

	// The controller's vibration strength, if the user ever set one.
	d.restoreRumble("startup")

	// Restore fan curve + TDP + undervolt if the last profile was a custom one.
	// This goes through the same helper the socket command and the autoswitch
	// watcher use, so startup cannot drift from them — in particular it clears
	// the subsystems the profile does not set, which matters after a daemon
	// restart where the previous profile's curve and offset are still live in
	// hardware. ApplyTDPSafely still raises the fan floor before raising power
	// and declines the TDP entirely if that write fails, so a machine can never
	// come up above the safe sustained max without a floor.
	if active, ok := d.state.ActiveCustomProfile(); ok && !active.Empty() {
		slog.Info("restoring custom profile", "profile", active.Name)
		d.applyCustomHW(active)
	} else if autoswitched {
		// Persist the startup autoswitch decision. A custom target is saved by
		// applyCustomHW above, but a firmware target had no such path, so the
		// daemon acted on a decision it never recorded: the state file kept naming
		// the profile from the previous session. That is self-correcting only while
		// autoswitch stays enabled and configured the same way — disable it, or
		// clear one side, and the next start restores a profile the machine had
		// already been switched away from.
		if saveErr := saveState(cloneState(d.state)); saveErr != nil {
			slog.Warn("failed to save the startup autoswitch profile", "err", saveErr)
		}
	}
}

// getListeners returns every socket the daemon serves: all fds handed over by
// systemd socket activation (voltaire.socket carries one ListenStream per
// path), or self-created sockets at each api.SocketPaths() entry otherwise.
//
// The legacy z13ctl path is served through the whole 2.x line — the Decky
// plugin and pre-2.0 clients hardcode it. On the self-created path its
// failure is a warning, not an error: the daemon must come up on the
// canonical socket even if something is squatting on the old one.
func (d *Daemon) getListeners() ([]net.Listener, error) {
	if carried, unlink := carriedListeners(); len(carried) > 0 {
		slog.Info("using the sockets the reload kept open", "sockets", len(carried))
		d.ownSockets = unlink
		return carried, nil
	}
	if activated, err := activation.Listeners(); err == nil {
		var lns []net.Listener
		for _, ln := range activated {
			if ln != nil {
				lns = append(lns, ln)
			}
		}
		if len(lns) > 0 {
			slog.Info("using systemd socket activation", "sockets", len(lns))
			return lns, nil
		}
	}

	var lns []net.Listener
	for i, sock := range api.SocketPaths() {
		if mkdirErr := os.MkdirAll(filepath.Dir(sock), 0o750); mkdirErr != nil {
			if i == 0 {
				return nil, mkdirErr
			}
			slog.Warn("cannot create legacy socket directory", "path", sock, "err", mkdirErr)
			continue
		}
		_ = os.Remove(sock)
		ln, err := net.Listen("unix", sock)
		if err != nil {
			if i == 0 {
				for _, l := range lns {
					_ = l.Close()
				}
				return nil, err
			}
			slog.Warn("cannot listen on legacy socket", "path", sock, "err", err)
			continue
		}
		slog.Info("listening on Unix socket", "path", sock)
		lns = append(lns, ln)
	}
	d.ownSockets = true
	return lns, nil
}

// broadcastLoop turns Armoury Crate button presses into subscriber events until
// ctx is done, then closes all subscriber connections. What a press means is
// pressTick's decision; this only carries the state between presses.
func (d *Daemon) broadcastLoop(ctx context.Context) {
	var presses pressState
	for {
		select {
		case <-ctx.Done():
			d.subs.closeAll()
			return
		case at := <-d.buttonCh:
			var act pressAction
			presses, act = pressTick(presses, at)
			d.emitPress(act)
		}
	}
}

// broadcast delivers an event to the subscribers that asked for it.
func (d *Daemon) broadcast(r response) {
	data, _ := json.Marshal(r)
	d.subs.broadcast(r.Event, append(data, '\n'))
}

// addSubscriber registers a connection for the named events. An empty or nil
// list subscribes to everything.
func (d *Daemon) addSubscriber(conn net.Conn, events []string) { d.subs.add(conn, events) }

// notifyStateChanged tells subscribers that profile or thermal state moved, so
// anything displaying it can re-read. The event carries no payload by design
// (see api/events.go): get-state answers with current truth.
func (d *Daemon) notifyStateChanged() {
	d.broadcast(response{OK: true, Event: api.EventStateChanged})
}

// saveAndNotify persists a state snapshot and announces the change. Every
// handler that mutates profile or thermal state goes through this rather than
// calling saveState directly, so a new handler cannot silently leave clients
// showing stale values.
func (d *Daemon) saveAndNotify(s api.State) {
	if err := saveState(s); err != nil {
		slog.Warn("failed to save state", "err", err)
	}
	d.notifyStateChanged()
}

// setSuspending records whether the machine is on its way into sleep, bumping the
// generation on each entry so the reconcile watcher can tell suspends apart. See
// the field comments on Daemon.suspending and Daemon.suspendGen.
func (d *Daemon) setSuspending(v bool) {
	d.mu.Lock()
	if v && !d.suspending {
		d.suspendGen++
	}
	d.suspending = v
	d.mu.Unlock()
}

// setECWedged records whether the EC was left unresponsive by a resume. See the
// field comment on Daemon.ecWedged.
func (d *Daemon) setECWedged(v bool) {
	d.mu.Lock()
	d.ecWedged = v
	d.mu.Unlock()
}

// env returns the device's power envelope, or the zero envelope when the
// device has no power control. The zero value declares no limits and no floor
// curve, which makes every safety check a pass-through — the correct reading
// of "this device imposes nothing".
//
// While the EC is not answering it does not ask the driver: on asus-armoury the
// envelope is read from the kernel, and every armoury PPT read evaluates the AC
// adapter's _PSR (get_current_tunables -> power_supply_is_system_supplied), a
// live ACPI call. It serves the last envelope read while the EC answered, or
// the device data alone (driver.DeviceEnvelope) when there is none. Callers
// must not hold d.mu.
//
// A read is also reused for envCacheTTL, since the reconcile watcher asks every
// two seconds and a fresh armoury envelope is nine ACPI evaluations. The ranges
// belong to the power source in use, so a plug change can leave them stale for
// that long; the driver clamps every write to the kernel's current range
// regardless, so the cost is a request validated against the previous table.
func (d *Daemon) env() driver.PowerEnvelope {
	if d.hw.Power == nil {
		return driver.PowerEnvelope{}
	}
	d.mu.Lock()
	wedged, cached, at, cachedAC := d.ecWedged, d.envCache, d.envCacheAt, d.envCacheAC
	d.mu.Unlock()
	// A device whose envelope differs by source (the OXP's 55 W battery cap)
	// may not serve an AC envelope after an unplug: a read is reused only on
	// the source it was taken on. Other devices skip the source read, which on
	// some is an ACPI call of its own.
	onAC := 0
	if d.hw.PowerPerSource {
		if ac, known := d.acPower(); known && ac {
			onAC = 1
		} else {
			onAC = -1
		}
	}
	if wedged || (cached != nil && time.Since(at) < envCacheTTL && cachedAC == onAC) {
		return d.storedEnv(cached)
	}
	env := d.hw.Power.Envelope()
	d.mu.Lock()
	d.envCache, d.envCacheAt, d.envCacheAC = &env, time.Now(), onAC
	d.mu.Unlock()
	return env
}

// cachedEnv is env without ever asking the driver: the last envelope read, or
// the device data alone. For callers that only need the device's own numbers
// (the safe maximum, the floor curve) on a path that runs when the EC may not
// be answering. Callers must not hold d.mu.
func (d *Daemon) cachedEnv() driver.PowerEnvelope {
	if d.hw.Power == nil {
		return driver.PowerEnvelope{}
	}
	d.mu.Lock()
	cached := d.envCache
	d.mu.Unlock()
	return d.storedEnv(cached)
}

// storedEnv returns cached, or the device data when nothing has been read yet.
func (d *Daemon) storedEnv(cached *driver.PowerEnvelope) driver.PowerEnvelope {
	if cached != nil {
		return *cached
	}
	if d.hw.Power != nil {
		return d.hw.Power.DeviceEnvelope()
	}
	return driver.PowerEnvelope{}
}

// envCacheTTL is how long env reuses an envelope read. A var for tests.
var envCacheTTL = 30 * time.Second

// acPower reports the power source, with known=false when it cannot be
// observed — no battery capability, or no readable Mains supply. Callers must
// treat unknown as "do nothing", never as "on battery": a machine with no
// mains device (a VM, a desktop, a driver not yet bound) would otherwise run
// the battery profile forever.
func (d *Daemon) acPower() (onAC, known bool) {
	st, ok := d.batteryStatus()
	if !ok {
		return false, false
	}
	return st.OnAC, st.ACKnown
}

// batteryStatus reads the battery once, for callers that want more from it
// than the power source. ok is false when the device has no battery capability
// or the read failed; get-state wants the charge level, the power source and
// state of health together, and a helper per field would read sysfs three
// times for one answer.
func (d *Daemon) batteryStatus() (driver.BatteryStatus, bool) {
	if d.hw.Battery == nil {
		return driver.BatteryStatus{}, false
	}
	st, err := d.hw.Battery.Status()
	if err != nil {
		return driver.BatteryStatus{}, false
	}
	return st, true
}

// uvProbe reports whether the Curve Optimizer path actually works on this
// machine, by asking the driver's probe — whose first run in a process is a CO
// reset on the Z13, an MP1 mailbox write. Only a path about to write an offset
// anyway may call it (handleUndervolt, applyCustomHW, reconcileOnce, and
// uvApplied once state says an offset is applied); TestOnlyWritersProbeTheSMU
// pins the list. The driver caches the answer, so later calls are bool reads.
func (d *Daemon) uvProbe() bool {
	return d.hw.Undervolt != nil && d.hw.Undervolt.ProbeAvailable()
}

// uvAvailable answers "is undervolting available?" without ever writing: the
// probe's cached answer once something has probed, module presence until then.
// It is what every caller that only asks uses — get-state's
// undervolt_available, undervolt-get, an undervolt-reset with nothing applied.
// get-state used to probe, so the GUI's first poll after every daemon start
// sent a CO reset on machines that had never undervolted. The trade: a
// wrong-fork machine reports available until the first real write probes and
// fails.
func (d *Daemon) uvAvailable() bool {
	return d.hw.Undervolt != nil && d.hw.Undervolt.Available()
}

// uvApplied reports whether the Curve Optimizer offset is believed to be
// applied in hardware right now. It is the gate on every Undervolt.Reset(),
// and availability is emphatically not enough on its own.
//
// Availability answers "is the module loaded and does this fork support CO on
// this platform" — a property of the *machine*, not of its state. Gating a
// reset on it alone means every route to a stock profile sends a live MP1
// mailbox write on a machine that has never had an offset applied, to clear
// something that was never set. One of those hard-locked this SoC on
// 2026-08-14: total freeze, power cycle, no kernel output, while state showed
// profile `balanced` with no undervolt saved or active anywhere. The known
// ryzenadj-class hang is a userspace MP1 message colliding with the kernel's
// own PMFW traffic, and the driver additionally shares one argument buffer
// across mailboxes, so a collision corrupts arguments rather than merely
// wasting a write.
//
// Active is the closest thing to a readback that exists here — the Curve
// Optimizer has none — because it is set in exactly one place (applyCustomHW,
// and only after the SMU write succeeded). State is consulted *before* the
// probe, so a machine with nothing applied never reaches the probe from here
// either — its first run is the very write this gate exists to avoid.
//
// The trade, stated because it is real: if hardware carries an offset that
// state does not know about (a lost state file, or ryzenadj run by hand) this
// skips a reset that was genuinely needed and leaves that offset applied. That
// is recoverable — CO is volatile, so a reboot or a suspend clears it and the
// daemon re-applies from state on resume — whereas the hang it avoids is not.
//
// Takes d.mu, so callers must not hold it. Every current caller reaches this
// while holding hwMu only, which is the documented order (hwMu then d.mu).
func (d *Daemon) uvApplied() bool {
	d.mu.Lock()
	active := undervoltActive(d.state)
	d.mu.Unlock()
	return active && d.uvProbe()
}

// profileHW reads the platform profile from hardware, or "" when the device
// has no profile control or the read fails.
func (d *Daemon) profileHW() string {
	if d.hw.Profiles == nil {
		return ""
	}
	p, err := d.hw.Profiles.Get()
	if err != nil {
		return ""
	}
	return p
}

// hasApplicableCurve reports whether fc carries a curve the device's fan
// controller can apply: custom mode, and exactly the point count the fan shape
// declares. A device with no fan control can apply nothing.
func (d *Daemon) hasApplicableCurve(fc *api.FanCurveState) bool {
	if fc == nil || driver.FanMode(fc.Mode) != driver.FanModeCustom || d.hw.Fans == nil {
		return false
	}
	return len(fc.Points) == d.hw.Fans.Shape().Points
}

// checkFanFloorRelease reports whether the fans may be released to firmware
// auto, judged against the limit hardware reports for the effective profile.
// A device without power control imposes nothing; a PPT read failure is
// deliberately not a refusal (see safety.Engine.CheckFanFloorRelease).
func (d *Daemon) checkFanFloorRelease(profile string) error {
	if d.hw.Power == nil {
		return nil
	}
	return d.hw.Power.CheckFanFloorRelease(profile)
}

// normalizeLightingState fills in any field left empty by a partial update,
// preferring fallback and then the built-in defaults.
//
// A per-device entry can legitimately be stored with only some fields set:
// handleOff saves {Enabled: false} for a named zone, and a later brightness
// command on that same zone reuses the entry, so the result is enabled with an
// empty mode, colour and speed. That state is unappliable — ModeFromString("")
// is an error — which made every subsequent restore fail, on daemon start, on
// resume, and on keyboard hotplug. Normalising on the way out repairs the state
// files users already have on disk, not just newly written ones.
func normalizeLightingState(ls, fallback api.LightingState) api.LightingState {
	def := defaultState().Lighting
	pick := func(vals ...string) string {
		for _, v := range vals {
			if v != "" {
				return v
			}
		}
		return ""
	}
	ls.Mode = pick(ls.Mode, fallback.Mode, def.Mode)
	ls.Speed = pick(ls.Speed, fallback.Speed, def.Speed)
	ls.Color = pick(ls.Color, fallback.Color, def.Color)
	// Colour 2 only matters for breathe, and "000000" is a meaningful value
	// there, so fall back to the default rather than treating empty as unset.
	ls.Color2 = pick(ls.Color2, fallback.Color2, def.Color2)
	return ls
}

// reopenAndRestore re-opens the lighting device and re-applies the saved
// lighting state. It is called after the detachable keyboard is reattached,
// where the keyboard appears as a new hidraw node the driver's stale handle no
// longer references. Returns true on success; false (with a logged warning) if
// the device cannot be reopened yet — e.g. udev has not finished applying
// hidraw permissions — so the caller can retry.
func (d *Daemon) reopenAndRestore() bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	if err := d.hw.Lighting.Reopen(); err != nil {
		slog.Warn("hotplug: failed to reopen HID device", "err", err)
		return false
	}
	if err := d.applyLightingState(); err != nil {
		slog.Warn("hotplug: failed to restore lighting", "err", err)
		return false
	}
	slog.Info("keyboard reattached; lighting restored")
	return true
}

// applyLightingState restores lighting from the saved state. If per-device
// states are saved (d.state.Devices), each zone is restored independently;
// otherwise the all-device state (d.state.Lighting) is applied to all zones.
//
// The caller must hold d.mu: this drives the lighting driver (whose HID handle
// the hotplug watcher swaps via Reopen) and reads d.state.Devices (which
// socket handlers mutate). Reading the map unlocked while a handler writes it
// is a concurrent map access, which the Go runtime turns into an unrecoverable
// crash.
func (d *Daemon) applyLightingState() error {
	if d.hw.Lighting == nil {
		return nil
	}
	if len(d.state.Devices) > 0 {
		var firstErr error
		for _, name := range d.hw.Lighting.Zones() {
			ls := d.state.Lighting
			if dl, ok := d.state.Devices[name]; ok {
				ls = normalizeLightingState(dl, d.state.Lighting)
			}
			// Keep going after a failure: the zones are independent, and
			// returning early meant one bad or unwritable zone silently left
			// the other one dark. A zone that is simply not present (the
			// detached keyboard) is skipped, not failed.
			if err := d.hw.Lighting.Apply(name, ls); err != nil {
				if errors.Is(err, driver.ErrUnsupported) {
					continue // zone not present on this system
				}
				slog.Warn("failed to restore lighting", "zone", name, "err", err)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if ls.Enabled {
				slog.Info("lighting restored", "zone", name, "mode", ls.Mode, "brightness", ls.Brightness)
			} else {
				slog.Info("lighting restored (off)", "zone", name)
			}
		}
		return firstErr
	}
	if err := d.hw.Lighting.Apply("", normalizeLightingState(d.state.Lighting, api.LightingState{})); err != nil {
		if errors.Is(err, driver.ErrUnsupported) {
			return nil // no lighting device open; nothing to restore
		}
		return err
	}
	if d.state.Lighting.Enabled {
		slog.Info("lighting restored", "zone", "all", "mode", d.state.Lighting.Mode, "brightness", d.state.Lighting.Brightness)
	} else {
		slog.Info("lighting restored (off)", "zone", "all")
	}
	return nil
}
