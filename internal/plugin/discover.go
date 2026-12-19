package plugin

// discover.go — where plugins are installed, and which one of a pair with the
// same id is used.

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/voltaire-app/voltaire/v2/internal/device"
)

// PackagedDir is where packages install plugins, one directory per id. Only
// plugins here can ask for permissions, and setup reads nothing else.
const PackagedDir = "/usr/share/voltaire/plugins"

// UserDir is where a user installs plugins: voltaire/plugins under the
// user's config directory ($XDG_CONFIG_HOME, else ~/.config); "" when there
// is no home directory.
func UserDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "voltaire", "plugins")
}

// Discover lists the plugins installed under packaged and user (either may
// be "" or missing), sorted by id. A user plugin replaces a packaged one
// with the same id. A plugin whose manifest cannot be read or fails its
// checks is left out and reported in problems: one bad plugin never stops
// the others.
func Discover(packaged, user string) (plugins []Manifest, problems []error) {
	byID := map[string]Manifest{}
	for _, root := range []struct {
		dir      string
		packaged bool
	}{{packaged, true}, {user, false}} {
		found, bad := scan(root.dir, root.packaged)
		problems = append(problems, bad...)
		for _, m := range found {
			byID[m.ID] = m // the user pass runs second, so it wins
		}
	}
	for _, m := range byID {
		plugins = append(plugins, m)
	}
	sort.Slice(plugins, func(i, j int) bool { return plugins[i].ID < plugins[j].ID })
	return plugins, problems
}

// scan loads every plugin directory directly under root.
func scan(root string, packaged bool) (found []Manifest, problems []error) {
	if root == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{fmt.Errorf("plugins: %w", err)}
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, e.Name())
		// Follow a symlinked plugin directory; skip a plain file.
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			continue
		}
		m, err := Load(dir, packaged)
		if err != nil {
			problems = append(problems, fmt.Errorf("plugin %s: %w", e.Name(), err))
			continue
		}
		found = append(found, m)
	}
	return found, problems
}

// DeviceSources is what device.Load needs from the installed plugins: every
// device file they ship, and which classes each serves. A plugin whose
// devices directory cannot be listed is reported and its files skipped.
func DeviceSources(plugins []Manifest) (device.Sources, []error) {
	var src device.Sources
	var problems []error
	for _, m := range plugins {
		src.Plugins = append(src.Plugins, device.PluginInfo{ID: m.ID, Classes: slices.Clone(m.Classes)})
		files, err := m.DeviceFiles()
		if err != nil {
			problems = append(problems, fmt.Errorf("plugin %s: %w", m.ID, err))
			continue
		}
		for _, f := range files {
			src.Extras = append(src.Extras, device.Extra{Path: f, Plugin: m.ID, Packaged: m.Packaged})
		}
	}
	return src, problems
}

// Catalog discovers the plugins installed under packaged and user and loads
// the device catalog with their device files and the user's own from
// devices (device.UserDir; "" for none). problems lists every plugin and
// device file that was left out, and why; err is a build defect in the
// embedded device files only.
func Catalog(packaged, user, devices string) (cat device.Catalog, plugins []Manifest, problems []error, err error) {
	plugins, problems = Discover(packaged, user)
	src, bad := DeviceSources(plugins)
	problems = append(problems, bad...)
	own, err := device.UserFiles(devices)
	if err != nil {
		problems = append(problems, fmt.Errorf("device files in %s: %w", devices, err))
	}
	src.Extras = append(src.Extras, own...)
	cat, err = device.Load(src)
	if err != nil {
		return device.Catalog{}, nil, nil, err
	}
	return cat, plugins, append(problems, cat.Problems...), nil
}

// Report is what `voltaire plugins report` prints for setup: run as the
// user whose plugins setup was told to read, so root never opens a file in
// that user's home. Setup treats every field as untrusted, as it would the
// manifests themselves.
type Report struct {
	// Device is the device file the user's catalog matches this machine
	// to, "" when none does.
	Device string `json:"device"`
	// Plugins are those the matched file names that are installed.
	Plugins  []ReportPlugin `json:"plugins"`
	Problems []string       `json:"problems,omitempty"`
}

// ReportPlugin is one plugin a Report names.
type ReportPlugin struct {
	ID       string     `json:"id"`
	Packaged bool       `json:"packaged"`
	Perms    []PermSpec `json:"perms,omitempty"`
}

// MakeReport builds the report from a catalog loaded with the user's
// plugins and device files: the device file this machine matches (or
// machine, the one setup was told to use), and the installed plugins it
// names.
func MakeReport(cat device.Catalog, installed []Manifest, problems []error, machine string) Report {
	var r Report
	for _, p := range problems {
		r.Problems = append(r.Problems, p.Error())
	}
	var c device.Config
	var err error
	if machine != "" {
		c, err = cat.ByID(machine)
	} else {
		c, err = cat.Match()
	}
	if err != nil {
		r.Problems = append(r.Problems, err.Error())
		return r
	}
	r.Device = c.Device.ID
	for _, id := range slices.Sorted(maps.Keys(c.PluginClasses())) {
		i := slices.IndexFunc(installed, func(m Manifest) bool { return m.ID == id })
		if i < 0 {
			continue
		}
		r.Plugins = append(r.Plugins, ReportPlugin{ID: id, Packaged: installed[i].Packaged, Perms: installed[i].Perms})
	}
	return r
}
