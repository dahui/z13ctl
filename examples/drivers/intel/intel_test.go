package intel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newFakeSysfs builds an intel_pstate directory with no_turbo set to
// noTurbo, points sysPstateDir at it, and restores it on cleanup.
func newFakeSysfs(t *testing.T, noTurbo string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "intel_pstate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, NoTurboAttr), []byte(noTurbo+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := sysPstateDir
	sysPstateDir = dir
	t.Cleanup(func() { sysPstateDir = orig })
	return dir
}

func TestBoostIsTheInverseOfNoTurbo(t *testing.T) {
	dir := newFakeSysfs(t, "0")
	b := NewBoost()
	if on, err := b.Get(); err != nil || !on {
		t.Fatalf("Get = %v, %v; want on", on, err)
	}
	if err := b.Set(false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, NoTurboAttr))
	if strings.TrimSpace(string(raw)) != "1" {
		t.Errorf("no_turbo = %q after Set(false), want 1", raw)
	}
}

func TestWithoutIntelPstate(t *testing.T) {
	if Available() {
		t.Fatal("Available with no intel_pstate directory")
	}
	if _, err := NewBoost().Get(); err == nil {
		t.Error("Get succeeded with no intel_pstate directory")
	}
}
