package cmd

// daemon.go — "daemon" subcommand: run the voltaire long-running device daemon.
//
// The daemon holds HID devices open, restores lighting state on startup,
// watches the hardware button, and serves a Unix socket for CLI and GUI
// clients. Designed to run as a systemd user service (voltaire.socket +
// voltaire.service); can also be launched directly for development.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/voltaire-app/voltaire/v2/internal/daemon"
)

var daemonCmd = &cobra.Command{
	Use:   "daemon",
	Short: "Run the voltaire device daemon",
	Long: `Run the voltaire daemon as a long-running process.

The daemon opens and holds the lighting HID devices, restores the last-applied
lighting state on startup, watches the device's hardware button where it has
one (the Armoury Crate button on the Z13), and serves a
Unix socket at $XDG_RUNTIME_DIR/voltaire/voltaire.sock (plus the pre-rename
$XDG_RUNTIME_DIR/z13ctl/z13ctl.sock, kept through 2.x for older clients).

Other commands use the socket when the daemon is running and fall back to
direct hardware access when it is not.

Use --no-button to disable the hardware button watcher, allowing other
tools to exclusively grab the button device.

Use --no-sleep-release to keep a custom fan curve in force through sleep. The
daemon normally hands the fans back to the firmware before suspending, because
the embedded controller only stops them in its own auto mode — with a custom
curve it keeps driving them for as long as the machine is asleep.

On a machine no device file describes, an AMD machine runs voltaire's generic
AMD support (the firmware's power profiles, telemetry, CPU boost); any other
machine is refused, exiting with status 78. --machine <id> runs the named
device file instead, as setup's flag of the same name grants for one.

SIGHUP (systemctl --user reload voltaire), 'voltaire reload', or a change to
the device files or plugins makes it take them up: it checks they load, then
runs itself again in place, keeping its socket open.

The daemon is intended to be managed by systemd:

  systemctl --user enable --now voltaire.socket

The contrib/systemd/user/ directory contains ready-to-use unit files.`,
	Args: cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()

		slog.Info("starting voltaire daemon")
		opts := daemon.Options{
			WatchButton:  !noButtonFlag,
			SleepRelease: !noSleepReleaseFlag,
			Machine:      daemonMachineFlag,
		}
		err := daemon.Run(ctx, opts)
		var re *daemon.Reexec
		if errors.As(err, &re) {
			slog.Info("running the daemon again for the reload")
			cancel()
			// Exec returns only when it failed; the error exits the process
			// non-zero, so systemd's Restart=on-failure starts it afresh.
			return re.Exec()
		}
		if err != nil {
			return err
		}
		slog.Info("voltaire daemon stopped")
		return nil
	},
}

var daemonMachineFlag string

func init() {
	daemonCmd.Flags().StringVar(&daemonMachineFlag, "machine", "",
		"Device file id to run instead of the one this machine matches")
	rootCmd.AddCommand(daemonCmd)
}
