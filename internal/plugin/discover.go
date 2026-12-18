package plugin

// discover.go — where plugins are installed, and which one of a pair with the
// same id is used.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
