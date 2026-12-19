package daemon

// features.go — the tunable toggles a custom profile carries
// (api.CustomProfile.Features), on the TDP's model: unset means whoever owns
// the value (power-profiles-daemon, the kernel) keeps it; a value the user
// sets is an edit of the active custom profile, applied while that profile
// runs, put back by the reconcile watcher when something else changes it, and
// handed back (driver.ToggleReleaser) when no running profile carries it.
//
// Only a value voltaire set is handed back (featuresApplied), as only an
// applied undervolt is cleared (decision 0067): handing back something
// voltaire never touched would be a write of its own.

import (
	"fmt"
	"log/slog"
	"maps"
	"slices"

	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// tunables is the device's tunable toggles by id.
func (d *Daemon) tunables() map[string]driver.ToggleSpec {
	out := map[string]driver.ToggleSpec{}
	if d.hw.Toggles == nil {
		return out
	}
	for _, s := range d.hw.Toggles.List() {
		if s.Tunable && !s.ReadOnly {
			out[s.ID] = s
		}
	}
	return out
}

// setTunable stores value for a tunable toggle in the profile the request
// edits (resolveEditTargetLocked: the active one by default, creating and
// activating "custom" on a firmware profile), writing it first when that
// profile is live.
func (d *Daemon) setTunable(spec driver.ToggleSpec, value int, profile string) response {
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(profile)
	d.mu.Unlock()
	if err != nil {
		return response{OK: false, Error: "feature " + spec.ID + ": " + err.Error()}
	}
	// A bare set on a firmware profile establishes only this value (decision
	// 0083), not whatever "custom" held last.
	target = target.freshImplicit()

	if target.Live {
		if err := d.hw.Toggles.Set(spec.ID, value); err != nil {
			return response{OK: false, Error: "feature " + spec.ID + ": " + err.Error()}
		}
		d.markFeatureApplied(spec.ID)
		slog.Info("feature set", "id", spec.ID, "value", value, "profile", target.Name)
	}
	p := target.Profile
	if p.Features == nil {
		p.Features = map[string]int{}
	}
	p.Features[spec.ID] = value

	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

// handleFeatureReset removes a tunable toggle's value from a profile, leaving
// it to the system again; on the live profile a value voltaire set is handed
// back. On a firmware profile there is nothing carried to remove, and the
// command does nothing (decision 0084: a reset never conjures "custom").
func (d *Daemon) handleFeatureReset(req request) response {
	spec, rej := d.featureSpec(req.ID)
	if spec.ID == "" {
		return rej
	}
	if !spec.Tunable {
		return response{OK: false, Error: fmt.Sprintf("feature %s is not one a profile carries", spec.ID)}
	}

	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	target, err := d.resolveEditTargetLocked(req.Profile)
	d.mu.Unlock()
	if err != nil {
		return response{OK: false, Error: "feature " + spec.ID + ": " + err.Error()}
	}
	if target.implicit() {
		return response{OK: true}
	}
	if target.Live {
		d.releaseFeature(spec.ID)
	}
	p := target.Profile
	if _, ok := p.Features[spec.ID]; !ok {
		return response{OK: true}
	}
	delete(p.Features, spec.ID)
	if len(p.Features) == 0 {
		p.Features = nil
	}
	d.mu.Lock()
	s := d.commitEditLocked(target, p)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return response{OK: true}
}

// applyFeatures puts the tunables into the state want describes: each value
// set, and each one voltaire set that want does not carry handed back. want
// is a custom profile's Features, nil for a firmware profile. A carried id
// the device does not offer as tunable (a plugin since removed) is left in
// the profile and skipped. Failures are logged; the reconcile watcher
// retries the sets. Caller holds hwMu.
func (d *Daemon) applyFeatures(profile string, want map[string]int) {
	if d.hw.Toggles == nil {
		return
	}
	specs := d.tunables()
	for id, v := range want {
		spec, ok := specs[id]
		switch {
		case !ok:
			slog.Warn("profile carries a control this device does not offer; skipped", "profile", profile, "id", id)
			continue
		case !spec.Accepts(v):
			slog.Warn("profile carries a value the control no longer takes; skipped",
				"profile", profile, "id", id, "value", v, "takes", spec.ValuesText())
			continue
		}
		if err := d.hw.Toggles.Set(id, v); err != nil {
			slog.Warn("failed to apply a profile's control", "profile", profile, "id", id, "err", err)
			continue
		}
		d.markFeatureApplied(id)
	}
	for _, id := range sortedKeys(d.featuresApplied) {
		if _, carried := want[id]; !carried {
			d.releaseFeature(id)
		}
	}
}

// releaseFeature hands id back when voltaire set it. A driver that cannot
// hand back leaves the value as it is, and says so. Caller holds hwMu.
func (d *Daemon) releaseFeature(id string) {
	if !d.featuresApplied[id] {
		return
	}
	delete(d.featuresApplied, id)
	r, ok := d.hw.Toggles.(driver.ToggleReleaser)
	if !ok {
		slog.Warn("this control cannot be handed back; it keeps the value voltaire set", "id", id)
		return
	}
	if err := r.Release(id); err != nil {
		slog.Warn("failed to hand a control back", "id", id, "err", err)
		return
	}
	slog.Info("control handed back to the system", "id", id)
}

func (d *Daemon) markFeatureApplied(id string) {
	if d.featuresApplied == nil {
		d.featuresApplied = map[string]bool{}
	}
	d.featuresApplied[id] = true
}

// reassertFeatures puts a carried value back when something else changed it:
// power-profiles-daemon writes EPP on every profile change, as it writes
// boost (reassertBoost). A value that failed to apply (its plugin was down)
// is applied here too.
func (d *Daemon) reassertFeatures() {
	if d.hw.Toggles == nil {
		return
	}
	d.mu.Lock()
	name, suspending := d.state.Profile, d.suspending
	var want map[string]int
	if d.state.IsCustomProfile(name) {
		want = maps.Clone(d.state.CustomProfiles[name].Features)
	}
	d.mu.Unlock()
	if suspending || len(want) == 0 {
		return
	}

	d.hwMu.Lock()
	defer d.hwMu.Unlock()
	specs := d.tunables()
	for _, id := range sortedKeys(want) {
		v := want[id]
		if spec, ok := specs[id]; !ok || !spec.Accepts(v) {
			continue
		}
		cur, rerr := d.hw.Toggles.Get(id)
		if rerr == nil && cur == v {
			continue
		}
		if err := d.hw.Toggles.Set(id, v); err != nil {
			slog.Debug("could not put a profile's control back", "id", id, "err", err)
			continue
		}
		d.markFeatureApplied(id)
		// A failed read is not a reading: "found 0" would name a value the
		// control never had.
		if rerr != nil {
			slog.Info("put a profile's control back; what it held could not be read",
				"profile", name, "id", id, "value", v, "err", rerr)
		} else {
			slog.Info("put a profile's control back after something else changed it",
				"profile", name, "id", id, "value", v, "found", cur)
		}
	}
}

// sortedKeys is m's keys in order, so the writes happen in a stable order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
