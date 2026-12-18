package plugin

// trust.go — whether root may act on what a packaged plugin says. setup runs
// as root and turns a packaged manifest's [[perms]] (and its device files)
// into udev rules and chmods, so whoever can write those files decides what
// root grants. They can be trusted only when nobody but root can change them,
// or any directory above them.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Seams for tests, which cannot create root-owned files: the owner every
// checked path must have, and the directory the upward walk stops at
// (inclusive).
var (
	trustedUID uint32 = 0
	trustTop          = "/"
)

// CheckRootTrusted reports why root must not act on m, or nil: the plugin's
// directory, its manifest, its devices directory and every device file in
// it, and its program must each be owned by root and writable by nobody
// else, as must every directory above them, through symlinks as well as
// along the path as written.
func CheckRootTrusted(m Manifest) error {
	paths := []string{m.Dir, filepath.Join(m.Dir, ManifestFile)}
	devices := filepath.Join(m.Dir, DevicesDir)
	if _, err := os.Lstat(devices); err == nil {
		paths = append(paths, devices)
	}
	files, err := m.DeviceFiles()
	if err != nil {
		return err
	}
	paths = append(paths, files...)
	prog, _ := m.Command()
	paths = append(paths, prog)

	var errs []error
	for _, p := range paths {
		if err := checkPath(p); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("plugin %s is not root-trusted: %w", m.ID, err)
	}
	return nil
}

// checkPath checks p and every directory above it, as written and with every
// symlink resolved.
func checkPath(p string) error {
	if err := checkUp(filepath.Clean(p)); err != nil {
		return err
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return err
	}
	if resolved != filepath.Clean(p) {
		return checkUp(resolved)
	}
	return nil
}

// checkUp checks p, then each parent up to trustTop.
func checkUp(p string) error {
	for {
		if err := checkOne(p); err != nil {
			return err
		}
		if p == trustTop || p == filepath.Dir(p) {
			return nil
		}
		p = filepath.Dir(p)
	}
}

// checkOne checks one path itself, not following a symlink: the owner, and
// (for anything but a symlink, whose own mode means nothing) no group or
// other write.
func checkOne(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("%s: no owner to check", p)
	}
	if st.Uid != trustedUID {
		return fmt.Errorf("%s: owned by uid %d, not root", p, st.Uid)
	}
	if fi.Mode()&os.ModeSymlink == 0 && fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s: writable by group or others (%04o)", p, fi.Mode().Perm())
	}
	return nil
}
