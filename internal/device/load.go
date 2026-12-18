package device

// load.go — the device files a caller matches against: the embedded ones,
// then any shipped outside the binary by plugins. Embedded files always win:
// an extra file can describe a machine voltaire does not know, never replace
// or shadow one it does.

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Extra is a device file shipped outside the binary, by a plugin.
type Extra struct {
	Path     string
	Plugin   string // the plugin that ships it
	Packaged bool   // under the packaged plugin directory, not the user's
}

// PluginInfo is what loading needs to know about one installed plugin: the
// classes its manifest says it serves.
type PluginInfo struct {
	ID      string
	Classes []string
}

// Sources is everything Load reads beyond the embedded files.
type Sources struct {
	Extras []Extra
	// Plugins is every installed plugin. A file naming one of these for a
	// class it does not serve is refused; a file naming a plugin not listed
	// loads, and the capability is unavailable until the plugin is there.
	Plugins []PluginInfo
}

// Catalog is the device files to match a machine against, in match order:
// embedded, then packaged extras, then user extras (each in the order
// given). Problems lists every extra file that was refused, and why.
type Catalog struct {
	Configs  []Config
	Problems []error
}

// Load builds the catalog: the embedded files, then each acceptable extra.
// An extra is refused, and reported in Problems, when it does not parse or
// validate, uses keyboard_node (which only a file reviewed into the binary
// may), takes an id already in the catalog, or gives an installed plugin a
// class it does not serve. err is a build defect in the embedded files only.
func Load(src Sources) (Catalog, error) {
	embedded, err := Configs()
	if err != nil {
		return Catalog{}, err
	}
	cat := Catalog{Configs: slices.Clone(embedded)}
	extras := slices.Clone(src.Extras)
	slices.SortStableFunc(extras, func(a, b Extra) int {
		switch {
		case a.Packaged == b.Packaged:
			return 0
		case a.Packaged:
			return -1
		}
		return 1
	})
	for _, x := range extras {
		c, err := loadExtra(x, src.Plugins, cat.Configs)
		if err != nil {
			cat.Problems = append(cat.Problems, fmt.Errorf("device file %s (plugin %s): %w", x.Path, x.Plugin, err))
			continue
		}
		cat.Configs = append(cat.Configs, c)
	}
	return cat, nil
}

// loadExtra reads and checks one extra file against the catalog so far.
func loadExtra(x Extra, plugins []PluginInfo, have []Config) (Config, error) {
	raw, err := os.ReadFile(x.Path)
	if err != nil {
		return Config{}, err
	}
	c, err := ParseConfig(raw)
	if err != nil {
		return Config{}, err
	}
	var errs []error
	for _, b := range c.Buttons {
		if b.KeyboardNode != "" {
			errs = append(errs, fmt.Errorf("button %q: keyboard_node is allowed only in a device file built into voltaire", b.ID))
		}
	}
	for _, o := range have {
		if o.Device.ID == c.Device.ID {
			errs = append(errs, fmt.Errorf("id %q is already taken by %s", c.Device.ID, o.Source()))
			break
		}
	}
	for id, classes := range c.PluginClasses() {
		i := slices.IndexFunc(plugins, func(p PluginInfo) bool { return p.ID == id })
		if i < 0 {
			continue
		}
		for _, class := range classes {
			if !slices.Contains(plugins[i].Classes, class) {
				errs = append(errs, fmt.Errorf("gives plugin %s %s, which its manifest does not list", id, class))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	c.source = x.Path
	return c, nil
}

// Source is where the config came from: "embedded", or the extra file's path.
func (c Config) Source() string {
	if c.source == "" {
		return "embedded"
	}
	return c.source
}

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
