package device

// toggles.go — several Toggles drivers served as one, as mergedButtons serves
// several button watchers: the core firmware toggles beside the features
// plugins contribute. The daemon and every client keep reading one
// Device.Toggles.

import (
	"errors"

	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// MergeToggles returns one Toggles serving every part's toggles, in part
// order. nil parts are skipped; with one part left it is returned as is, so
// its optional interfaces (driver.RebootPending, driver.ToggleReleaser) stay
// visible, and with none the result is nil.
//
// An ID is owned by the first part that lists it: a later part's toggle with
// the same ID is not offered. Core comes first, so a plugin feature cannot
// shadow a firmware toggle (plugin ids are namespaced "<plugin>.<name>" in
// any case).
func MergeToggles(parts ...driver.Toggles) driver.Toggles {
	var live mergedToggles
	for _, p := range parts {
		if p != nil {
			live = append(live, p)
		}
	}
	switch len(live) {
	case 0:
		return nil
	case 1:
		return live[0]
	}
	return live
}

// mergedToggles is MergeToggles' result for two or more parts.
type mergedToggles []driver.Toggles

// List is every part's toggles in part order, each ID once.
func (m mergedToggles) List() []driver.ToggleSpec {
	var out []driver.ToggleSpec
	seen := map[string]bool{}
	for _, p := range m {
		for _, s := range p.List() {
			if !seen[s.ID] {
				seen[s.ID] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// owner is the part that lists id first, nil when none does.
func (m mergedToggles) owner(id string) driver.Toggles {
	for _, p := range m {
		for _, s := range p.List() {
			if s.ID == id {
				return p
			}
		}
	}
	return nil
}

// Get reads id from the part that owns it.
func (m mergedToggles) Get(id string) (int, error) {
	if p := m.owner(id); p != nil {
		return p.Get(id)
	}
	return 0, driver.ErrUnsupported
}

// Set writes id through the part that owns it.
func (m mergedToggles) Set(id string, value int) error {
	if p := m.owner(id); p != nil {
		return p.Set(id, value)
	}
	return driver.ErrUnsupported
}

// Release hands id back through the part that owns it, when that part can.
func (m mergedToggles) Release(id string) error {
	if r, ok := m.owner(id).(driver.ToggleReleaser); ok {
		return r.Release(id)
	}
	return driver.ErrUnsupported
}

// PendingReboot is true when any part says a setting waits on a restart. It
// answers false only when every part can say and said so; otherwise it is an
// error, since "cannot say" is not "nothing is pending" (driver.RebootPending)
// and a core driver that cannot say would otherwise be reported clean on a
// plugin's word.
func (m mergedToggles) PendingReboot() (bool, error) {
	var errs []error
	for _, p := range m {
		rp, ok := p.(driver.RebootPending)
		if !ok {
			errs = append(errs, driver.ErrUnsupported)
			continue
		}
		pending, err := rp.PendingReboot()
		switch {
		case err != nil:
			errs = append(errs, err)
		case pending:
			return true, nil
		}
	}
	return false, errors.Join(errs...)
}
