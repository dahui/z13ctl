package cmd

// plugins.go — "plugins" subcommand. Its hidden "report" is how setup reads
// a user's plugins without root opening that user's files: setup runs it as
// the user and takes back only data, which it checks like any manifest.

import (
	"encoding/json"
	"os"

	"github.com/spf13/cobra"

	"github.com/dahui/voltaire/v2/internal/device"
	"github.com/dahui/voltaire/v2/internal/plugin"
)

var pluginsCmd = &cobra.Command{
	Use:   "plugins",
	Short: "Inspect installed plugins",
	Args:  cobra.NoArgs,
	RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
}

var pluginsReportMachine string

var pluginsReportCmd = &cobra.Command{
	Use:    "report",
	Short:  "Print, for setup, the plugins this user's device files name",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		return json.NewEncoder(os.Stdout).Encode(userPluginReport(pluginsReportMachine))
	},
}

// userPluginReport is the report for the user running it: their plugins and
// device files beside the packaged ones.
func userPluginReport(machine string) plugin.Report {
	cat, installed, problems, err := plugin.Catalog(plugin.PackagedDir, plugin.UserDir(), device.UserDir())
	if err != nil {
		return plugin.Report{Problems: []string{err.Error()}}
	}
	return plugin.MakeReport(cat, installed, problems, machine)
}

func init() {
	pluginsReportCmd.Flags().StringVar(&pluginsReportMachine, "machine", "", "Device file id to report for, instead of matching DMI")
	pluginsCmd.AddCommand(pluginsReportCmd)
	rootCmd.AddCommand(pluginsCmd)
}
