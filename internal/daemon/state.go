package daemon

// state.go — State persistence via $XDG_STATE_HOME.
//
// State and LightingState types are defined in the public api package
// (github.com/voltaire-app/voltaire/api/v2) and used here for persistence.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/voltaire-app/voltaire/api/v2"
)

// noHomeWarnOnce keeps the unresolvable-home warning to a single line per
// process. A var so tests can reset it.
var noHomeWarnOnce = new(sync.Once)

func defaultState() api.State {
	return api.State{
		Lighting: api.LightingState{
			Enabled:    true,
			Mode:       "static",
			Color:      "FF0000",
			Color2:     "000000",
			Speed:      "normal",
			Brightness: 3,
		},
	}
}

// statePath returns the XDG-compliant path for the state file.
//
// With neither XDG_STATE_HOME nor a resolvable home directory, os.UserHomeDir
// returns an error and an empty string — which would silently yield the
// absolute path "/.local/state/voltaire/state.json", unwritable for any
// non-root user. Fall back to a temp dir so state is at least writable for the
// life of the boot rather than every save failing.
func statePath() string {
	return statePathFor("voltaire")
}

// oldStatePath is where every pre-2.0 release kept the state file. loadState
// migrates it to statePath on first run; nothing ever writes here again.
func oldStatePath() string {
	return statePathFor("z13ctl")
}

func statePathFor(app string) string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			// Warn once: statePath is called on every save, so an unconditional
			// warning here would put a line in the journal for every command.
			noHomeWarnOnce.Do(func() {
				slog.Warn("cannot determine home directory; state will not persist across reboots", "err", err)
			})
			return filepath.Join(os.TempDir(), app, "state.json")
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, app, "state.json")
}

// migrateOldStateFile copies the pre-2.0 z13ctl state file to path when path
// does not exist yet.
//
// Copy, never move: silent state loss is the known total-loss failure mode of
// a migration like this, and the old file staying in place is what makes a
// downgrade to a 1.x z13ctl safe for the whole 2.x line — it finds its state
// exactly where it left it. The copy is deliberately byte-for-byte with no
// parsing: a corrupt old file must arrive intact so loadState's own
// corrupt-file preservation applies to it, rather than being judged (and
// possibly discarded) here.
func migrateOldStateFile(path string) {
	if _, err := os.Stat(path); err == nil || !os.IsNotExist(err) {
		return // new-path file exists (or is unstatable); never overwrite it
	}
	old := oldStatePath()
	data, err := os.ReadFile(old)
	if err != nil {
		return // nothing to migrate
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		slog.Warn("cannot create state directory for migration", "path", path, "err", err)
		return
	}
	// Temp-file + rename, same atomicity as saveState: a power cut mid-copy
	// must not leave a half-written file that the next load preserves as
	// corrupt and replaces with defaults.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		slog.Warn("cannot copy old state file", "from", old, "err", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		slog.Warn("cannot move migrated state into place", "to", path, "err", err)
		return
	}
	slog.Info("migrated state from z13ctl", "from", old, "to", path)
}

// loadState reads persisted state. Returns defaultState() if the file is
// missing or cannot be parsed.
//
// A file that exists but does not parse is preserved as state.json.corrupt
// before defaults are returned: the daemon saves state on the next command, so
// otherwise a truncated write (a power cut mid-save on a filesystem that does
// not honour the temp-file rename) would silently discard every saved setting
// with nothing left to inspect or recover from.
func loadState() api.State {
	path := statePath()
	migrateOldStateFile(path)
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("cannot read state file; starting from defaults", "path", path, "err", err)
		}
		return defaultState()
	}
	var s api.State
	if err := json.Unmarshal(data, &s); err != nil {
		slog.Warn("state file is corrupt; starting from defaults", "path", path, "err", err)
		bad := path + ".corrupt"
		if renameErr := os.Rename(path, bad); renameErr != nil {
			slog.Warn("failed to preserve corrupt state file", "path", bad, "err", renameErr)
		} else {
			slog.Warn("corrupt state file preserved", "path", bad)
		}
		return defaultState()
	}
	// Repair partially-populated lighting entries on the way in, so the fix
	// reaches everything reading daemon state — including get-state, which would
	// otherwise hand a GUI an entry with an empty mode and colour — and so the
	// repair is persisted by the next save rather than reapplied on every read.
	s.Lighting = normalizeLightingState(s.Lighting, defaultState().Lighting)
	for name, ls := range s.Devices {
		s.Devices[name] = normalizeLightingState(ls, s.Lighting)
	}
	return migrateCustomProfiles(s)
}

// migrateCustomProfiles brings a loaded state up to the current schema.
//
// State files written before named profiles existed carry the custom fan curve,
// TDP and undervolt in the top-level FanCurve/TDP/Undervolt fields; those become
// the "custom" profile. Newer files carry CustomProfiles and the top-level
// fields are only a projection of the active profile, so they are discarded and
// rebuilt rather than trusted.
//
// It also renames any custom profile whose name is a kernel firmware profile
// name (renameReservedProfiles). Validation rejects those at the door, but
// state.json is a plain file a user can edit, and the reservation widened in
// 2.0 from the Z13's three names to the whole kernel vocabulary — so a profile
// a user legitimately created as "low-power" must survive under a new name
// rather than be shadowed, or deleted.
func migrateCustomProfiles(s api.State) api.State {
	if s.CustomProfiles == nil && (s.FanCurve != nil || s.TDP != nil || s.Undervolt != nil) {
		p := api.CustomProfile{
			Name:      api.DefaultCustomProfile,
			FanCurve:  s.FanCurve,
			TDP:       s.TDP,
			Undervolt: s.Undervolt,
		}
		if p.Undervolt != nil {
			// Active describes hardware, which has not been written yet.
			p.Undervolt.Active = false
		}
		s.CustomProfiles = map[string]api.CustomProfile{api.DefaultCustomProfile: p}
		slog.Info("migrated saved custom settings into the \"custom\" profile")
	}
	s = renameReservedProfiles(s)
	for name := range s.CustomProfiles {
		if name == "" {
			slog.Warn("dropping custom profile with an empty name")
			delete(s.CustomProfiles, name)
			continue
		}
		// The name field is what profile --list reports; a hand-edited file may
		// disagree with the key, and the key is the addressable one.
		p := s.CustomProfiles[name]
		p.Name = name
		s.CustomProfiles[name] = p
	}
	// An active profile that resolves to nothing — deleted by a hand edit, or
	// dropped by a downgrade — must not be carried forward. Left in place it
	// reads as neither stock nor custom, so nothing restores it and every later
	// lookup falls through to an error. Clearing it makes effectiveProfile fall
	// back to platform_profile, which is the honest answer.
	// Kernel names are kept here: whether this device offers one is a question
	// for the assembled device, which Run() asks before writing anything.
	if s.Profile != "" && !api.IsKernelProfileName(s.Profile) && !s.IsCustomProfile(s.Profile) {
		slog.Warn("saved profile no longer exists; falling back to the firmware profile", "profile", s.Profile)
		s.Profile = ""
	}

	// The legacy fields are an output projection, never in-memory storage, so
	// clear them here: leaving a copy behind invites a future edit to read the
	// stale one instead of the profile map.
	s.FanCurve, s.TDP, s.Undervolt = nil, nil, nil
	return s
}

// withLegacyProjection returns s with the top-level FanCurve/TDP/Undervolt
// fields filled in from the custom profile those fields used to mean.
//
// They are no longer storage — CustomProfiles is — but they remain part of the
// get-state response and of the state file, so clients and daemons written
// before named profiles existed keep working. Everything inside the daemon
// reads the profile map; this projection exists purely for the wire, and is
// applied at the two serialization boundaries (saveState and get-state).
//
// The source is the active custom profile, or "custom" when a firmware profile
// is active — i.e. whatever a bare "undervolt --set" would edit and
// "profile --set custom" would recall. Projecting nothing on a firmware profile
// would be a regression on both sides: a GUI showing "saved undervolt, not
// active" would lose the value it displays, and a downgrade taken while on a
// firmware profile would write those settings away entirely. Active is false
// throughout in that case, since a firmware profile clears the offset in
// hardware, so nothing here can read as applied when it is not.
func withLegacyProjection(s api.State) api.State {
	p, ok := s.ActiveCustomProfile()
	if !ok {
		p = s.CustomProfiles[api.DefaultCustomProfile]
	}
	s.FanCurve = p.FanCurve
	s.TDP = p.TDP
	s.Undervolt = p.Undervolt
	return s
}

// cloneState returns a deep copy of s that shares no mutable memory with it.
//
// api.State holds two maps and five pointer fields, so the plain struct copy in
// "s := d.state" still aliases live daemon state. Handlers release d.mu before
// calling saveState, so marshaling an aliased snapshot races with any handler
// that mutates a map or dereferences a pointer under the lock — a concurrent
// map read/write, which the Go runtime turns into an unrecoverable crash rather
// than a catchable panic. Always snapshot through this before unlocking.
//
// CustomProfiles needs a copy per entry, not just a new map header: each entry
// carries three pointers and a slice, and a shallow copy would share every one
// of them.
func cloneState(s api.State) api.State {
	c := s
	if s.Devices != nil {
		c.Devices = make(map[string]api.LightingState, len(s.Devices))
		for k, v := range s.Devices {
			c.Devices[k] = v
		}
	}
	if s.CustomProfiles != nil {
		c.CustomProfiles = make(map[string]api.CustomProfile, len(s.CustomProfiles))
		for k, v := range s.CustomProfiles {
			c.CustomProfiles[k] = cloneCustomProfile(v)
		}
	}
	if s.Autoswitch != nil {
		as := *s.Autoswitch
		c.Autoswitch = &as
	}
	c.TDP = cloneTDP(s.TDP)
	c.DeviceTDP = cloneTDP(s.DeviceTDP)
	c.DeviceUndervolt = cloneUndervolt(s.DeviceUndervolt)
	c.Undervolt = cloneUndervolt(s.Undervolt)
	c.FanCurve = cloneFanCurve(s.FanCurve)
	c.Telemetry = cloneTelemetrySample(s.Telemetry)
	if s.RPM != nil {
		c.RPM = append([]int(nil), s.RPM...)
	}
	if s.BatteryPowerW != nil {
		w := *s.BatteryPowerW
		c.BatteryPowerW = &w
	}
	if s.Rumble != nil {
		r := *s.Rumble
		c.Rumble = &r
	}
	if s.CPUBoost != nil {
		b := *s.CPUBoost
		c.CPUBoost = &b
	}
	if s.PendingReboot != nil {
		p := *s.PendingReboot
		c.PendingReboot = &p
	}
	if s.TDPLimits != nil {
		l := *s.TDPLimits
		c.TDPLimits = &l
	}
	if s.Features != nil {
		c.Features = make(map[string]int, len(s.Features))
		for k, v := range s.Features {
			c.Features[k] = v
		}
	}
	return c
}

// cloneTelemetrySample deep-copies the live-edge sample: one slice and nine
// pointer fields. The daemon's persisted state never carries one — it is
// filled per get-state reply on the cloned snapshot — but cloneState's
// contract is that no pointer on api.State survives it shallow, because the
// next handler to set one earlier than expected turns an alias into the
// concurrent-map-crash class of bug this function exists to prevent.
func cloneTelemetrySample(t *api.TelemetrySample) *api.TelemetrySample {
	if t == nil {
		return nil
	}
	c := *t
	if t.RPM != nil {
		c.RPM = append([]int(nil), t.RPM...)
	}
	cloneFloat := func(p *float64) *float64 {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	cloneInt := func(p *int) *int {
		if p == nil {
			return nil
		}
		v := *p
		return &v
	}
	c.BatteryPowerW = cloneFloat(t.BatteryPowerW)
	c.BatteryLevelPct = cloneInt(t.BatteryLevelPct)
	c.GPUPowerW = cloneFloat(t.GPUPowerW)
	c.NPUPowerW = cloneFloat(t.NPUPowerW)
	c.NetRxMBps = cloneFloat(t.NetRxMBps)
	c.NetTxMBps = cloneFloat(t.NetTxMBps)
	c.CPUUtilPct = cloneInt(t.CPUUtilPct)
	c.GPUUtilPct = cloneInt(t.GPUUtilPct)
	c.NPUUtilPct = cloneInt(t.NPUUtilPct)
	return &c
}

// cloneCustomProfile deep-copies one profile, including the fan curve's points.
func cloneCustomProfile(p api.CustomProfile) api.CustomProfile {
	p.FanCurve = cloneFanCurve(p.FanCurve)
	p.TDP = cloneTDP(p.TDP)
	p.Undervolt = cloneUndervolt(p.Undervolt)
	p.Features = maps.Clone(p.Features)
	return p
}

func cloneFanCurve(fc *api.FanCurveState) *api.FanCurveState {
	if fc == nil {
		return nil
	}
	c := *fc
	if fc.Points != nil {
		c.Points = append([]api.FanCurvePoint(nil), fc.Points...)
	}
	return &c
}

func cloneTDP(t *api.TDPState) *api.TDPState {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

func cloneUndervolt(uv *api.UndervoltState) *api.UndervoltState {
	if uv == nil {
		return nil
	}
	c := *uv
	return &c
}

// saveState atomically writes state to disk. The legacy FanCurve/TDP/Undervolt
// fields are projected from the active profile on the way out so that a daemon
// from before named profiles existed still finds the active profile's settings.
func saveState(s api.State) error {
	s = withLegacyProjection(s)
	path := statePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		// Don't leave the temp file behind: a rename that fails once tends to
		// keep failing, and every subsequent save would rewrite the same orphan.
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// legacyFirmwareNames are the names reserved before 2.0 (the Z13's firmware
// profiles). A state reference to one of them always meant the firmware
// profile, never a custom profile of that name, which could not be selected.
var legacyFirmwareNames = []string{"quiet", "balanced", "performance"}

// renameReservedProfiles moves every custom profile whose name is now a
// reserved kernel profile name to "user-<name>" (numbered if that is taken),
// and logs each move. Nothing is dropped: the settings are the user's.
//
// References follow the profile only where they could have meant it. A saved
// active profile or autoswitch target naming quiet/balanced/performance meant
// the firmware profile (those were reserved already); one naming low-power,
// cool, balanced-performance or max-power meant the custom profile, which was
// a legal name until the reservation widened.
func renameReservedProfiles(s api.State) api.State {
	var reserved []string
	for name := range s.CustomProfiles {
		if api.IsKernelProfileName(name) {
			reserved = append(reserved, name)
		}
	}
	slices.Sort(reserved) // deterministic numbering
	for _, old := range reserved {
		renamed := "user-" + old
		for n := 2; ; n++ {
			if _, taken := s.CustomProfiles[renamed]; !taken && !api.IsReservedProfileName(renamed) {
				break
			}
			renamed = fmt.Sprintf("user-%s-%d", old, n)
		}
		p := s.CustomProfiles[old]
		p.Name = renamed
		s.CustomProfiles[renamed] = p
		delete(s.CustomProfiles, old)
		slog.Warn("renamed a custom profile whose name is reserved for a firmware profile",
			"from", old, "to", renamed)

		if slices.Contains(legacyFirmwareNames, old) {
			continue
		}
		if s.Profile == old {
			s.Profile = renamed
		}
		if a := s.Autoswitch; a != nil {
			if a.AC == old {
				a.AC = renamed
			}
			if a.Battery == old {
				a.Battery = renamed
			}
		}
	}
	return s
}
