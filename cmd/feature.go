package cmd

// feature.go — "feature" subcommand: generic access to the device's toggles
// by wire id: the firmware switches, and the switches, choices and ranges
// plugins add. bootsound and paneloverdrive remain as named forms of two of
// them; this command is how a toggle that exists only in device data or a
// plugin is reachable without teaching the CLI a new subcommand.

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/cli"
	"github.com/voltaire-app/voltaire/v2/internal/driver"

	"github.com/spf13/cobra"
)

var (
	featureListFlag    bool
	featureGetFlag     string
	featureSetFlag     string
	featureResetFlag   string
	featureProfileFlag string
)

var featureCmd = &cobra.Command{
	Use:   "feature",
	Short: "Get or set firmware toggles and plugin controls by id",
	Long: `Get or set the device's toggles by id: its firmware switches (BIOS
settings), and any switches, choices and ranges plugins add.

--list shows what this machine offers, with each one's kind and the values
it takes. On the 2025 ROG Flow Z13 the firmware switches are boot_sound and
panel_overdrive, which also have their own named commands (bootsound,
paneloverdrive). A plugin's controls are named <plugin>.<name>.

A switch takes 0 (off) or 1 (on), a choice takes its value or its label, and
a range takes a number within it. A read-only one can only be read.

A control --list marks "a profile can carry it" belongs to a custom profile,
like the TDP: --set edits the active profile (on a firmware profile it
creates and activates "custom" holding the value), or the one --profile
names. Unset, the system owns the value (power-profiles-daemon, the kernel).
--reset removes it from the profile and hands it back.`,
	Example: `  voltaire feature --list
  voltaire feature --get boot_sound
  voltaire feature --set boot_sound=0
  voltaire feature --set amd-pstate.epp=balanced --profile battery
  voltaire feature --reset amd-pstate.epp`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		switch {
		case featureListFlag:
			return runFeatureList()
		case featureGetFlag != "":
			return runFeatureGet(featureGetFlag)
		case featureSetFlag != "":
			return runFeatureSet(featureSetFlag)
		case featureResetFlag != "":
			return runFeatureReset(featureResetFlag)
		}
		return cmd.Help()
	},
}

// deviceToggles returns the device's declared toggle set — from the daemon's
// device-get document when it is running (the authoritative runtime answer,
// and the only one with plugin controls), else from the locally assembled
// device.
func deviceToggles() ([]api.ToggleInfo, error) {
	if handled, info, err := api.SendDeviceGet(); handled && err == nil {
		return info.Toggles, nil
	}
	hw, err := hardware()
	if err != nil {
		return nil, err
	}
	if hw.Toggles == nil {
		return nil, nil
	}
	var out []api.ToggleInfo
	for _, t := range hw.Toggles.List() {
		out = append(out, t.Info())
	}
	return out, nil
}

func runFeatureList() error {
	toggles, err := deviceToggles()
	if err != nil {
		return err
	}
	if len(toggles) == 0 {
		fmt.Println("No toggles on this device")
		return nil
	}
	fmt.Print(featureListText(toggles))
	return nil
}

// featureListText is --list's output: one line per toggle, under its group's
// heading when any toggle has a group.
func featureListText(toggles []api.ToggleInfo) string {
	grouped := slices.ContainsFunc(toggles, func(t api.ToggleInfo) bool { return t.Group != "" })
	var groups []string
	byGroup := map[string][]api.ToggleInfo{}
	for _, t := range toggles {
		g := t.Group
		if g == "" {
			g = "Firmware"
		}
		if byGroup[g] == nil {
			groups = append(groups, g)
		}
		byGroup[g] = append(byGroup[g], t)
	}
	var b strings.Builder
	for _, g := range groups {
		indent := ""
		if grouped {
			fmt.Fprintf(&b, "%s\n", g)
			indent = "  "
		}
		for _, t := range byGroup[g] {
			kind := t.Kind
			if t.ReadOnly {
				kind = "read-only"
			}
			fmt.Fprintf(&b, "%s%-24s %-9s %s", indent, t.ID, kind, t.Label)
			if values := toggleValuesText(t); values != "" {
				fmt.Fprintf(&b, ": %s", values)
			}
			if t.Tunable {
				b.WriteString(" (a profile can carry it)")
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// toggleValuesText is the values a choice or range takes, "" for a switch.
func toggleValuesText(t api.ToggleInfo) string {
	switch {
	case t.ReadOnly:
		return ""
	case t.Kind == api.ToggleKindChoice:
		parts := make([]string, len(t.Choices))
		for i, c := range t.Choices {
			parts[i] = fmt.Sprintf("%d %s", c.Value, c.Label)
		}
		return strings.Join(parts, ", ")
	case t.Kind == api.ToggleKindRange:
		return driver.SpecOf(t).ValuesText()
	}
	return ""
}

func runFeatureGet(id string) error {
	// The daemon first: it serves plugin controls, which nothing else can
	// reach, and reads hardware for its answer like every --get.
	if handled, v, err := api.SendFeatureGet(id); handled && !errors.Is(err, api.ErrUnknownCommand) {
		if err != nil {
			return err
		}
		fmt.Println(v)
		return nil
	}
	hw, err := hardware()
	if err != nil {
		return err
	}
	if hw.Toggles == nil {
		return fmt.Errorf("no toggles on this device")
	}
	v, err := hw.Toggles.Get(id)
	if err != nil {
		// The driver's per-method "capability absent" sentinel means the id is
		// not one this device declares.
		if errors.Is(err, driver.ErrUnsupported) {
			return fmt.Errorf("unknown feature %q on this device (see 'voltaire feature --list')", id)
		}
		return fmt.Errorf("reading %s: %w", id, err)
	}
	fmt.Println(v)
	return nil
}

func runFeatureSet(arg string) error {
	id, valStr, ok := strings.Cut(arg, "=")
	if !ok || id == "" {
		return fmt.Errorf("invalid --set %q: expected id=value, e.g. boot_sound=1", arg)
	}
	confirm := "Feature " + id + " set to %d\n"
	if featureProfileFlag != "" {
		confirm = "Feature " + id + " stored as %d in profile " + featureProfileFlag + "\n"
	}
	return setToggle(id, valStr, confirm)
}

// runFeatureReset hands a tunable control back to the system: it leaves the
// profile --profile names, or the active one. Only the daemon keeps profiles.
func runFeatureReset(id string) error {
	toggles, err := deviceToggles()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(toggles, func(t api.ToggleInfo) bool { return t.ID == id })
	switch {
	case i < 0:
		return fmt.Errorf("unknown feature %q on this device (see 'voltaire feature --list')", id)
	case !toggles[i].Tunable:
		return fmt.Errorf("feature %s is not one a profile carries; set it instead", id)
	}
	handled, err := api.SendFeatureResetFor(featureProfileFlag, id)
	if !handled {
		return errors.New("the voltaire daemon is not running; it keeps the profiles")
	}
	if err != nil {
		return err
	}
	fmt.Printf("Feature %s left to the system\n", id)
	return nil
}

// setToggle validates and writes one firmware toggle, through the daemon when
// it is running, and prints confirm (a format taking the value). It is the one
// toggle write path the CLI has: feature --set and the named bootsound and
// paneloverdrive commands all come here, differing only in what they print.
func setToggle(id, valStr, confirm string) error {
	// Validate against the declared toggle set before writing anywhere, so an
	// unknown id or an out-of-range value is refused with the same message the
	// daemon would produce.
	toggles, err := deviceToggles()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(toggles, func(t api.ToggleInfo) bool { return t.ID == id })
	if i < 0 {
		return fmt.Errorf("unknown feature %q on this device (see 'voltaire feature --list')", id)
	}
	spec := driver.SpecOf(toggles[i])
	if spec.ReadOnly {
		return fmt.Errorf("feature %s is read-only", id)
	}
	value, err := toggleValue(spec, valStr)
	if err != nil {
		return err
	}
	if !spec.Accepts(value) {
		return fmt.Errorf("feature %s: value must be %s", id, spec.ValuesText())
	}
	// Only a tunable is a profile's; only a daemon that reports one (none
	// older than profile-carried values does) is ever sent a --profile, so
	// the skew decision 0098 guards against cannot arise here.
	profile := featureProfileFlag
	if profile != "" && !spec.Tunable {
		return fmt.Errorf("feature %s is a setting of the machine's, not of a profile", id)
	}

	if dryRunFlag {
		cli.DryRunFeature(id, value)
		return nil
	}

	// A daemon older than this command answers "unknown command", which is not
	// a failure to report but a daemon to route around: firmware toggles are
	// not daemon state (no handler persists or broadcasts them), so the direct
	// write below is exactly equivalent. This is the ordinary state of affairs
	// for the whole window between a package upgrade and the daemon restart.
	if handled, sendErr := api.SendFeatureSetFor(profile, id, value); handled && !errors.Is(sendErr, api.ErrUnknownCommand) {
		if sendErr != nil {
			return sendErr
		}
		fmt.Printf(confirm, value)
		return nil
	}

	hw, err := hardware()
	if err != nil {
		return err
	}
	if hw.Toggles == nil {
		return fmt.Errorf("no firmware toggles on this device")
	}
	if err := hw.Toggles.Set(id, value); err != nil {
		return withSetupHint(fmt.Sprintf("setting %s", id), err)
	}
	fmt.Printf(confirm, value)
	return nil
}

func init() {
	featureCmd.Flags().BoolVar(&featureListFlag, "list", false, "List the device's toggles and the values each takes")
	featureCmd.Flags().StringVar(&featureGetFlag, "get", "", "Print a toggle's current value by id")
	featureCmd.Flags().StringVar(&featureSetFlag, "set", "", "Set a toggle: id=value (a choice also takes its label), e.g. boot_sound=1")
	featureCmd.Flags().StringVar(&featureResetFlag, "reset", "", "Leave a profile's control to the system again, by id")
	featureCmd.Flags().StringVar(&featureProfileFlag, "profile", "", profileFlagUsage)
	rootCmd.AddCommand(featureCmd)
}

// toggleValue parses a value for spec: an integer, or for a choice one of
// its labels (any case).
func toggleValue(spec driver.ToggleSpec, valStr string) (int, error) {
	valStr = strings.TrimSpace(valStr)
	if v, err := strconv.Atoi(valStr); err == nil {
		return v, nil
	}
	for _, c := range spec.Choices {
		if strings.EqualFold(c.Label, valStr) {
			return c.Value, nil
		}
	}
	if spec.Kind == driver.ToggleChoice {
		return 0, fmt.Errorf("invalid value %q for %s: must be %s", valStr, spec.ID, spec.ValuesText())
	}
	return 0, fmt.Errorf("invalid value %q for %s: must be an integer", valStr, spec.ID)
}
