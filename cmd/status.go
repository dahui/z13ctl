package cmd

// status.go — "status" subcommand: display a summary of all system metrics.
// Read-only. Aggregates CPU temperature, fan RPM, profile, TDP, and battery
// information into a single dashboard view, once or (with --watch) repeatedly.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"

	"github.com/spf13/cobra"
)

var statusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show system status (temperature, fans, profile, TDP, battery)",
	Long: `Display a summary of all system metrics in a single view.

Shows CPU temperature, fan speed and mode, performance profile, TDP power
limits, and battery charge level and limit. With the daemon running, the
readings that come from the embedded controller (fans, battery, power source)
are taken from it, so status never reads an EC the daemon is guarding; without
it they are read from sysfs.`,
	Args: cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		if statusWatchFlag {
			return runStatusWatch(statusIntervalFlag)
		}
		return runStatus()
	},
}

var (
	statusWatchFlag    bool
	statusIntervalFlag time.Duration
)

func runStatus() error {
	return statusReport(os.Stdout)
}

// statusReport writes one status snapshot to out.
//
// It takes a writer so --watch can render into a buffer and emit each frame in
// one write: printing field by field straight to the terminal lets a redraw be
// seen half-finished, which at one frame a second reads as flicker.
func statusReport(out io.Writer) error {
	hw, err := hardware()
	if err != nil {
		return err
	}

	// Writing to os.Stdout or to a bytes.Buffer; neither yields an error a
	// status report could act on, and threading one through fourteen call sites
	// would say otherwise.
	outf := func(format string, a ...any) { _, _ = fmt.Fprintf(out, format, a...) }
	outln := func(a ...any) { _, _ = fmt.Fprintln(out, a...) }

	// One get-state serves every reading below that the device takes from the
	// embedded controller. With a daemon up those come from it and nothing
	// here reads the EC — see readLive for why that matters.
	st, daemonUp := daemonState()
	live := readLive(hw, st, daemonUp)

	// CPU temperature.
	if live.TempC > 0 {
		outf("CPU:     %d°C\n", live.TempC)
	} else {
		outln("CPU:     N/A")
	}

	// Fan RPM, every fan the device reports, and the mode. The mode is a cached
	// kernel value rather than an EC read, so it is read here either way; it is
	// folded across every readable fan, as the daemon reports it: "custom" only
	// when all of them honour the curve.
	// A device with no fans block has no line: N/A would read as a fault.
	if hw.Fans != nil {
		modeStr := ""
		if mode, mErr := hw.Fans.ReadMode(); mErr == nil {
			modeStr = ", mode: " + mode.String()
		}
		outf("Fans:    %s%s\n", formatRPM(live.RPM), modeStr)
	} else if len(live.RPM) > 0 {
		// A read-only fan source (telemetry.fans): the speed, no mode to name.
		outf("Fans:    %s (firmware curve)\n", formatRPM(live.RPM))
	}

	// Performance profile. platform_profile is never a custom profile name, so
	// the effective profile comes from the daemon when it is running; show the
	// firmware profile underneath it when the two differ.
	// From the get-state above, not a second one.
	profile := readCurrentProfile(hw)
	if st != nil && st.Profile != "" {
		profile = st.Profile
	}
	if hwProf := readCurrentProfile(hw); hwProf != profile && hwProf != "unknown" {
		outf("Profile: %s (platform: %s)\n", profile, hwProf)
	} else {
		outf("Profile: %s\n", profile)
	}

	// Power source, which input supplies it where the device can tell, and
	// what autoswitch would select for it. ACKnown carries the "unknown is not
	// on-battery" distinction: no Mains supply, or a daemon withholding the
	// read, means the line is simply omitted.
	if live.ACKnown {
		note := ""
		if t := autoswitchTarget(st, live.OnAC); t != "" {
			note = " (autoswitch: " + t + ")"
		}
		outf("Power:   %s%s\n", powerSourceText(live.OnAC, live.Charger), note)
	}

	// TDP power limits: the daemon's reading when it is running, since it
	// withholds the read while the EC is not answering (on asus-armoury each
	// limit read is a live ACPI call). A refused read prints N/A.
	// A device with no power block has no line, and the daemon is not asked:
	// the refusal would be logged there as a failed command on every status.
	ecWithheld := false
	if hw.Power != nil {
		tdpShown := false
		// On a firmware profile both paths show its stock row (ReadDisplayed), and
		// the line says so.
		env := powerEnvFor(hw)
		stock := stockRowFor(hw, env, profile)
		stockNote := ""
		switch {
		case stock != "" && env.StockIsDefault:
			stockNote = " (CPU defaults)"
		case stock != "":
			stockNote = " (" + stock + " stock)"
		}
		const firmwareTDP = "TDP:     the firmware's own (not set by voltaire)\n"
		if handled, got, err := api.SendTdpGet(); handled {
			// The daemon refuses EC-backed reads while the EC is not answering;
			// say so once at the end, rather than leaving the N/As unexplained.
			ecWithheld = errors.Is(err, api.ErrECWedged)
			if errors.Is(err, api.ErrLimitsUnknown) {
				outf(firmwareTDP)
				tdpShown = true
			}
			if err == nil {
				tdp := *got
				if sliderStock(hw, env, stock, tdp) == "" {
					stockNote = ""
				}
				outf("TDP:     %s%s\n", tdpSummary(env, tdp), stockNote)
				tdpShown = true
			}
		} else if env.StockIsDefault {
			outf(firmwareTDP)
			tdpShown = true
		} else {
			key := profile
			if stock != "" {
				key = stock
			}
			if tdp, tErr := hw.Power.ReadDisplayed(env, key); tErr == nil {
				outf("TDP:     %s%s\n", tdpSummary(env, tdp), stockNote)
				tdpShown = true
			}
		}
		if !tdpShown {
			outln("TDP:     N/A")
		}
	} else if reason := hw.Missing("power", ""); reason != "" {
		// Declared but not installable from here (ryzen_smu missing): say so,
		// where a device with no power control at all prints nothing.
		outf("TDP:     unavailable (%s)\n", reason)
	}

	// Undervolt (Curve Optimizer). Ask the daemon: module presence until an
	// undervolt write has probed, the probe's cached answer after.
	//
	// status must NOT probe itself: ProbeAvailable writes a CO offset of 0,
	// which is exactly a reset, and the cache that makes that harmless in the
	// daemon does not survive a CLI process — so probing here would silently
	// wipe an active undervolt every time anyone ran `status`. Without a
	// daemon, Present reports only what stat'ing sysfs can prove.
	// CO values have no sysfs readback, so current values need daemon state.
	if st != nil {
		if st.UndervoltAvailable {
			outln("UV:      available (use 'undervolt --get' for current values)")
		}
	} else if !daemonUp && hw.Undervolt != nil && hw.Undervolt.Present() {
		outln("UV:      ryzen_smu loaded (start the daemon to confirm Curve Optimizer support)")
	}

	// Battery: current charge level and charge limit.
	capStr := "N/A"
	if live.Capacity > 0 {
		capStr = fmt.Sprintf("%d%%", live.Capacity)
	}
	limitStr := ""
	if live.Limit > 0 {
		limitStr = fmt.Sprintf(" (limit: %d%%)", live.Limit)
	}
	outf("Battery: %s%s\n", capStr, limitStr)

	if ecWithheld {
		outln("         (the embedded controller is not answering since resume; the daemon")
		outln("          is withholding fan, battery and power readings until it does)")
	}

	// Device data the user or a plugin changed: what it sets is theirs.
	if len(hw.Overrides) > 0 {
		outf("Device:  %s data overridden, at your own risk, by:\n", hw.ID)
		for _, f := range hw.Overrides {
			outf("           %s\n", f)
		}
	}
	return nil
}

// runStatusWatch redraws the status report every interval until interrupted.
//
// Deliberately not a TUI: no alternate screen, no raw mode, no input handling,
// no dependency. It redraws in place by walking the cursor back over the lines
// it printed last time and clearing from there down — so the scrollback above
// is untouched, unlike a full clear, and Ctrl-C leaves the last frame on screen
// where you can still read it. A third party already fills the TUI niche over
// the same socket (ayixiayi/z13-panel); competing with it would be worse than
// pointing at it.
//
// It does not require the daemon. With one running each frame is a get-state
// (no EC reads of its own); without one it reads sysfs, the device handle is
// cached for the process, and one pass costs what the daemon's own 1 Hz
// sampler costs — so refusing without a daemon would be a restriction with
// nothing behind it.
func runStatusWatch(interval time.Duration) error {
	if interval < 100*time.Millisecond {
		return fmt.Errorf("--interval %s is too short; the sensors do not update faster than about 1s", interval)
	}

	// Piped or redirected output gets plain frames with no escape codes: cursor
	// movement written to a file is noise, and someone capturing `status --watch`
	// wants something readable at the end of it.
	tty := false
	if fi, err := os.Stdout.Stat(); err == nil {
		tty = fi.Mode()&os.ModeCharDevice != 0
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	lines := 0
	for {
		var buf bytes.Buffer
		if err := statusReport(&buf); err != nil {
			return err
		}
		frame := buf.String()

		if tty && lines > 0 {
			// Up over the previous frame, then clear from the cursor to the end
			// of the screen. Clearing is what keeps a shorter frame from leaving
			// the tail of a longer one behind — the fields here come and go
			// (Power and UV are omitted when unknown).
			fmt.Printf("\033[%dA\033[J", lines)
		}
		fmt.Print(frame)
		lines = strings.Count(frame, "\n")

		select {
		case <-stop:
			return nil
		case <-ticker.C:
		}
	}
}

func init() {
	statusCmd.Flags().BoolVarP(&statusWatchFlag, "watch", "w", false, "Redraw the status continuously until interrupted")
	// One second matches the daemon's sampler, so a shorter interval would redraw
	// faster than the numbers can change.
	statusCmd.Flags().DurationVar(&statusIntervalFlag, "interval", time.Second, "How often to redraw with --watch")
	rootCmd.AddCommand(statusCmd)
}

// autoswitchTarget is the profile autoswitch selects for the source, from the
// get-state status already made; "" when off, unset or with no daemon.
func autoswitchTarget(st *api.State, onAC bool) string {
	if st == nil {
		return ""
	}
	return st.Autoswitch.Target(onAC)
}
