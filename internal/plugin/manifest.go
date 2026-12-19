// Package plugin reads what is installed as a voltaire plugin: each plugin's
// manifest (plugin.toml), where plugins are found, whether a packaged one can
// be trusted by setup running as root, and the permissions a packaged one
// asks for. It starts nothing: internal/plughost runs plugins, and the
// protocol they speak is api/plugin's.
//
// A plugin is a directory named for its id, holding plugin.toml, the program
// the manifest's exec names (or a path to it elsewhere), and optionally
// device files under devices/. Packaged plugins live under PackagedDir and
// are the only ones whose [[perms]] setup grants; user plugins live under the
// user's config directory, run as the user like the daemon, and replace a
// packaged plugin with the same id.
package plugin

// manifest.go — plugin.toml: its keys, and what each must hold.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/device"
)

// ManifestFile is the manifest's name inside a plugin's directory.
const ManifestFile = "plugin.toml"

// DevicesDir is the directory inside a plugin's directory holding the device
// files it ships (*.toml).
const DevicesDir = "devices"

// Manifest is one plugin's plugin.toml, plus where it was found.
type Manifest struct {
	// ID names the plugin everywhere: the directory, device files'
	// "plugin:<id>" methods, its feature ids ("<id>.<name>"), the log.
	ID      string `toml:"id"`
	Name    string `toml:"name"`    // for display
	Version string `toml:"version"` // the plugin's own version, for display and logs
	// Protocol is the api/plugin protocol version the plugin speaks.
	Protocol int `toml:"protocol"`
	// Exec is the program and its arguments. A relative program is inside
	// the plugin's directory.
	Exec []string `toml:"exec"`
	// Classes is every class the plugin can serve (api/plugin's Class*). A
	// device file may give the plugin only these.
	Classes []string `toml:"classes"`
	// Perms is what the plugin asks setup to grant: a packaged plugin's when
	// the device file in use names it, and a user's plugin's only when the
	// administrator opted in (setup --user-plugins).
	Perms []PermSpec `toml:"perms"`

	// Dir is the plugin's directory, and Packaged whether it is under the
	// packaged directory. Set by Load.
	Dir      string `toml:"-"`
	Packaged bool   `toml:"-"`
}

var (
	versionRe = regexp.MustCompile(`^[A-Za-z0-9.+_-]{1,32}$`)
	// textRe is display text: printable ASCII, no control characters.
	textRe = regexp.MustCompile(`^[\x20-\x7e]{1,80}$`)
)

// ValidID reports whether id is a well-formed plugin id: a directory name,
// a method suffix and a feature id prefix, so no dot, slash or upper case.
// The rule is the device files' (device.ValidPluginID), so a manifest and a
// method naming it always agree.
func ValidID(id string) bool { return device.ValidPluginID(id) }

// servable is every class protocol 1 lets a plugin serve.
var servable = []string{
	apiplugin.ClassFans, apiplugin.ClassPower, apiplugin.ClassProfiles, apiplugin.ClassLighting,
	apiplugin.ClassToggles, apiplugin.ClassBattery, apiplugin.ClassRumble, apiplugin.ClassTelemetry,
	apiplugin.ClassButtons,
}

// Load reads and checks the manifest in dir. The id must be the directory's
// name. packaged says dir is under the packaged directory.
func Load(dir string, packaged bool) (Manifest, error) {
	// Absolute first: "voltaire plugins check ." names the directory ".",
	// whose base is not the plugin's id, and the trust check and exec paths
	// want the real path anyway.
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	raw, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return Manifest{}, err
	}
	m, err := Parse(raw)
	if err != nil {
		return Manifest{}, fmt.Errorf("%s: %w", filepath.Join(dir, ManifestFile), err)
	}
	if base := filepath.Base(dir); m.ID != base {
		return Manifest{}, fmt.Errorf("%s: id %q is not its directory's name %q", filepath.Join(dir, ManifestFile), m.ID, base)
	}
	m.Dir, m.Packaged = dir, packaged
	return m, nil
}

// Parse decodes and checks a manifest. A key the format does not define is
// an error, as in a device file: a misspelt key would otherwise read as
// absent.
func Parse(raw []byte) (Manifest, error) {
	var m Manifest
	md, err := toml.Decode(string(raw), &m)
	if err != nil {
		return Manifest{}, err
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, k := range undecoded {
			keys[i] = k.String()
		}
		return Manifest{}, fmt.Errorf("unknown keys: %s", strings.Join(keys, ", "))
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Validate reports every field of m that is missing or malformed.
func (m Manifest) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if !ValidID(m.ID) {
		bad("id %q: lower-case letters, digits and dashes, at most 32", m.ID)
	}
	if !textRe.MatchString(m.Name) {
		bad("name %q: 1 to 80 printable characters", m.Name)
	}
	if !versionRe.MatchString(m.Version) {
		bad("version %q", m.Version)
	}
	if m.Protocol != apiplugin.Protocol {
		bad("protocol %d: this voltaire speaks %d", m.Protocol, apiplugin.Protocol)
	}
	switch {
	case len(m.Exec) == 0 || m.Exec[0] == "":
		bad("exec: no program")
	case filepath.IsAbs(m.Exec[0]):
		if filepath.Clean(m.Exec[0]) != m.Exec[0] {
			bad("exec %q: not a clean path", m.Exec[0])
		}
	case !filepath.IsLocal(m.Exec[0]):
		bad("exec %q: a relative program must be inside the plugin's directory", m.Exec[0])
	}
	if len(m.Classes) == 0 {
		bad("classes: none")
	}
	for i, c := range m.Classes {
		if !slices.Contains(servable, c) {
			bad("classes: %q is not one a plugin may serve (%s)", c, strings.Join(servable, ", "))
		}
		if slices.Contains(m.Classes[:i], c) {
			bad("classes: %q twice", c)
		}
	}
	for i, p := range m.Perms {
		if err := p.Validate(); err != nil {
			bad("perms[%d]: %w", i, err)
		}
	}
	return errors.Join(errs...)
}

// Serves reports whether the manifest lists class.
func (m Manifest) Serves(class string) bool { return slices.Contains(m.Classes, class) }

// Command is the program to run and its arguments.
func (m Manifest) Command() (prog string, args []string) {
	prog = m.Exec[0]
	if !filepath.IsAbs(prog) {
		prog = filepath.Join(m.Dir, prog)
	}
	return prog, slices.Clone(m.Exec[1:])
}

// DeviceFiles lists the device files the plugin ships, in name order; none
// when it has no devices directory.
func (m Manifest) DeviceFiles() ([]string, error) {
	files, err := filepath.Glob(filepath.Join(m.Dir, DevicesDir, "*.toml"))
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	return files, nil
}
