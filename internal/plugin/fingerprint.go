package plugin

// fingerprint.go — what the daemon watches to know its device data or plugins
// changed on disk: the files a load reads, by name, size, mode and time.

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Fingerprint identifies the files Catalog would read for packaged, user and
// devices: each plugin directory's manifest, its device files and its
// program, and the user's device files. Two equal fingerprints mean nothing a
// load reads has changed. Anything else in a plugin's directory (a log, a
// cache) is not part of it, so a plugin writing its own files does not look
// like a change. A directory that is not there adds nothing.
func Fingerprint(packaged, user, devices string) string {
	var lines []string
	add := func(path string) {
		fi, err := os.Stat(path)
		if err != nil {
			return
		}
		lines = append(lines, fmt.Sprintf("%s|%d|%o|%d", path, fi.Size(), fi.Mode(), fi.ModTime().UnixNano()))
	}
	globAdd := func(pattern string) {
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			add(f)
		}
	}
	for _, root := range []string{packaged, user} {
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dir := filepath.Join(root, e.Name())
			if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
				continue
			}
			add(filepath.Join(dir, ManifestFile))
			globAdd(filepath.Join(dir, DevicesDir, "*.toml"))
			if m, err := Load(dir, root == packaged); err == nil {
				prog, _ := m.Command()
				add(prog)
			}
		}
	}
	if devices != "" {
		globAdd(filepath.Join(devices, "*.toml"))
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}
