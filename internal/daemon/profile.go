package daemon

// profile.go — applying a profile, and the CRUD around named custom profiles.
//
// A profile is either one of the three firmware profiles written to
// platform_profile, or a custom profile: a named set of fan curve, TDP and
// Curve Optimizer settings that voltaire applies itself and that never touches
// platform_profile. state.CustomProfiles is the source of truth for the latter;
// api.State's FanCurve/TDP/Undervolt fields are only a projection of the active
// one, filled in at the serialization boundaries (see withLegacyProjection).
//
// The firmware profile names are reserved end to end — validation refuses them,
// loadState drops a map entry carrying one, api.State.IsCustomProfile answers
// false for one, and applyProfileLocked tests for a stock name before it ever
// consults the map. Selecting "balanced" therefore always reaches the firmware
// profile, with no way for a custom profile to shadow it.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2"
)

// applyProfileLocked applies a profile — firmware or custom — to hardware and
// updates daemon state to match. It is the single implementation behind both
// the "profile" socket command and the AC/battery autoswitch watcher.
//
// The caller must hold d.hwMu and must NOT hold d.mu. This function takes d.mu
// itself, and the lock order in this package is hwMu then d.mu, always. For the
// same reason nothing reached from here may call d.effectiveProfile() — which
// takes d.mu — *while d.mu is held*. applyCustomHW does call it, from a stretch
// where it holds only hwMu; that is legal, and the distinction is what this
// sentence used to get wrong by forbidding the call outright.
func (d *Daemon) applyProfileLocked(profile string) error {
	// Stock first, before the map is consulted at all. This is the last of the
	// four layers that keep a custom profile from shadowing a firmware one, and
	// the only one that still holds if a hand-edited state file gets past the
	// other three.
	if d.isFirmwareProfile(profile) {
		return d.applyStockHW(profile)
	}

	d.mu.Lock()
	if !d.state.IsCustomProfile(profile) {
		d.mu.Unlock()
		return fmt.Errorf("unknown profile %q: not a firmware profile and not saved", profile)
	}
	p := d.state.CustomProfiles[profile]
	p.Name = profile
	if p.Empty() {
		d.mu.Unlock()
		return fmt.Errorf("profile %q has no settings saved; set a fan curve, TDP, or undervolt first", profile)
	}
	// Set the active profile before the hardware work, not after. That is what
	// makes the reconcile watcher start defending the fans *during* the apply,
	// and it lets a half-failed apply self-heal on the next reconcile tick
	// rather than leaving the daemon claiming a stock profile while a custom
	// curve is live. Deciding custom-ness and snapshotting in one critical
	// section also closes the window where a concurrent profile-delete could
	// remove the entry between the two.
	d.state.Profile = profile
	p = cloneCustomProfile(p)
	d.mu.Unlock()

	d.applyCustomHW(p)
	return nil
}

// applyCustomHW puts hardware into the state a custom profile describes.
//
// A subsystem the profile leaves nil is *cleared*, not left alone. That is what
// makes switching between two custom profiles predictable: without it, going
// from a profile with a 90 W limit and a -25 offset to one that sets neither
// leaves both in force while the daemon reports the second profile. Selecting
// A then B then A again would not give the same machine as selecting A.
//
// Ordering is the fail-closed part and is not free to rearrange:
//
//   - The profile's own curve goes on *before* its TDP, and is also handed to
//     ApplyTDPSafely so that call cannot throw it away. The floor is a per-point
//     minimum against the envelope's whole floor curve, not a replacement curve:
//     a point is raised only where it falls below that curve's value *at its own
//     temperature*, and the floor curve is written whole only when there is no
//     curve at all. Writing the curve first is still what keeps the user's curve
//     in force if the ApplyTDPSafely call fails.
//   - Clearing the TDP hands the limits back to the firmware profile underneath
//     (device.HandBackToFirmware), and comes *first*: it lowers power to the
//     stock row before the fans are touched, and ends with a release, which is
//     what re-applies the firmware's own limits. The profile's curve goes on
//     after it — pwm_enable=1 leaves the limits alone, and a release would
//     drop it.
//   - The fans are released only when no high sustained limit is in force. A
//     profile with a high TDP and no curve of its own keeps the floor
//     ApplyTDPSafely just wrote. That is checked against *hardware* and not only
//     against p.TDP: highTDP is false whenever ApplyTDPSafely failed, including
//     when it succeeded at writing the floor curve and then failed at the power
//     write, so trusting it alone would release the floor it just wrote.
//     d.checkFanFloorRelease is the same guard the fancurve handlers use.
//
// Individual failures are logged rather than returned: a profile that only
// partly applies is still the profile the user asked for, and the reconcile
// watcher keeps trying on the parts it owns.
//
// The caller must hold d.hwMu and must NOT hold d.mu: this takes d.mu itself for
// the state commit at the end, and calls d.effectiveProfile() — which also takes
// it — for the fan-floor check before that.
func (d *Daemon) applyCustomHW(p api.CustomProfile) {
	hasCurve := d.hasApplicableCurve(p.FanCurve)
	if p.TDP == nil {
		// Not controlled here, so hand the limits back to the firmware profile
		// underneath rather than leaving the previous profile's watts in force.
		if err := d.handBack(d.profileHW()); err != nil {
			slog.Warn("failed to hand the power limits back to the firmware profile", "profile", p.Name, "err", err)
		}
	}

	var wantCurve []api.FanCurvePoint
	if hasCurve {
		wantCurve = p.FanCurve.Points
		if err := d.hw.Fans.ApplyCurve(wantCurve); err != nil {
			slog.Warn("failed to apply fan curve", "profile", p.Name, "err", err)
		}
	}

	highTDP := false
	if t := p.TDP; t != nil {
		// wantCurve is what keeps the profile's own curve from being replaced by
		// the floor: ApplyTDPSafely honours it whenever it already satisfies the
		// floor, and substitutes the envelope's floor curve only when it does not.
		if d.hw.Power == nil {
			slog.Warn("profile TDP not applied", "profile", p.Name, "reason", d.hw.Missing("power", noPowerControl))
		} else if err := d.hw.Power.ApplyTDPSafely(*t, wantCurve); err != nil {
			slog.Warn("failed to apply TDP", "profile", p.Name, "err", err)
		} else {
			highTDP = t.PL1SPL > d.env().TDPMaxSafe
		}
	}

	// A profile with no TDP was released above, by HandBackToFirmware.
	if p.TDP != nil && !hasCurve && !highTDP && d.hw.Fans != nil {
		if err := d.checkFanFloorRelease(d.effectiveProfile()); err != nil {
			slog.Warn("keeping the high-TDP fan floor: the sustained limit in hardware still requires it",
				"profile", p.Name, "err", err)
		} else if err := d.hw.ReleaseFans(p.TDP); err != nil {
			// p.TDP, not nil: the release makes the firmware re-apply the profile's
			// own limits, so the TDP written above would otherwise be gone by the
			// time this returns — the "75 W does nothing" of issue #22.
			slog.Warn("failed to release fans to firmware auto", "profile", p.Name, "err", err)
		}
	}

	uvActive, deviceUV := false, false
	if uv := p.Undervolt; uv != nil {
		// The probe only where an offset is about to be written: its first run
		// is a CO reset, so probing for a profile with no offset would be the
		// speculative write by another route.
		if d.uvProbe() {
			if err := d.hw.Undervolt.Apply(uv.CPUCO); err != nil {
				slog.Warn("failed to apply undervolt", "profile", p.Name, "err", err)
			} else {
				uvActive = true
			}
		}
	} else if _, _, want := d.wantDeviceUndervolt(); want {
		// The profile sets no offset, so a slider device's undervolt setting
		// runs under it, as its remembered TDP does under a profile with no
		// TDP (handBack).
		var err error
		if deviceUV, err = d.applyDeviceUndervolt("profile " + p.Name); err != nil {
			slog.Warn("failed to apply the undervolt setting", "profile", p.Name, "err", err)
		}
	} else if d.uvApplied() {
		// Only when something is actually applied — see uvApplied. A profile
		// that sets no offset, activated on a machine that has none applied,
		// has nothing to clear.
		if err := d.hw.Undervolt.Reset(); err != nil {
			slog.Warn("failed to reset undervolt", "profile", p.Name, "err", err)
		}
	}

	// The tunables last: like the subsystems above, one the profile does not
	// carry is handed back rather than left at another profile's value.
	d.applyFeatures(p.Name, p.Features)

	d.mu.Lock()
	// Active describes hardware, so it is set here (and by
	// applyDeviceUndervolt) and nowhere else — and only when the SMU write
	// actually succeeded.
	setUndervoltActive(d.state, false)
	if uvActive {
		if cur, ok := d.state.CustomProfiles[p.Name]; ok && cur.Undervolt != nil {
			cur.Undervolt.Active = true
		}
	}
	if deviceUV && d.state.DeviceUndervolt != nil {
		d.state.DeviceUndervolt.Active = true
	}
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
}

// applyStockHW switches to a firmware profile.
//
// The order below is deliberate and load-bearing. Reset the undervolt first
// (every route to a stock profile must clear it, or a custom setting leaks into
// a stock profile). Write platform_profile next; a failure there aborts with
// state untouched. Then HandBackToFirmware: the stock row first, so a high
// custom TDP is down before the fans drop to auto, and the release last, which
// re-applies the profile's own limits — tighter than the row's, so the row must
// not be the last write.
func (d *Daemon) applyStockHW(profile string) error {
	// A slider device's undervolt setting is what runs on its firmware
	// profile, as its remembered TDP is (deviceundervolt.go); it replaces a
	// custom profile's offset rather than following a reset with a write.
	deviceUV := false
	if _, _, want := d.wantDeviceUndervolt(); want {
		var err error
		if deviceUV, err = d.applyDeviceUndervolt("firmware profile " + profile); err != nil {
			slog.Warn("failed to apply the undervolt setting", "err", err)
		}
	} else if d.uvApplied() {
		if err := d.hw.Undervolt.Reset(); err != nil {
			slog.Warn("failed to reset undervolt", "err", err)
		}
	}
	if d.hw.Profiles == nil {
		return fmt.Errorf("no platform profile control on this device")
	}
	// Hand the tunables back before the profile write, not after: the write
	// is what power-profiles-daemon answers with its own values for the new
	// profile (EPP), and those must land last.
	d.applyFeatures(profile, nil)
	if err := d.setPlatformProfile(profile); err != nil {
		return err
	}
	if err := d.handBack(profile); err != nil {
		slog.Warn("failed to hand the power limits back to the firmware profile", "profile", profile, "err", err)
	}

	d.mu.Lock()
	d.state.Profile = profile
	setUndervoltActive(d.state, false)
	if deviceUV && d.state.DeviceUndervolt != nil {
		d.state.DeviceUndervolt.Active = true
	}
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	return nil
}

// handBack puts a firmware profile's power limits in force: on a slider device
// with a remembered TDP, that TDP (the slider's value is what runs whenever no
// custom profile does); otherwise device.HandBackToFirmware. The caller holds
// hwMu and must not hold d.mu.
func (d *Daemon) handBack(profile string) error {
	if wrote, err := d.applyDeviceTDP("firmware profile " + profile); wrote {
		return err
	}
	return d.hw.HandBackToFirmware(profile)
}

// setUndervoltActive stamps the Active flag across every saved profile and the
// slider device's remembered offset. Curve Optimizer is global hardware state,
// so at most one of them can be applied; clearing all of them is both correct
// and immune to the active profile having changed underneath. Caller must hold
// d.mu.
func setUndervoltActive(s api.State, active bool) {
	for _, p := range s.CustomProfiles {
		if p.Undervolt != nil {
			p.Undervolt.Active = active
		}
	}
	if s.DeviceUndervolt != nil {
		s.DeviceUndervolt.Active = active
	}
}

// undervoltActive reports whether any saved profile, or the slider device's
// remembered offset, claims its Curve Optimizer offset is applied in hardware.
//
// It walks exactly what setUndervoltActive stamps, and deliberately so: the two
// are the write and the read of one fact, and a getter that consulted a
// different field would drift from the setter silently. CO is global hardware
// and at most one offset can be applied, so "anything says active" is the
// whole question.
func undervoltActive(s api.State) bool {
	if s.DeviceUndervolt != nil && s.DeviceUndervolt.Active {
		return true
	}
	for _, p := range s.CustomProfiles {
		if p.Undervolt != nil && p.Undervolt.Active {
			return true
		}
	}
	return false
}

// UndervoltApplied reports whether the saved state says a Curve Optimizer
// offset is applied in hardware.
//
// It exists for the CLI's no-daemon paths, which have to make exactly the
// decision d.uvApplied() makes and have no Daemon to ask. Reading the same
// state file is what keeps the two answers identical — a second rule expressed
// differently in cmd/ is how the fan-floor checks drifted apart, and the
// consequence here is worse than an inconsistent message: it is a speculative
// MP1 mailbox write on a machine with no offset applied, the one with a known
// hard-hang mode. See Daemon.uvApplied for the full reasoning and the trade.
//
// Cheap enough to call inline: loadState reads one small file and the no-daemon
// paths run at most once per process.
func UndervoltApplied() bool {
	return undervoltActive(loadState())
}

// editTarget names the custom profile a fancurve/tdp/undervolt command edits,
// and says whether that profile is the active one — which is what decides
// whether the command also writes hardware.
type editTarget struct {
	Name string
	Live bool
	// Active reports whether this profile was already the selected one when the
	// command ran. It differs from Live in exactly one case: a bare edit made
	// while a *firmware* profile is active resolves to "custom", which is Live
	// (a --set writes hardware and activates it) but was not Active.
	//
	// The reset handlers need that distinction and the set handlers do not.
	// "Create and activate custom" is the right reading of `fancurve --set` on a
	// firmware profile — the user is establishing a custom setting. It is the
	// wrong reading of `fancurve --reset`, which asks to *remove* one: resolving
	// it to "custom" and committing the cleared profile deleted whatever the user
	// had saved there and switched the reported profile to it. See the reset
	// handlers for the specific damage each one did.
	Active  bool
	Profile api.CustomProfile // the profile as it stands before the edit
}

// implicit reports whether this target was conjured by the command rather than
// chosen: the bare-edit case on a firmware profile, where a --set creates and
// activates "custom". It is the exact condition the reset handlers must skip
// their state commit on.
//
// Live && !Active, and not simply !Active — a --profile target that is not
// running is also inactive, and a reset there must still clear the stored
// setting. That is the whole point of --profile: edit a profile you are not on.
func (t editTarget) implicit() bool { return t.Live && !t.Active }

// freshImplicit strips the stored contents from an implicit target, so a bare
// edit made while a firmware profile is active establishes exactly the setting
// being edited and nothing else. Resurrecting whatever "custom" stored last
// let a tdp set drag a months-old fan curve into hardware, and a fan-curve set
// hand the reconcile watcher a stored 93W TDP to restore two seconds later
// (Jeff, 2026-08-14: "start fresh"). Keeping bundles is what named profiles
// and Save As are for; an explicit --profile custom edit still edits in place,
// and `profile --set custom` still recalls whatever the profile holds — though
// after a bare edit that is only the edit itself.
//
// The reset handlers deliberately do not call this: they key on implicit() to
// skip the commit entirely, because clearing a profile the user never selected
// is silent data loss (see handleTDPReset). An *edit* overwriting the profile
// is the user establishing new contents; a reset touching it would be the
// daemon discarding old ones.
func (t editTarget) freshImplicit() editTarget {
	if t.implicit() {
		t.Profile = api.CustomProfile{Name: t.Name}
	}
	return t
}

// resolveEditTarget works out which profile a setting command edits.
//
// An empty name means the active profile, creating and activating the default
// "custom" profile when a firmware profile is active — which is exactly how
// z13ctl behaved before named profiles existed, so no existing invocation
// changes meaning. A name selects that profile without activating it, which is
// what makes it possible to build the battery profile while running on AC.
//
// Caller must hold d.mu.
func (d *Daemon) resolveEditTargetLocked(name string) (editTarget, error) {
	// A lookup, so fold case: profile names are always stored lowercase.
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		// The profile currently running. When a firmware profile is active that
		// is the default custom profile, created and activated by this very
		// edit, so the target is live either way — but it was not Active, which
		// is what the reset handlers key on.
		name = d.state.Profile
		active := d.state.IsCustomProfile(name)
		if !active {
			name = api.DefaultCustomProfile
		}
		return d.editTargetLocked(name, true, active), nil
	}
	if api.IsKernelProfileName(name) {
		return editTarget{}, fmt.Errorf("%q is a firmware profile name and has no custom settings to edit", name)
	}
	if name != api.DefaultCustomProfile && !d.state.IsCustomProfile(name) {
		return editTarget{}, fmt.Errorf("unknown profile %q; create it with 'voltaire profile --create %s'", name, name)
	}
	// A named target is Live exactly when it is the selected profile, so the two
	// coincide here; only the bare-edit path above can separate them.
	live := name == d.state.Profile
	return d.editTargetLocked(name, live, live), nil
}

// editTargetLocked builds the target for a known profile name. Caller must hold
// d.mu.
func (d *Daemon) editTargetLocked(name string, live, active bool) editTarget {
	p := d.state.CustomProfiles[name]
	p.Name = name
	return editTarget{Name: name, Live: live, Active: active, Profile: cloneCustomProfile(p)}
}

// commitEditLocked writes an edited profile back and, when it is the live one,
// makes it the active profile. Caller must hold d.mu; returns the snapshot to
// hand to saveState after unlocking.
func (d *Daemon) commitEditLocked(t editTarget, p api.CustomProfile) api.State {
	p.Name = t.Name
	if d.state.CustomProfiles == nil {
		d.state.CustomProfiles = make(map[string]api.CustomProfile, 1)
	}
	d.state.CustomProfiles[t.Name] = p
	if t.Live {
		d.state.Profile = t.Name
	}
	return cloneState(d.state)
}

// activeTDPFor returns the sustained limit a curve edit must clear.
//
// For the live profile that is whatever hardware reports, which is ground truth
// and can disagree with saved state. For any other profile hardware says
// nothing, so the limit to check against is the one stored in that same
// profile — which is what stops a profile being saved in a state that would be
// unsafe the moment it is activated.
func (d *Daemon) floorLimitFor(t editTarget) int {
	if t.Live {
		if d.hw.Power == nil {
			// No power control means no limit to clear.
			return 0
		}
		tdp, err := d.hw.Power.ReadEffective(t.Name)
		if err != nil {
			// A PPT read failure is deliberately not a refusal: the guard is
			// best-effort and must not make fan control unavailable.
			return 0
		}
		return tdp.PL1SPL
	}
	if t.Profile.TDP == nil {
		return 0
	}
	return t.Profile.TDP.PL1SPL
}

func (d *Daemon) handleProfile(req request) response {
	if req.Set == "" {
		return response{OK: false, Error: "profile requires a set field"}
	}
	profile := strings.ToLower(req.Set)

	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	if err := d.applyProfileLocked(profile); err != nil {
		return response{OK: false, Error: "profile: " + err.Error()}
	}
	slog.Info("profile", "set", profile)
	return response{OK: true}
}

// handleProfileCreate adds an empty custom profile without activating it.
//
// The name is validated as typed, not case-folded first: silently creating
// "gaming" from "Gaming" leaves the user looking for a profile under a name
// that is not there. Lookups are lenient in the other direction — selecting or
// editing a profile does fold case.
func (d *Daemon) handleProfileCreate(req request) response {
	name := strings.TrimSpace(req.Set)
	if err := api.ValidateProfileName(name); err != nil {
		return response{OK: false, Error: "profile-create: " + err.Error()}
	}
	// hwMu even though this writes no hardware: the fancurve/tdp/undervolt
	// handlers resolve a target under d.mu, release it for the hardware write,
	// and commit the profile back under d.mu again. Mutating the profile map
	// inside that window would be silently undone by the commit — or, for a
	// delete, undone by resurrecting the profile. hwMu is what makes the whole
	// resolve-write-commit span exclusive.
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	if _, exists := d.state.CustomProfiles[name]; exists {
		d.mu.Unlock()
		return response{OK: false, Error: "profile-create: profile " + name + " already exists"}
	}
	if d.state.CustomProfiles == nil {
		d.state.CustomProfiles = make(map[string]api.CustomProfile, 1)
	}
	d.state.CustomProfiles[name] = api.CustomProfile{Name: name}
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	slog.Info("profile-create", "profile", name)
	return response{OK: true}
}

// handleProfileSave copies the active custom profile under a new name. It does
// not activate the copy: saving is a bookmark, not a switch.
func (d *Daemon) handleProfileSave(req request) response {
	name := strings.TrimSpace(req.Set)
	if err := api.ValidateProfileName(name); err != nil {
		return response{OK: false, Error: "profile-save: " + err.Error()}
	}
	// hwMu for the same reason as handleProfileCreate.
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	src, ok := d.state.ActiveCustomProfile()
	if !ok && d.hw.PowerSlider {
		// On a slider device the TDP setting is what is running when no
		// custom profile is, so that is what Save As keeps: the way to turn a
		// slider position into a profile to load back later (Jeff,
		// 2026-11-17). Before anything was set the firmware's preset is in
		// force, and a profile holding it would be a copy of the firmware.
		var uv *api.UndervoltState
		if cur := d.state.DeviceUndervolt; cur != nil && cur.CPUCO != 0 {
			uv = &api.UndervoltState{CPUCO: cur.CPUCO} // not applied as the copy's
		}
		if d.state.DeviceTDP == nil && uv == nil {
			d.mu.Unlock()
			return response{OK: false, Error: "profile-save: the TDP is at the firmware's preset; set one first"}
		}
		src, ok = api.CustomProfile{Name: "the TDP setting", TDP: d.state.DeviceTDP, Undervolt: uv}, true
	}
	if !ok {
		d.mu.Unlock()
		return response{OK: false, Error: "profile-save: no custom profile is active; there is nothing to copy"}
	}
	if src.Empty() {
		d.mu.Unlock()
		return response{OK: false, Error: "profile-save: the active profile has no settings to copy"}
	}
	p := cloneCustomProfile(src)
	p.Name = name
	if p.Undervolt != nil {
		// Active describes hardware, and the copy is not the profile running.
		p.Undervolt.Active = false
	}
	if d.state.CustomProfiles == nil {
		d.state.CustomProfiles = make(map[string]api.CustomProfile, 1)
	}
	d.state.CustomProfiles[name] = p
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	slog.Info("profile-save", "profile", name, "from", src.Name)
	return response{OK: true}
}

// handleProfileDelete removes a saved custom profile.
//
// It refuses to delete the active profile or one referenced by autoswitch.
// Deleting the active one would leave state.Profile naming a profile that no
// longer exists, which makes IsCustomProfile false and silently stops the
// reconcile watcher defending a live custom fan curve — a thermal regression
// with no log line. Both refusals are trivially reversible: switch away, or
// reconfigure autoswitch, then delete.
func (d *Daemon) handleProfileDelete(req request) response {
	name := strings.ToLower(strings.TrimSpace(req.Set))
	if name == "" {
		return response{OK: false, Error: "profile-delete requires a set field"}
	}
	// hwMu for the same reason as handleProfileCreate. It also keeps a delete
	// from landing part-way through applyProfileLocked, which would leave
	// state.Profile naming a profile that no longer exists — and so stop the
	// reconcile watcher defending a fan curve that is live in hardware.
	d.hwMu.Lock()
	defer d.hwMu.Unlock()

	d.mu.Lock()
	if refusal := d.deleteRefusalLocked(name); refusal != "" {
		d.mu.Unlock()
		return response{OK: false, Error: "profile-delete: " + refusal}
	}
	delete(d.state.CustomProfiles, name)
	s := cloneState(d.state)
	d.mu.Unlock()
	d.saveAndNotify(s)
	slog.Info("profile-delete", "profile", name)
	return response{OK: true}
}

// deleteRefusalLocked returns the reason a profile may not be deleted, or "".
// Caller must hold d.mu.
func (d *Daemon) deleteRefusalLocked(name string) string {
	if _, ok := d.state.CustomProfiles[name]; !ok {
		return "no saved profile named " + name
	}
	if d.state.Profile == name {
		return name + " is the active profile; switch to another profile first"
	}
	if a := d.state.Autoswitch; a != nil {
		if a.AC == name {
			return name + " is the autoswitch AC profile; change it first"
		}
		if a.Battery == name {
			return name + " is the autoswitch battery profile; change it first"
		}
	}
	return ""
}

// handleProfileList answers profile-list: every custom profile as an
// api.ProfileListEntry, marked active so a client need not correlate against
// get-state.
func (d *Daemon) handleProfileList() response {
	d.mu.Lock()
	s := cloneState(d.state)
	d.mu.Unlock()

	names := make([]string, 0, len(s.CustomProfiles)+1)
	for name := range s.CustomProfiles {
		names = append(names, name)
	}
	// "custom" is always addressable even before it has ever been populated,
	// so list it whether or not it has an entry.
	if _, ok := s.CustomProfiles[api.DefaultCustomProfile]; !ok {
		names = append(names, api.DefaultCustomProfile)
	}
	slices.Sort(names)

	out := make([]api.ProfileListEntry, 0, len(names))
	for _, name := range names {
		p := s.CustomProfiles[name]
		p.Name = name
		out = append(out, api.ProfileListEntry{CustomProfile: p, Active: s.Profile == name})
	}
	data, _ := json.Marshal(out)
	return response{OK: true, Value: string(data)}
}

// isFirmwareProfile reports whether name is a firmware profile this device
// offers — the only names that may ever be written to platform_profile
// (driver.ProfileController's contract, enforced here rather than trusted to
// every caller). A kernel profile name the device does not offer is neither
// firmware nor custom, so it is refused as unknown. Names lists the handler's
// cached choices; it never reaches the EC.
func (d *Daemon) isFirmwareProfile(name string) bool {
	return slices.Contains(d.firmwareProfiles(), name)
}

// firmwareProfiles is the device's firmware profile names, nil without
// profile control.
func (d *Daemon) firmwareProfiles() []string {
	if d.hw.Profiles == nil {
		return nil
	}
	return d.hw.Profiles.Names()
}

// setPlatformProfile writes platform_profile through the device's profile
// controller and records the value for the reconcile watcher, which would
// otherwise log the daemon's own switch as one made by another tool. Every
// daemon write to platform_profile goes through here.
func (d *Daemon) setPlatformProfile(name string) error {
	if err := d.hw.Profiles.Set(name); err != nil {
		return err
	}
	d.ownProfileWrite.Store(&name)
	return nil
}
