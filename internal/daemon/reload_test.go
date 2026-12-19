package daemon

// reload_test.go — the reload: when the watch takes a change up, what a
// request refuses, which plugin values it hands back, and (in a child
// process, since it replaces the process) that the re-exec keeps the PID and
// the socket, with a connection made across it answered by the new image.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

func TestChangeToTakeUp(t *testing.T) {
	str := func(s string) *string { return &s }
	for _, c := range []struct {
		name             string
		fp, last, loaded string
		refused          *string
		want             bool
	}{
		{"nothing changed", "a", "a", "a", nil, false},
		{"changed and settled", "b", "b", "a", nil, true},
		{"changed, still being written", "b", "c", "a", nil, false},
		{"the change a reload refused", "b", "b", "a", str("b"), false},
		{"edited again after a refusal", "c", "c", "a", str("b"), true},
		{"put back as it was", "a", "a", "a", str("b"), false},
		// Found on the Z13: with the plugin and the overlay both removed
		// the fingerprint is "", which the zero refusal matched.
		{"every file removed", "", "", "a", nil, true},
		{"every file removed, refused", "", "", "a", str(""), false},
	} {
		if got := changeToTakeUp(c.fp, c.last, c.loaded, c.refused); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDepartingFeatures(t *testing.T) {
	applied := map[string]bool{"amd-pstate.epp": true, "amd-pstate.min_freq": true, "fakehw.x": true, "plain": true}
	got := departingFeatures(applied, map[string]bool{"fakehw": true})
	if want := []string{"amd-pstate.epp", "amd-pstate.min_freq"}; !slices.Equal(got, want) {
		t.Errorf("departing %v, want %v (an id with no plugin prefix is not a plugin's)", got, want)
	}
}

// reloadDaemon is tunableDaemon serving a socket, with the disk replaced by
// next and the running data loaded from fingerprint "old".
func reloadDaemon(t *testing.T, next catalogLoad) (*Daemon, *hwLog, string) {
	t.Helper()
	d, log, _ := tunableDaemon(t)
	sock := filepath.Join(t.TempDir(), "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	d.listeners, d.ownSockets = []net.Listener{ln}, true
	d.reload.loadedFP, d.reload.problems = "old", []string{"plugin x: broken since before"}
	origLoad, origFP := loadCatalog, configFingerprint
	loadCatalog = func() (catalogLoad, error) { return next, nil }
	configFingerprint = func() string { return next.fp }
	t.Cleanup(func() { loadCatalog, configFingerprint = origLoad, origFP })
	return d, log, sock
}

// keepsP is device data that still runs plugin p for toggles.
func keepsP(fp string, installed ...string) catalogLoad {
	l := catalogLoad{fp: fp, problems: []string{"plugin x: broken since before"}}
	l.cfg.Device.ID = "machine"
	l.cfg.Toggles = &device.TogglesConfig{Plugins: []string{"p"}}
	for _, id := range installed {
		l.installed = append(l.installed, plugin.Manifest{ID: id})
	}
	return l
}

func releases(log *hwLog) []string {
	var out []string
	for _, w := range log.all() {
		if strings.HasPrefix(w, "release ") {
			out = append(out, w)
		}
	}
	return out
}

// TestARefusedReloadChangesNothing: the watch's request on unchanged files,
// new files that leave something out, and a machine going to sleep each
// leave the daemon as it was — nothing handed back, no hand-off.
func TestARefusedReloadChangesNothing(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) {
		d, log, _ := reloadDaemon(t, keepsP("old"))
		d.featuresApplied = map[string]bool{"q.gone": true}
		if err := d.requestReload("watch", false); !errors.Is(err, errUnchanged) {
			t.Errorf("err %v, want errUnchanged", err)
		}
		if d.reload.pending() != nil || len(releases(log)) != 0 {
			t.Error("an unchanged reload did something")
		}
	})
	t.Run("a new problem", func(t *testing.T) {
		next := keepsP("new")
		next.problems = append(next.problems, "amd-pstate.toml: unknown key power.tdp_maxx")
		d, log, _ := reloadDaemon(t, next)
		d.featuresApplied = map[string]bool{"q.gone": true}
		err := d.requestReload("requested", true)
		if err == nil || !strings.Contains(err.Error(), "tdp_maxx") || strings.Contains(err.Error(), "broken since before") {
			t.Errorf("err %v, want only the new problem named", err)
		}
		if d.reload.pending() != nil || len(releases(log)) != 0 {
			t.Error("a refused reload did something")
		}
		if _, refused := d.reload.fingerprints(); refused == nil || *refused != "new" {
			t.Errorf("refused fingerprint %v: the watch would retry the same files every poll", refused)
		}
	})
	t.Run("going to sleep", func(t *testing.T) {
		d, log, _ := reloadDaemon(t, keepsP("new", "p"))
		d.featuresApplied = map[string]bool{"q.gone": true}
		d.suspending = true
		if err := d.requestReload("requested", true); !errors.Is(err, errSuspending) {
			t.Errorf("err %v, want errSuspending", err)
		}
		if d.reload.pending() != nil || len(releases(log)) != 0 {
			t.Error("a reload while suspending did something")
		}
	})
}

// TestAReloadHandsBackWhatADepartingPluginSet: values set through a plugin
// the new files still run stay (the new image re-applies them); those set
// through one they do not, or that is no longer installed, are handed back
// while it still runs. The sockets are kept, their paths too.
func TestAReloadHandsBackWhatADepartingPluginSet(t *testing.T) {
	d, log, sock := reloadDaemon(t, keepsP("new", "p"))
	d.featuresApplied = map[string]bool{"p.epp": true, "q.gone": true}
	if err := d.requestReload("watch", false); err != nil {
		t.Fatal(err)
	}
	if got := releases(log); !slices.Equal(got, []string{"release q.gone"}) {
		t.Errorf("released %v, want only q.gone", got)
	}
	re := d.reload.pending()
	if re == nil || len(re.files) != 1 || !re.unlink {
		t.Fatalf("hand-off %+v", re)
	}
	_ = d.listeners[0].Close()
	if _, err := os.Stat(sock); err != nil {
		t.Errorf("closing the listener for the reload removed its path: %v", err)
	}
	if err := d.requestReload("again", true); !errors.Is(err, errReloadQueued) {
		t.Errorf("a second request: %v", err)
	}

	// p uninstalled: its values go too.
	d2, log2, _ := reloadDaemon(t, keepsP("new"))
	d2.featuresApplied = map[string]bool{"p.epp": true}
	if err := d2.requestReload("watch", false); err != nil {
		t.Fatal(err)
	}
	if got := releases(log2); !slices.Equal(got, []string{"release p.epp"}) {
		t.Errorf("released %v, want p.epp (its plugin is not installed)", got)
	}
}

// TestCloseInheritedOnExec: a socket handed over arrives without
// close-on-exec and must have it before any plugin starts.
func TestCloseInheritedOnExec(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	if _, ferr := unix.FcntlInt(r.Fd(), unix.F_SETFD, 0); ferr != nil {
		t.Fatal(ferr)
	}
	t.Setenv(listenFDsEnv, strconv.Itoa(int(r.Fd())))
	closeInheritedOnExec()
	flags, err := unix.FcntlInt(r.Fd(), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Errorf("flags %#x, err %v: a plugin started now would inherit the socket", flags, err)
	}
}

// The child process's two stages (TestMain sends it here): the first listens
// and re-execs as a reload would, the second takes the socket over, answers
// one connection with its PID and whether its environment was cleared, and
// removes the path when it closes, as the daemon that made it would have.
const (
	reexecStageEnv = "VOLTAIRE_TEST_REEXEC"
	reexecSockEnv  = "VOLTAIRE_TEST_SOCK"
)

func reexecHelper() int {
	sock := os.Getenv(reexecSockEnv)
	switch os.Getenv(reexecStageEnv) {
	case "1":
		ln, err := net.Listen("unix", sock)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		d := &Daemon{listeners: []net.Listener{ln}, ownSockets: true}
		files, err := d.listenerFiles()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		_ = ln.Close() // as Run's shutdown does
		_ = os.Setenv(reexecStageEnv, "2")
		err = (&Reexec{files: files, unlink: true}).Exec()
		fmt.Fprintln(os.Stderr, err)
		return 3
	case "2":
		lns, unlink := carriedListeners()
		if len(lns) != 1 || !unlink {
			fmt.Fprintf(os.Stderr, "carried %d listeners, unlink %v\n", len(lns), unlink)
			return 4
		}
		conn, err := lns[0].Accept()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 5
		}
		_ = lns[0].Close()
		_, statErr := os.Stat(sock)
		_, _ = fmt.Fprintf(conn, "%d env=%q removed=%v", os.Getpid(), os.Getenv(listenFDsEnv), errors.Is(statErr, os.ErrNotExist))
		_ = conn.Close()
		return 0
	}
	return 1
}

func TestAReloadKeepsThePIDAndTheSocket(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(t.TempDir(), "d.sock")
	var stderr bytes.Buffer
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), reexecStageEnv+"=1", reexecSockEnv+"="+sock)
	cmd.Stderr = &stderr
	if serr := cmd.Start(); serr != nil {
		t.Fatal(serr)
	}
	var conn net.Conn
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if conn, err = net.Dial("unix", sock); err == nil {
			break
		}
	}
	if conn == nil {
		_ = cmd.Process.Kill()
		t.Fatalf("never connected: %v; child: %s", err, stderr.String())
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	got, _ := io.ReadAll(conn)
	_ = conn.Close()
	if werr := cmd.Wait(); werr != nil {
		t.Fatalf("child: %v; %s", werr, stderr.String())
	}
	if want := fmt.Sprintf("%d env=%q removed=true", cmd.Process.Pid, ""); string(got) != want {
		t.Errorf("answer %q, want %q", got, want)
	}
}
