package plugin

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestFingerprintSeesWhatALoadReads: each file a load reads changes the
// fingerprint when it is edited, added or removed; a file a plugin keeps in
// its own directory does not.
func TestFingerprintSeesWhatALoadReads(t *testing.T) {
	user, devices := t.TempDir(), t.TempDir()
	dir := writePlugin(t, user, "fakehw", goodManifest)
	if err := os.MkdirAll(filepath.Join(dir, DevicesDir), 0o755); err != nil {
		t.Fatal(err)
	}
	fp := func() string { return Fingerprint("", user, devices) }
	later := time.Now().Add(time.Hour)
	touch := func(path string) {
		t.Helper()
		later = later.Add(time.Second)
		if err := os.Chtimes(path, later, later); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		touch(path)
	}

	base := fp()
	if base == "" || base != fp() {
		t.Fatalf("the fingerprint is empty or unstable: %q", base)
	}
	steps := []struct {
		name   string
		do     func()
		change bool
	}{
		{"a log in the plugin's directory", func() { write(filepath.Join(dir, "plugin.log"), "x") }, false},
		{"a file beside the devices", func() { write(filepath.Join(dir, DevicesDir, "notes.txt"), "x") }, false},
		{"a non-toml file in the user's devices", func() { write(filepath.Join(devices, "README"), "x") }, false},
		{"the manifest edited", func() { touch(filepath.Join(dir, ManifestFile)) }, true},
		{"the program rebuilt", func() { touch(filepath.Join(dir, "bin", "fakehw")) }, true},
		{"a device file added to the plugin", func() { write(filepath.Join(dir, DevicesDir, "m.toml"), "x") }, true},
		{"a user device file added", func() { write(filepath.Join(devices, "o.toml"), "x") }, true},
		{"a user device file edited", func() { write(filepath.Join(devices, "o.toml"), "xy") }, true},
		{"a user device file removed", func() { _ = os.Remove(filepath.Join(devices, "o.toml")) }, true},
		{"the plugin removed", func() { _ = os.RemoveAll(dir) }, true},
	}
	for _, s := range steps {
		before := fp()
		s.do()
		if changed := fp() != before; changed != s.change {
			t.Errorf("%s: changed %v, want %v", s.name, changed, s.change)
		}
	}
}

// TestFingerprintOfNothing: no directories, or missing ones, fingerprint
// alike, so a daemon with neither sees no change until one appears.
func TestFingerprintOfNothing(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	if a, b := Fingerprint("", "", ""), Fingerprint(missing, missing, missing); a != "" || b != "" {
		t.Errorf("fingerprints of nothing: %q and %q", a, b)
	}
}
