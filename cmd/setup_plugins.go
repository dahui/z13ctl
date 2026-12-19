package cmd

// setup_plugins.go — what setup grants for plugins: the [[perms]] of the
// plugins this machine's device file names. A packaged plugin's are read by
// root, after plugin.CheckRootTrusted. A user's are granted only when the
// administrator opted in (--user-plugins), and root never opens that user's
// files: it runs `voltaire plugins report` as the user and checks what comes
// back as it would a manifest.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"syscall"
	"time"

	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/perms"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

// userNameRe is a login name setup will run a report as and write into the
// boot unit's command line.
var userNameRe = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// userPluginsOwner is the user --user-plugins names, "" for none.
func userPluginsOwner() (string, error) {
	switch v := setupUserPlugins; v {
	case "", "none":
		return "", nil
	case sudoUser:
		u := os.Getenv("SUDO_USER")
		if u == "" || u == "root" {
			return "", errors.New("--user-plugins without a name reads the plugins of the user who ran sudo; " +
				"run it with sudo from that user's session, or name them: --user-plugins=<user>")
		}
		return u, nil
	default:
		if !userNameRe.MatchString(v) || v == "root" {
			return "", fmt.Errorf("--user-plugins=%q: a user's login name", v)
		}
		return v, nil
	}
}

// setupPluginGrants is the grants of every plugin the device file names
// that is installed: the trusted packaged ones, and with owner set, owner's
// own (a user's plugin with a packaged one's id is the one that runs, so its
// [[perms]] are the ones granted). A plugin whose [[perms]] fail their
// checks is left out and named; setup goes on with the rest.
func setupPluginGrants(cfg device.Config, owner string) ([]perms.Grants, error) {
	names := map[string]bool{}
	for id := range cfg.PluginClasses() {
		names[id] = true
	}
	users := map[string]plugin.ReportPlugin{}
	if owner != "" {
		r, err := userReport(owner, setupMachineFlag)
		switch {
		case err != nil && permsOnlyFlag:
			// At boot the user's home may not be there yet; what was granted
			// stays, and the next full setup run says why if this persists.
			fmt.Printf("note: could not read %s's plugins (%v); their grants are left as they are\n", owner, err)
			return nil, nil
		case err != nil:
			return nil, fmt.Errorf("reading %s's plugins: %w", owner, err)
		}
		for _, p := range r.Problems {
			fmt.Printf("note (%s's plugins): %s\n", owner, p)
		}
		if r.Device != cfg.Device.ID {
			fmt.Printf("note: %s's device files describe this machine as %q, not %q; none of their plugins is granted\n",
				owner, r.Device, cfg.Device.ID)
		} else {
			for _, p := range r.Plugins {
				names[p.ID] = true
				if !p.Packaged {
					users[p.ID] = p
				}
			}
		}
	}

	var out []perms.Grants
	for _, id := range slices.Sorted(maps.Keys(names)) {
		m, whose := plugin.Manifest{ID: id}, "packaged"
		if p, ok := users[id]; ok {
			m.Perms, whose = p.Perms, owner+"'s"
		} else if i := slices.IndexFunc(setupTrusted, func(t plugin.Manifest) bool { return t.ID == id }); i >= 0 {
			m = setupTrusted[i]
		} else {
			fmt.Printf("note: the device file names plugin %s, which is not installed for setup to read; nothing is granted for it\n", id)
			continue
		}
		if len(m.Perms) == 0 {
			continue
		}
		g, err := perms.ForPlugin(m)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: nothing granted for %s plugin %s: %v\n", whose, id, err)
			continue
		}
		fmt.Printf("Plugin %s (%s) is granted:\n", id, whose)
		for _, p := range m.Perms {
			fmt.Printf("  %s\n", p.Why)
		}
		out = append(out, g)
	}
	return out, nil
}

// reportLimit bounds what setup reads back from a report.
const reportLimit = 1 << 20

// runUserReport runs `voltaire plugins report` as name, with name's groups
// and a clean environment, and decodes what it prints. Run by name
// themselves (a dry run), it runs in process.
func runUserReport(name, machine string) (plugin.Report, error) {
	u, err := user.Lookup(name)
	if err != nil {
		return plugin.Report{}, err
	}
	uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
	gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
	if bad := errors.Join(err1, err2); bad != nil {
		return plugin.Report{}, bad
	}
	if uid == 0 {
		return plugin.Report{}, errors.New("root's plugins are not a user's")
	}
	if uint64(os.Getuid()) == uid {
		return userPluginReport(machine), nil
	}
	if !isRoot() {
		return plugin.Report{}, fmt.Errorf("reading %s's plugins needs root", name)
	}
	var groups []uint32
	if ids, gerr := u.GroupIds(); gerr == nil {
		for _, g := range ids {
			if n, perr := strconv.ParseUint(g, 10, 32); perr == nil {
				groups = append(groups, uint32(n))
			}
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return plugin.Report{}, err
	}
	args := []string{"plugins", "report"}
	if machine != "" {
		args = append(args, "--machine", machine)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=" + u.HomeDir, "USER=" + name, "LOGNAME=" + name, "PATH=/usr/bin:/bin"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{
		Uid: uint32(uid), Gid: uint32(gid), Groups: groups,
	}}
	out, err := cmd.Output()
	if err != nil {
		return plugin.Report{}, fmt.Errorf("running the report as %s: %w", name, err)
	}
	if len(out) > reportLimit {
		return plugin.Report{}, errors.New("the report is too large")
	}
	var r plugin.Report
	if err := json.Unmarshal(out, &r); err != nil {
		return plugin.Report{}, fmt.Errorf("the report as %s: %w", name, err)
	}
	return r, nil
}
