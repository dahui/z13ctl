package daemon

// fakehw_test.go — the example plugin (examples/plugins/fakehw), built and
// run under the real plugin host, wired into a daemon whose other drivers
// are the in-memory fakes: what a profile carries reaches the plugin's
// "hardware" (files), is put back after something else changes it, and is
// handed back on a firmware profile; and a fan plugin killed under a high
// sustained limit brings the limit down.

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/plughost"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/safety"
)

// buildFakehw builds the example into an installed plugin directory.
func buildFakehw(t *testing.T) plugin.Manifest {
	t.Helper()
	if testing.Short() {
		t.Skip("builds a plugin")
	}
	src := filepath.Join("..", "..", "examples", "plugins", "fakehw")
	dir := filepath.Join(t.TempDir(), "fakehw")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(src, "plugin.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if werr := os.WriteFile(filepath.Join(dir, "plugin.toml"), raw, 0o644); werr != nil {
		t.Fatal(werr)
	}
	cmd := exec.Command("go", "build", "-o", filepath.Join(dir, "bin", "fakehw"), "./"+filepath.ToSlash(src))
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, berr := cmd.CombinedOutput(); berr != nil {
		t.Fatalf("building fakehw: %v\n%s", berr, out)
	}
	m, err := plugin.Load(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// fakehwDaemon is fakeDaemon with its fans and a feature plugin's toggles
// served by fakehw over files in the returned root.
func fakehwDaemon(t *testing.T) (*Daemon, *memPower, *plughost.Host, string) {
	t.Helper()
	m := buildFakehw(t)
	root := t.TempDir()
	d, log := fakeDaemon(t)

	cfg, err := device.ConfigByID(device.FallbackID)
	if err != nil {
		t.Fatal(err)
	}
	fans := *cfg.Fans
	fans.Method, fans.Params = "plugin:fakehw", map[string]any{"root": root}
	tg := *cfg.Toggles
	tg.Plugins = []string{"fakehw"}
	cfg.Fans, cfg.Toggles = &fans, &tg

	h := plughost.New(cfg, []plugin.Manifest{m}, d.pluginOptions())
	h.Start()
	t.Cleanup(h.Stop)
	pfans, err := h.Fans("fakehw", fans)
	if err != nil {
		t.Fatal(err)
	}
	features, err := h.Features("fakehw")
	if err != nil {
		t.Fatal(err)
	}
	power := &memPower{log: log, env: d.hw.Power.Envelope(), state: d.hw.Power.Envelope().StockProfilePPT["balanced"]}
	d.hw.Fans, d.hw.Power = pfans, safety.NewEngine(pfans, power)
	d.hw.Toggles = device.MergeToggles(d.hw.Toggles, features)
	d.state.Profile = "balanced"
	return d, power, h, root
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func TestFakehwCarriedControls(t *testing.T) {
	d, _, _, root := fakehwDaemon(t)
	epp := filepath.Join(root, "epp")

	ids := map[string]bool{}
	for _, s := range d.hw.Toggles.List() {
		ids[s.ID] = s.Tunable
	}
	if !ids["fakehw.epp"] || !ids["fakehw.min_freq"] || ids["fakehw.glow"] {
		t.Fatalf("toggles %v", ids)
	}

	ok(t, d, request{Cmd: api.CmdFeature, ID: "fakehw.epp", Set: "3"})
	if got := readFile(t, epp); got != "3" || d.state.Profile != api.DefaultCustomProfile {
		t.Fatalf("epp %q on profile %q", got, d.state.Profile)
	}
	if got := readFile(t, filepath.Join(root, ".captured-epp")); got != "1" {
		t.Errorf("the plugin captured %q, want the system's 1", got)
	}

	// Something else (power-profiles-daemon) changes it; the watcher puts
	// it back.
	if err := os.WriteFile(epp, []byte("0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d.reassertFeatures()
	if got := readFile(t, epp); got != "3" {
		t.Errorf("epp %q after reconcile, want 3", got)
	}

	// A firmware profile hands it back: the plugin restores what it found.
	ok(t, d, request{Cmd: api.CmdProfile, Set: "quiet"})
	if got := readFile(t, epp); got != "1" {
		t.Errorf("epp %q after the firmware profile, want the system's 1 back", got)
	}
	if len(d.featuresApplied) != 0 {
		t.Errorf("still applied: %v", maps.Keys(d.featuresApplied))
	}
}

func TestFakehwKilledUnderAHighLimit(t *testing.T) {
	d, power, h, _ := fakehwDaemon(t)
	safe := d.env().TDPMaxSafe
	d.hwMu.Lock()
	power.state = api.TDPState{PL1SPL: safe + 10, PL2SPPT: safe + 10, FPPT: safe + 10}
	d.hwMu.Unlock()

	var pid int
	for _, s := range h.Status() {
		if s.ID == "fakehw" {
			pid = s.PID
		}
	}
	if pid == 0 {
		t.Fatalf("no running fakehw: %+v", h.Status())
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.hwMu.Lock()
		pl1 := power.state.PL1SPL
		d.hwMu.Unlock()
		if pl1 <= safe {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("PL1 still %s after the fan plugin was killed, want at or below the safe %d",
		strconv.Itoa(power.state.PL1SPL), safe)
}
