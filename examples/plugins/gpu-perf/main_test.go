package main

// main_test.go — the release rule the developer guide builds this plugin
// around, on a fake attribute: put back what was there before the first
// write, and only while the value is still the plugin's.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fakeGPU(t *testing.T, level string) *gpu {
	t.Helper()
	dir := t.TempDir()
	g := &gpu{attr: filepath.Join(dir, "power_dpm_force_performance_level"), state: filepath.Join(dir, "state")}
	if err := os.WriteFile(g.attr, []byte(level+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(g.state, 0o700); err != nil {
		t.Fatal(err)
	}
	return g
}

func level(t *testing.T, g *gpu) string {
	t.Helper()
	b, err := os.ReadFile(g.attr)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestReleaseRestoresWhatWasThere(t *testing.T) {
	g := fakeGPU(t, "auto")
	if err := g.Set("level", 2); err != nil {
		t.Fatal(err)
	}
	if err := g.Set("level", 1); err != nil { // a second set must not re-capture
		t.Fatal(err)
	}
	if v, err := g.Get("level"); err != nil || v != 1 {
		t.Errorf("Get = %d, %v; want 1 (low)", v, err)
	}
	if err := g.Release("level"); err != nil {
		t.Fatal(err)
	}
	if got := level(t, g); got != "auto" {
		t.Errorf("after release the level is %q, want the captured auto", got)
	}
}

func TestReleaseLeavesAValueSomeoneElseSet(t *testing.T) {
	g := fakeGPU(t, "auto")
	if err := g.Set("level", 2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(g.attr, []byte("low"), 0o644); err != nil { // another owner took it back
		t.Fatal(err)
	}
	if err := g.Release("level"); err != nil {
		t.Fatal(err)
	}
	if got := level(t, g); got != "low" {
		t.Errorf("release overwrote another owner's %q with %q", "low", got)
	}
	// Nothing captured any more: a second release does nothing.
	if err := g.Release("level"); err != nil {
		t.Errorf("a release with nothing captured: %v", err)
	}
}

func TestUnknownIDsAndValues(t *testing.T) {
	g := fakeGPU(t, "auto")
	if err := g.Set("level", len(levels)); err == nil {
		t.Error("a value past the choices was accepted")
	}
	if _, err := g.Get("other"); err == nil {
		t.Error("an unknown id was answered")
	}
}
