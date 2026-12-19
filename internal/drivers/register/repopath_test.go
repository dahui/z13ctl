package register

// repopath_test.go — the repository's home is voltaire-app/voltaire. The 2.0
// module path, the issue and release links and the docs host all moved there
// before any of them was published, so a reference to the old owner's
// voltaire path or Pages host is a link that will never resolve (and, for the
// module path, an import that cannot build once the replace is dropped). The
// GUI's application ID follows the organization too: io.github.voltaire_app,
// with the underscore D-Bus prefers to a hyphen. The
// frozen 1.x paths, github.com/dahui/z13ctl and its api, are history and are
// not matched. Only tracked files are read: build output and ignored
// leftovers are not what ships.

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The old names, split so this file does not match itself.
var stalePaths = []string{"github.com/dahui" + "/voltaire", "dahui.github.io" + "/voltaire", "io.github.dahui" + ".Voltaire"}

func TestNoStaleRepositoryPaths(t *testing.T) {
	const root = "../../../"
	out, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skipf("no git checkout to read: %v", err)
	}
	files := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	if len(files) < 500 {
		t.Fatalf("git lists only %d files: not the repository", len(files))
	}
	for _, f := range files {
		raw, err := os.ReadFile(root + f)
		if err != nil {
			continue // deleted in the working tree
		}
		if bytes.IndexByte(raw[:min(len(raw), 8000)], 0) >= 0 {
			continue // binary
		}
		for n, line := range strings.Split(string(raw), "\n") {
			for _, old := range stalePaths {
				if strings.Contains(line, old) {
					t.Errorf("%s:%d names %s; the repository is voltaire-app/voltaire", f, n+1, old)
				}
			}
		}
	}
}
