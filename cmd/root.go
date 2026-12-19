// Package cmd implements the voltaire CLI subcommands via Cobra.
// Each file in this package defines exactly one subcommand.
// CLI support utilities (color parsing, dry-run display) live in internal/cli.
//
// root.go — Cobra root command for voltaire.
package cmd

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/voltaire-app/voltaire/api/v2"

	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/version"

	// The drivers register their factories for this whole binary here: both
	// the daemon's device assembly and the CLI's fallback assembly
	// (hardware.go) fail loudly for any capability whose factory the binary
	// does not carry. Registration is a per-binary choice by design.
	_ "github.com/voltaire-app/voltaire/v2/internal/drivers/register"
)

// profileFlagUsage is shared by the fancurve, tdp, and undervolt commands so
// the three describe --profile identically.
const profileFlagUsage = "Store the setting in this custom profile instead of applying it to the active one"

// ensureProfileTargetSupported must be called BEFORE sending any --profile
// edit, and is the guard against the one dangerous version skew this feature
// has.
//
// The "profile" request field is additive, so a daemon from before named
// profiles existed unmarshals the request, ignores the field it does not know,
// and applies the setting to the running machine — then answers ok. The CLI
// would report "stored in profile X (not applied)" over a live TDP change.
// Probing profile-list is what distinguishes the two: an older daemon answers
// "unknown command".
//
// Cost is one extra round trip, and only on the --profile path.
func ensureProfileTargetSupported(profile string) error {
	if profile == "" {
		return nil
	}
	handled, _, err := api.SendProfileList()
	if !handled {
		return requireDaemonForProfile(profile)
	}
	if err != nil {
		return fmt.Errorf("the running daemon does not support --profile, and would apply this setting to the\n"+
			"  machine instead of storing it in %s; restart it after upgrading\n"+
			"  (systemctl --user restart voltaire)\n"+
			"  daemon said: %w", profile, err)
	}
	return nil
}

// requireDaemonForProfile turns "--profile with no daemon" into an explanation
// rather than a silent write to the running machine. Editing a profile that is
// not active means editing daemon state, which only the daemon holds; without
// this the direct fallback would apply the setting to hardware, which is the
// opposite of what --profile asks for.
func requireDaemonForProfile(profile string) error {
	if profile == "" {
		return nil
	}
	return fmt.Errorf("--profile %s requires the daemon, which stores custom profiles; start it first", profile)
}

// profileEditMessage adds a line saying the setting was stored rather than
// applied, so a --profile edit never looks like it changed the machine.
func profileEditMessage(profile, applied string) string {
	if profile == "" {
		return applied + "\n"
	}
	return fmt.Sprintf("Stored in profile %s (not applied — activate it with 'voltaire profile --set %s')\n", profile, profile)
}

var (
	deviceFlag         string
	dryRunFlag         bool
	noButtonFlag       bool
	noSleepReleaseFlag bool
)

var rootCmd = &cobra.Command{
	Use:     "voltaire",
	Version: version.Version,
	Short:   "System control for supported laptops and handhelds",
	Long: `voltaire — system control for supported laptops and handhelds

Controls RGB lighting, performance profiles, fan curves, power limits, battery
charge limit, firmware toggles and CPU undervolting through the kernel's own
interfaces. What a machine offers, and every range and name, comes from its
device file and from what the kernel reports, so a command for something this
machine lacks says so rather than guessing.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func init() {
	rootCmd.Long += supportedDevicesText()
	rootCmd.PersistentFlags().StringVar(&deviceFlag, "device", "", "Target lighting zone (keyboard or lightbar on the Z13) or a hidraw path (default: all)")
	rootCmd.PersistentFlags().BoolVar(&dryRunFlag, "dry-run", false, "Preview changes without applying them")
	rootCmd.PersistentFlags().BoolVar(&noButtonFlag, "no-button", false, "Disable the hardware button watcher (daemon only)")
	rootCmd.PersistentFlags().BoolVar(&noSleepReleaseFlag, "no-sleep-release", false,
		"Keep the custom fan curve through sleep instead of handing the fans back to the firmware (daemon only)")
}

// supportedDevicesText lists the machines this binary carries device data for,
// by their display names, for the root help. It is read from the embedded
// device files rather than written here, so a new device file is listed the
// day it lands.
func supportedDevicesText() string {
	cfgs, err := device.Configs()
	if err != nil || len(cfgs) == 0 {
		return ""
	}
	names := make([]string, 0, len(cfgs))
	for _, c := range cfgs {
		n := c.Device.Name
		if n == "" {
			n = c.Device.Model
		}
		if n == "" {
			n = c.Device.ID
		}
		names = append(names, n)
	}
	sort.Strings(names)
	return "\n\nSupported devices:\n  " + strings.Join(names, "\n  ")
}
