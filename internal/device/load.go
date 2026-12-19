package device

// load.go — the device files a caller matches against: the embedded ones,
// then the files plugins ship, then the user's own. A later file may add a
// machine, replace a file with the same id whole, or change one with an
// overlay ([device] extends), which is how a user adjusts a machine voltaire
// already supports without forking it. The kernel's own bounds still gate
// what any file says (the drivers read them), and the daemon logs every
// override at start.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Extra is a device file shipped outside the binary: by a plugin, or put in
// the user's device directory (Plugin "").
type Extra struct {
	Path     string
	Plugin   string // the plugin that ships it; "" for the user's device directory
	Packaged bool   // under the packaged plugin directory, not the user's
}

// rank is an extra's place in precedence: packaged plugins, then the user's
// plugins, then the user's own device files.
func (x Extra) rank() int {
	switch {
	case x.Plugin == "":
		return 2
	case x.Packaged:
		return 0
	}
	return 1
}

func (x Extra) String() string {
	if x.Plugin == "" {
		return "device file " + x.Path
	}
	return fmt.Sprintf("device file %s (plugin %s)", x.Path, x.Plugin)
}

// UserFiles lists the device files in dir (*.toml, sorted) as extras, for
// the user's device directory; a missing dir is none.
func UserFiles(dir string) ([]Extra, error) {
	if dir == "" {
		return nil, nil
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil {
		return nil, err
	}
	slices.Sort(files)
	out := make([]Extra, 0, len(files))
	for _, f := range files {
		out = append(out, Extra{Path: f})
	}
	return out, nil
}

// UserDir is the user's device directory: voltaire/devices under the user's
// config directory ($XDG_CONFIG_HOME, else ~/.config); "" when there is no
// home directory.
func UserDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "voltaire", "devices")
}

// PluginInfo is what loading needs to know about one installed plugin: the
// classes its manifest says it serves.
type PluginInfo struct {
	ID      string
	Classes []string
}

// Sources is everything Load reads beyond the embedded files.
type Sources struct {
	// Extras are the files to layer over the embedded ones. Load applies
	// them by rank (packaged plugins, user plugins, the user's device
	// directory) and, within a rank, whole files before overlays, each in
	// the order given.
	Extras []Extra
	// Plugins is every installed plugin. A file naming one of these for a
	// class it does not serve is refused; a file naming a plugin not listed
	// loads, and the capability is unavailable until the plugin is there.
	Plugins []PluginInfo
}

// Catalog is the device files to match a machine against, in match order:
// embedded, then each new machine an extra adds, in the order applied. A
// replaced or overlaid file keeps its place. Problems lists every extra
// file that was refused, and why.
type Catalog struct {
	Configs  []Config
	Problems []error
}

// Load builds the catalog: the embedded files, then each acceptable extra.
// An extra is refused, and reported in Problems, when it does not parse or
// validate (an overlay: once merged), extends an id no file has, uses
// keyboard_node (which only a file reviewed into the binary may), or gives
// an installed plugin a class it does not serve. err is a build defect in
// the embedded files only.
func Load(src Sources) (Catalog, error) {
	embedded, err := Configs()
	if err != nil {
		return Catalog{}, err
	}
	l := loader{plugins: src.Plugins}
	for i, c := range embedded {
		m, err := decodeTable(configsRaw[i])
		if err != nil {
			return Catalog{}, fmt.Errorf("%s: %w", c.Device.ID, err)
		}
		l.entries = append(l.entries, entry{cfg: c, raw: m, orig: m})
	}

	var files []extraFile
	var problems []error
	for _, x := range src.Extras {
		f, err := readExtra(x)
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", x, err))
			continue
		}
		files = append(files, f)
	}
	slices.SortStableFunc(files, func(a, b extraFile) int {
		if d := a.x.rank() - b.x.rank(); d != 0 {
			return d
		}
		return boolInt(a.overlay) - boolInt(b.overlay)
	})
	for _, f := range files {
		if err := l.apply(f); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", f.x, err))
		}
	}

	cat := Catalog{Problems: problems}
	for _, e := range l.entries {
		cat.Configs = append(cat.Configs, e.cfg)
	}
	return cat, nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// extraFile is one extra, read and decoded.
type extraFile struct {
	x       Extra
	raw     []byte
	table   map[string]any
	overlay bool
	base    string // the id an overlay extends
}

func readExtra(x Extra) (extraFile, error) {
	raw, err := os.ReadFile(x.Path)
	if err != nil {
		return extraFile{}, err
	}
	m, err := decodeTable(raw)
	if err != nil {
		return extraFile{}, err
	}
	base, overlay, err := overlayBase(m)
	if err != nil {
		return extraFile{}, err
	}
	return extraFile{x: x, raw: raw, table: m, overlay: overlay, base: base}, nil
}

// loader is the catalog being built.
type loader struct {
	plugins []PluginInfo
	entries []entry
}

// entry is one device file in the catalog: its config, the table it was
// decoded from (merged, for an overlaid file), and the table before any
// override, which Changed is measured against.
type entry struct {
	cfg       Config
	raw, orig map[string]any
}

func (l *loader) index(id string) int {
	return slices.IndexFunc(l.entries, func(e entry) bool { return e.cfg.Device.ID == id })
}

// apply checks one extra and lays it into the catalog: an overlay merged
// onto its base, a file with a known id in place of it, any other file
// appended.
func (l *loader) apply(f extraFile) error {
	if ids := namesKeyboardNode(f.table); len(ids) > 0 {
		return fmt.Errorf("buttons %s: keyboard_node is allowed only in a device file built into voltaire",
			strings.Join(ids, ", "))
	}
	var (
		c     Config
		table map[string]any
		err   error
		at    int
	)
	if f.overlay {
		if at = l.index(f.base); at < 0 {
			return fmt.Errorf("extends %q, which no device file has", f.base)
		}
		table = mergeTables(cloneTable(l.entries[at].raw), stripExtends(f.table))
		c, err = parseTable(table)
	} else {
		table = f.table
		c, err = ParseConfig(f.raw)
		at = l.index(c.Device.ID)
	}
	if err != nil {
		return err
	}
	if err := l.checkPlugins(c); err != nil {
		return err
	}

	e := entry{cfg: c, raw: table, orig: table}
	e.cfg.source = f.x.Path
	if at >= 0 {
		old := l.entries[at]
		e.orig = old.orig
		e.cfg.overrides = []string{f.x.Path} // a replacement undoes every earlier one
		if f.overlay {
			e.cfg.source = old.cfg.source
			e.cfg.overrides = append(slices.Clone(old.cfg.overrides), f.x.Path)
		}
		e.cfg.changed = changedKeys(e.orig, e.raw)
		l.entries[at] = e
		return nil
	}
	l.entries = append(l.entries, e)
	return nil
}

// checkPlugins refuses a file that gives an installed plugin a class its
// manifest does not list.
func (l *loader) checkPlugins(c Config) error {
	var errs []error
	for id, classes := range c.PluginClasses() {
		i := slices.IndexFunc(l.plugins, func(p PluginInfo) bool { return p.ID == id })
		if i < 0 {
			continue
		}
		for _, class := range classes {
			if !slices.Contains(l.plugins[i].Classes, class) {
				errs = append(errs, fmt.Errorf("gives plugin %s %s, which its manifest does not list", id, class))
			}
		}
	}
	return errors.Join(errs...)
}

// Source is where the config came from: "embedded", or the file's path. An
// overlay leaves its base's source; a replacement is its own.
func (c Config) Source() string {
	if c.source == "" {
		return "embedded"
	}
	return c.source
}

// Overrides lists the files that changed a device file the catalog already
// had (replacements and overlays), in the order applied; nil when none did.
func (c Config) Overrides() []string { return slices.Clone(c.overrides) }

// Changed lists the dotted keys ("power.tdp_max") whose value the overrides
// changed from the file they started from, sorted; nil when none did.
func (c Config) Changed() []string { return slices.Clone(c.changed) }

// ByID returns the config with the given id; the error lists the ids there
// are.
func (cat Catalog) ByID(id string) (Config, error) {
	ids := make([]string, 0, len(cat.Configs))
	for _, c := range cat.Configs {
		if c.Device.ID == id {
			return c, nil
		}
		ids = append(ids, c.Device.ID)
	}
	return Config{}, fmt.Errorf("device: no device file %q (there are: %s)", id, strings.Join(ids, ", "))
}

// Match identifies this machine against the catalog in order, returning
// ErrUnknownDevice (wrapped with the DMI strings) when nothing matches.
func (cat Catalog) Match() (Config, error) {
	vendor, product, err := readDMI()
	if err != nil {
		return Config{}, fmt.Errorf("reading DMI identity: %w", err)
	}
	for _, c := range cat.Configs {
		if c.matches(vendor, product) {
			return c, nil
		}
	}
	return Config{}, fmt.Errorf("%w (vendor %q, product %q)", ErrUnknownDevice, vendor, product)
}

// MatchOrFallback returns this machine's config, or FallbackID's when
// nothing matches; unmatched is then the match error. err is a build defect
// only.
func (cat Catalog) MatchOrFallback() (c Config, unmatched, err error) {
	c, unmatched = cat.Match()
	if unmatched == nil {
		return c, nil, nil
	}
	if !errors.Is(unmatched, ErrUnknownDevice) {
		return Config{}, nil, unmatched
	}
	c, err = cat.ByID(FallbackID)
	return c, unmatched, err
}
