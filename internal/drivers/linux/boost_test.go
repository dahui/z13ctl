package linux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBoost builds a cpufreq directory with the global switch at global and
// one policy per value in policies, and points the driver at it.
func fakeBoost(t *testing.T, global string, policies ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "cpufreq")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "boost"), global)
	for i, v := range policies {
		p := filepath.Join(dir, "policy"+string(rune('0'+i)))
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(p, "boost"), v)
	}
	orig := sysCPUBoostPath
	sysCPUBoostPath = filepath.Join(dir, "boost")
	t.Cleanup(func() { sysCPUBoostPath = orig })
	return dir
}

func write(t *testing.T, path, v string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(v+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// TestBoostWritesEveryPolicyNotTheGlobalSwitch: a global 0 makes the kernel
// refuse power-profiles-daemon's per-policy writes, and with them every
// profile change, so where the policies have their own files those are
// written and the global switch is left on.
func TestBoostWritesEveryPolicyNotTheGlobalSwitch(t *testing.T) {
	dir := fakeBoost(t, "1", "1", "1")
	if err := setCPUBoost(false); err != nil {
		t.Fatal(err)
	}
	if g, p0, p1 := read(t, dir+"/boost"), read(t, dir+"/policy0/boost"), read(t, dir+"/policy1/boost"); g != "1" || p0 != "0" || p1 != "0" {
		t.Errorf("global %s, policies %s %s; want the global on and both policies off", g, p0, p1)
	}
	if on, err := ReadCPUBoost(); err != nil || on {
		t.Errorf("ReadCPUBoost = %v, %v; want off", on, err)
	}
}

// TestBoostLiftsAGlobalZeroFirst: an earlier voltaire left the global switch
// at 0; it goes back to 1 so the policies accept writes again.
func TestBoostLiftsAGlobalZeroFirst(t *testing.T) {
	dir := fakeBoost(t, "0", "0", "0")
	if err := setCPUBoost(false); err != nil {
		t.Fatal(err)
	}
	if g := read(t, dir+"/boost"); g != "1" {
		t.Errorf("global left at %s", g)
	}
	if err := setCPUBoost(true); err != nil {
		t.Fatal(err)
	}
	if on, err := ReadCPUBoost(); err != nil || !on {
		t.Errorf("ReadCPUBoost = %v, %v; want on", on, err)
	}
}

// TestBoostPoliciesThatDisagreeAreUnknown: no single answer, so none.
func TestBoostPoliciesThatDisagreeAreUnknown(t *testing.T) {
	fakeBoost(t, "1", "1", "0")
	if _, err := ReadCPUBoost(); err == nil {
		t.Error("disagreeing policies read as one value")
	}
}

// TestBoostFallsBackToTheGlobalSwitch: with no per-policy files, or ones this
// process may not write yet (setup has not granted them), the global switch.
func TestBoostFallsBackToTheGlobalSwitch(t *testing.T) {
	dir := fakeBoost(t, "1")
	if err := setCPUBoost(false); err != nil {
		t.Fatal(err)
	}
	if g := read(t, dir+"/boost"); g != "0" {
		t.Errorf("no policy files: global %s, want 0", g)
	}

	dir = fakeBoost(t, "1", "1", "1")
	for _, p := range []string{"policy0", "policy1"} {
		if err := os.Chmod(filepath.Join(dir, p, "boost"), 0o444); err != nil {
			t.Fatal(err)
		}
	}
	if os.Geteuid() == 0 {
		t.Skip("root writes a 0444 file")
	}
	// The kernel's policies follow a global 0 and read 0; this fake's do
	// not, so the readback disagrees here. Only the write matters.
	_ = setCPUBoost(false)
	if g := read(t, dir+"/boost"); g != "0" {
		t.Errorf("unwritable policy files: global %s, want the fallback write", g)
	}
}

// TestBoostPutsBackWhatItWroteOnAFailure: policies never end up disagreeing
// because one write failed.
func TestBoostPutsBackWhatItWroteOnAFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes a 0444 file")
	}
	dir := fakeBoost(t, "1", "1", "1")
	if err := os.Chmod(filepath.Join(dir, "policy1", "boost"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := setCPUBoost(false); err == nil {
		t.Fatal("a failed policy write reported success")
	}
	if p0 := read(t, dir+"/policy0/boost"); p0 != "1" {
		t.Errorf("policy0 left at %s after policy1 failed", p0)
	}
}

// TestPlanCPUBoostFollowsTheWrite: the dry run's plan takes the branch the
// write would, and writes nothing.
func TestPlanCPUBoostFollowsTheWrite(t *testing.T) {
	dir := fakeBoost(t, "0", "1", "1")
	plan := strings.Join(PlanCPUBoost(false), "\n")
	if !strings.Contains(plan, "write 1 to "+dir+"/boost first") || !strings.Contains(plan, "policy*/boost (2 policies)") {
		t.Errorf("plan with a global 0 and two policies:\n%s", plan)
	}
	if g, p0 := read(t, dir+"/boost"), read(t, dir+"/policy0/boost"); g != "0" || p0 != "1" {
		t.Errorf("the plan wrote: global %s, policy0 %s", g, p0)
	}

	dir = fakeBoost(t, "1")
	if plan := PlanCPUBoost(true); len(plan) != 1 || !strings.Contains(plan[0], "write 1 to "+dir+"/boost (this machine has no per-policy") {
		t.Errorf("plan with no policies: %q", plan)
	}
}
