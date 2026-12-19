package cmd

// reload.go — "reload" subcommand: have the daemon take up changed device
// files and plugins. It is SIGHUP by another route, for a daemon not run by
// systemd and for a user who wants to hear why a reload was refused.

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/voltaire-app/voltaire/api/v2"
)

var reloadCmd = &cobra.Command{
	Use:   "reload",
	Short: "Have the daemon take up changed device files and plugins",
	Long: `Have the daemon take up changed device files and plugins.

The daemon checks the files load, hands back any value set through a plugin
it will no longer run, and runs itself again in place, keeping its socket
open; the GUI reconnects on its own. It refuses, and keeps what it is running,
when the new files leave out anything the running ones did not, such as an
overlay with a mistake in it. 'voltaire plugins check' shows what would load.

The daemon also reloads by itself when the files change, and on SIGHUP
(systemctl --user reload voltaire).`,
	Args: cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		if dryRunFlag {
			fmt.Println("[dry-run] would ask the daemon to reload its device files and plugins")
			return nil
		}
		handled, err := api.SendReload()
		switch {
		case !handled:
			return errors.New("the voltaire daemon is not running; it reads the files when it starts")
		case errors.Is(err, api.ErrUnknownCommand):
			return errors.New("this daemon cannot reload; restart it (systemctl --user restart voltaire)")
		case err != nil:
			return err
		}
		fmt.Println("Reloading: the daemon is starting again on the current files")
		return nil
	},
}

func init() {
	rootCmd.AddCommand(reloadCmd)
}
