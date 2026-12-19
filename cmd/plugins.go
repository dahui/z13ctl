package cmd

// plugins.go — "plugins" subcommand: what is installed (list), how the
// daemon is running it (status), and whether a plugin or device file would
// load (check). Its hidden "report" is how setup reads a user's plugins
// without root opening that user's files: setup runs it as the user and
// takes back only data, which it checks like any manifest.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/plugin"
)

var pluginsCmd = &cobra.Command{
	Use:   "plugins",
	Short: "List, check and see the status of plugins",
	Long: `Plugins add hardware support and controls to voltaire without changing it.
Packaged ones live in ` + plugin.PackagedDir + `, your own in
~/.config/voltaire/plugins; your own device files and overrides in
~/.config/voltaire/devices.

  list            the installed plugins, and any that cannot be used
  status          how the daemon is running the plugins this machine uses
  check [dir]     whether a plugin directory loads, with its device files and
                  what it asks setup to grant; with no dir, every installed
                  plugin and your device files`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
}

var pluginsListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the installed plugins",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		found, problems := plugin.Discover(plugin.PackagedDir, plugin.UserDir())
		if len(found) == 0 {
			fmt.Println("No plugins installed")
		}
		for _, m := range found {
			whose := "yours"
			if m.Packaged {
				whose = "packaged"
			}
			fmt.Printf("%-20s %-10s %-9s %s\n", m.ID, m.Version, whose, strings.Join(m.Classes, ", "))
		}
		for _, p := range problems {
			fmt.Printf("not usable: %v\n", p)
		}
		return nil
	},
}

var pluginsStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show how the daemon is running this machine's plugins",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		handled, list, err := api.SendPluginStatus()
		switch {
		case !handled:
			return errors.New("the voltaire daemon is not running; only it runs plugins")
		case errors.Is(err, api.ErrUnknownCommand):
			return errors.New("this daemon predates plugins; restart it after upgrading")
		case err != nil:
			return err
		}
		fmt.Print(pluginStatusText(list, time.Now()))
		return nil
	},
}

// pluginStatusText is status's output: one line per plugin.
func pluginStatusText(list []api.PluginStatus, now time.Time) string {
	if len(list) == 0 {
		return "This machine's device file names no plugins\n"
	}
	var b strings.Builder
	for _, p := range list {
		line := fmt.Sprintf("%-20s %-9s", p.ID, p.State)
		if p.State == "up" && p.UpSince > 0 {
			line += fmt.Sprintf(" pid %d, up %s", p.PID, now.Sub(time.Unix(p.UpSince, 0)).Round(time.Second))
		}
		if p.Restarts > 0 {
			line += fmt.Sprintf(", %d restarts", p.Restarts)
		}
		if p.Reason != "" {
			line += ": " + p.Reason
		}
		b.WriteString(strings.TrimRight(line, " ") + "\n")
	}
	return b.String()
}

var pluginsCheckCmd = &cobra.Command{
	Use:   "check [dir]",
	Short: "Check a plugin directory, or everything installed, loads",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		if len(args) == 1 {
			return checkPluginDir(args[0])
		}
		cat, installed, problems, err := plugin.Catalog(plugin.PackagedDir, plugin.UserDir(), device.UserDir())
		if err != nil {
			return err
		}
		fmt.Printf("%d plugins, %d device files (with voltaire's own)\n", len(installed), len(cat.Configs))
		for _, c := range cat.Configs {
			if o := c.Overrides(); len(o) > 0 {
				fmt.Printf("%s: overridden by %s; changes %s\n", c.Device.ID, strings.Join(o, ", "), strings.Join(c.Changed(), ", "))
			}
		}
		return reportProblems(problems)
	},
}

// checkPluginDir loads one plugin directory as the daemon would, with its
// device files, and says what it would ask setup for.
func checkPluginDir(dir string) error {
	m, err := plugin.Load(dir, false)
	if err != nil {
		return err
	}
	fmt.Printf("%s %s: serves %s\n", m.ID, m.Version, strings.Join(m.Classes, ", "))
	if prog, _ := m.Command(); prog != "" {
		if fi, serr := os.Stat(prog); serr != nil || fi.Mode()&0o111 == 0 {
			fmt.Printf("warning: %s is not an executable file yet\n", prog)
		}
	}
	src, problems := plugin.DeviceSources([]plugin.Manifest{m})
	cat, err := device.Load(src)
	if err != nil {
		return err
	}
	for _, x := range src.Extras {
		fmt.Printf("device file %s\n", x.Path)
	}
	for _, p := range m.Perms {
		fmt.Printf("asks setup for (%s): %s\n", p.Kind, p.Why)
	}
	return reportProblems(append(problems, cat.Problems...))
}

// reportProblems prints each and fails when there are any.
func reportProblems(problems []error) error {
	for _, p := range problems {
		fmt.Printf("problem: %v\n", p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d problems", len(problems))
	}
	fmt.Println("no problems")
	return nil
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
	pluginsCmd.AddCommand(pluginsListCmd, pluginsStatusCmd, pluginsCheckCmd, pluginsReportCmd)
	rootCmd.AddCommand(pluginsCmd)
}
