package daemon

// main_test.go — no test in this package may reach the developer's state
// file or unit directory.

import (
	"fmt"
	"os"
	"testing"
)

// TestMain points XDG_STATE_HOME and XDG_CONFIG_HOME at a fresh directory
// before any test runs, so a handler that saves state (saveAndNotify) or
// tidies unit links writes there, whatever the test forgot. A test that wants
// its own directory still sets it with t.Setenv.
//
// Added after TestAReadOnlyToggleIsNeverWritten drove a successful feature
// write through a bare Daemon: every test run then replaced the developer's
// ~/.local/state/voltaire/state.json with a near-empty one, which lost the
// saved lighting, and the next daemon start turned the lights off.
//
// It is also the child process of TestAReloadKeepsThePIDAndTheSocket, which
// must re-exec itself before any test runs.
func TestMain(m *testing.M) {
	if os.Getenv(reexecStageEnv) != "" {
		os.Exit(reexecHelper())
	}
	dir, err := os.MkdirTemp("", "voltaire-daemon-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	for _, v := range []string{"XDG_STATE_HOME", "XDG_CONFIG_HOME"} {
		if err := os.Setenv(v, dir+"/"+v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
