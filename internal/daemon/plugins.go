package daemon

// plugins.go — what the daemon does about its plugins: the host's callbacks
// (make the hardware safe when a fan plugin goes, re-apply what the daemon
// owns when one comes back) and plugin-status.

import (
	"errors"
	"log/slog"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/plughost"
)

// pluginOptions are the host's callbacks into this daemon.
func (d *Daemon) pluginOptions() plughost.Options {
	return plughost.Options{
		OnDown:    d.onPluginDown,
		OnRestart: d.onPluginRestart,
		// For a plugin power limiter's per-source envelope. d.hw is set
		// before anything can ask.
		OnAC: func() (bool, error) {
			on, known := d.acPower()
			if !known {
				return false, errors.New("power source unknown")
			}
			return on, nil
		},
	}
}

// servedBy reports whether drv is served by plugin id.
func servedBy(drv any, id string) bool {
	r, ok := drv.(plughost.Remote)
	return ok && r.PluginID() == id
}

// onPluginDown makes the hardware safe when a plugin goes down. The one
// hazard is the fans: with their plugin gone nothing holds the high-TDP
// floor, so a sustained limit above the safe maximum comes down to the
// firmware's stock row (or is clamped to the safe maximum), which needs no
// floor. The reconcile watcher cannot put it back meanwhile: ApplyTDPSafely
// writes the floor first, which fails while the plugin is down, and so
// refuses the limit until it is back.
func (d *Daemon) onPluginDown(id string) {
	if d.hw.Power == nil || !servedBy(d.hw.Fans, id) {
		return
	}
	d.hwMu.Lock()
	defer d.hwMu.Unlock()
	cur, err := d.hw.Power.Read()
	if err != nil {
		slog.Error("fan plugin down and the power limits cannot be read; they may be above the safe maximum "+
			"with no fan floor", "plugin", id, "err", err)
		return
	}
	if cur.PL1SPL <= d.env().TDPMaxSafe {
		return
	}
	if err := d.lowerLimitForRelease(d.profileHW()); err != nil {
		slog.Error("fan plugin down: failed to bring the power limits below the safe maximum",
			"plugin", id, "pl1", cur.PL1SPL, "err", err)
		return
	}
	slog.Warn("fan plugin down: power limits brought below the safe maximum until it is back",
		"plugin", id, "was_pl1", cur.PL1SPL)
}

// onPluginRestart re-applies what the daemon owns on a plugin that came
// back: lighting, the charge limit, the rumble strength and the tunables
// the running profile carries. The fan curve
// and power limits need nothing here: the reconcile watcher sees them gone
// within its next tick and puts them back, floor first.
func (d *Daemon) onPluginRestart(id string) {
	slog.Info("plugin back; re-applying its settings", "plugin", id)
	if servedBy(d.hw.Lighting, id) {
		d.mu.Lock()
		if err := d.hw.Lighting.Reopen(); err != nil {
			slog.Warn("plugin restart: lighting not reopened", "plugin", id, "err", err)
		} else if err := d.applyLightingState(); err != nil {
			slog.Warn("plugin restart: lighting not restored", "plugin", id, "err", err)
		}
		d.mu.Unlock()
	}
	if bat := d.chargeLimitControl(); bat != nil && servedBy(bat, id) {
		// As restoreChargeLimit, but with the state read under d.mu and the
		// write outside it: the write is a plugin call.
		d.hwMu.Lock()
		d.mu.Lock()
		limit := d.state.Battery
		if d.state.ChargeOnce {
			limit = bat.Caps().ChargeLimitMax
		}
		d.mu.Unlock()
		if limit != 0 {
			if err := bat.SetChargeLimit(limit); err != nil {
				slog.Warn("plugin restart: charge limit not restored", "plugin", id, "err", err)
			}
		}
		d.hwMu.Unlock()
	}
	if servedBy(d.hw.Rumble, id) {
		d.restoreRumble("plugin restart")
	}
	// The tunables a running profile carries: a restarted plugin has its
	// hardware as it left it, so this usually writes nothing, but one that
	// failed to apply while the plugin was down goes on now rather than at
	// the next reconcile tick.
	d.reassertFeatures()
}

// handlePluginStatus lists the plugins the device file names and how each
// is running.
func (d *Daemon) handlePluginStatus() response {
	list := []api.PluginStatus{}
	if d.plugins != nil {
		for _, s := range d.plugins.Status() {
			p := api.PluginStatus{ID: s.ID, Version: s.Version, Packaged: s.Packaged, State: string(s.State),
				Reason: s.Reason, Restarts: s.Restarts, PID: s.PID}
			if !s.UpSince.IsZero() {
				p.UpSince = s.UpSince.Unix()
			}
			list = append(list, p)
		}
	}
	return response{OK: true, Plugins: list}
}
