package intel

import (
	"os"
	"testing"
)

// TestMain points the sysfs root nowhere before any test runs, so a test
// that forgets the fake fails with "no such file" instead of writing the
// machine's turbo switch.
func TestMain(m *testing.M) {
	sysPstateDir = "/nonexistent/voltaire-test-sysfs" + sysPstateDir
	os.Exit(m.Run())
}
