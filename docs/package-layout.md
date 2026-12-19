# Package layout

File-by-file map of the repository (moved out of CLAUDE.md, 2026-11-26).

```
api/                         Public client API submodule (github.com/voltaire-app/voltaire/api/v2)
  go.mod                     Separate module; stdlib only; importable by voltaire-gui and external tools
  types.go                   State, LightingState, FanCurvePoint, FanCurveState, TDPState, UndervoltState,
                             CustomProfile, AutoswitchState; IsCustomProfile/InCustomProfile/ActiveCustomProfile;
                             TelemetrySample, TDPLimits; the kernel/reserved/stock profile-name tests
  device.go                  DeviceInfo + section types — the device-get capability/limits document
  protocol.go                the wire: Cmd* command names (the daemon's table and the protocol page
                             are held to them), Request/Response, PluginStatus, GamepadEvent, the
                             *Reading replies, ECWedgedMessage
  client.go                  SocketPath(s), Send*, Subscribe; ErrUnknownCommand, ErrECWedged
  intercept.go               InterceptGamepad: the gamepad-intercept stream
  events.go                  event names (gui-toggle, gui-open-full, power-source, state-changed)
  profilename.go             ValidateProfileName, MaxProfileNameLen — the one copy of the name rules
  example_test.go            testable examples for the Send* functions and Subscribe
  plugin/                    the plugin SDK (api/v2/plugin), same module: plugin.go (Plugin, the
                             per-class handler interfaces, Serve/ServeIO), types.go (the hello
                             description and op values, mirroring the driver contract), wire.go
                             (the line protocol over stdin/stdout: ops, codes)
main.go                      entry point (voltaire CLI/daemon)
voltaire-gui/                entry point for the GUI binary (built to voltaire-gui/voltaire-gui
  main.go                    locally — a root dir and a root binary cannot share the name);
                             runs theme.MigrateFromZ13gui() before anything reads config
cmd/                         Cobra subcommands
  root.go                    root command (Version from internal/version), dryRunFlag, deviceFlag,
                             noButtonFlag, noSleepReleaseFlag
  hardware.go                how the CLI reaches the assembled device: readLive/daemonState (EC
                             readings come from the daemon while it is up), liveFanCurve
  lighting.go                shared lighting flag parsing (parseLightingBrightness: names or 0..max)
  tuning.go                  tuning --reset (fan curve + power limits + CO in one ordered operation)
  legacyname.go              warnIfLegacyName: stderr notice when invoked as z13ctl
  live_test.go               the ecWedged gate on status/fancurve --get (negative control run)
  apply.go                   apply lighting effect
  brightness.go              set brightness only
  daemon.go                  start the daemon (voltaire daemon)
  list.go                    list hidraw devices
  off.go                     turn lighting off
  profile.go                 get/set profile; create/save-as/delete/list custom profiles
  autoswitch.go              configure the AC/battery profile pair
  batterylimit.go            get/set battery charge limit (power_supply sysfs)
  bootsound.go               get/set POST boot sound (asus-armoury firmware-attributes)
  paneloverdrive.go          get/set panel refresh overdrive (asus-armoury firmware-attributes)
  feature.go                 generic firmware-toggle access by id (--list/--get/--set id=value)
  fancurve.go                get/set/reset custom fan curves (hwmon sysfs); --preset/--list-presets
                             resolve a named device curve into the same --set path
  cpuboost.go                get/set cpufreq boost clocks
  rumble.go                  get/set the controller's vibration strength (hid-oxp)
  button.go                  which hardware button opens voltaire (--list/--get/--set via the daemon)
  tdp.go                     get/set/reset TDP power limits (asus-armoury PPT, asus-nb-wmi fallback)
  undervolt.go               get/set/reset CPU Curve Optimizer offsets via ryzen_smu
  status.go                  display system status (temperature, fans, profile, TDP, battery)
  plugins.go                 plugins list/status/check (+ the hidden report setup runs as the user)
  reload.go                  reload: the daemon takes up changed device files and plugins
  setup.go                   setup: finds the machine, writes the rules + boot unit, runs
                             udevadm/systemctl, --remove, --machine, --generic-tdp (the
                             SMU mailbox grant for generic-amd's table CPUs); the grants
                             are internal/perms'
  setup_inputplumber.go      setup --inputplumber-passthrough: whether the user opted in,
                             the plan printed, InputPlumber restarted after a change
  setup_plugins.go           the plugins' [[perms]] setup grants; a user's only on --user-plugins
  setup_test.go              setup's orchestration (seams: commands, root, DMI, the passes)
                             and the packaging that runs it; setup_generictdp_test.go and
                             setup_plugins_test.go cover those two grants
  docs_test.go               every command and flag is on the site's commands page
  undervolt_test.go          --set parse rejections (CLI/daemon parity; no SMU access)
  autoswitch_test.go         flag-combination rejections; profile-name parity; --profile guards
  feature_test.go / tdp_test.go / lighting_test.go / legacyname_test.go
internal/
  aura/                      Aura HID protocol implementation
    aura.go                  Writer interface + Init/SetPower/SetBrightness/SetMode/Apply/TurnOff;
                             MaxBrightness; Apply takes the zone bytes (device data)
    modes.go                 Mode and Speed constants, the Modes table (which inputs each mode's
                             packet carries) and SpeedNames, ModeFromString/SpeedFromString
    colors.go                the named color table and color parsing (CLI flags and state alike)
  cli/                       pure presentation remainder — NOT hardware access.
                             M1 moved everything that touches sysfs out of here;
                             see "Where the hardware code lives" below.
    doc.go                   package doc file only
    colors.go                ColorDisplay/PrintColorList over aura's named table
    parse.go                 ParseColor (fan curves: safety.ParseFanCurve; TDP: safety.TDPStateFor)
    dryrun.go                DryRunApply, DryRunOff, DryRunBrightness, DryRunProfile, DryRunProfileCreate/Save/Delete/Edit,
                             DryRunAutoswitch, DryRunBatteryLimit, DryRunFeature, DryRunCPUBoost, DryRunRumble,
                             DryRunFanCurve, DryRunFanCurveReset, DryRunTdp, DryRunTdpReset, DryRunTuningReset,
                             DryRunUndervolt, DryRunUndervoltReset
  daemon/                    long-running daemon (socket server, state, button watcher)
    daemon.go                Package doc, Daemon struct, Options, Run(), getListeners() (socket activation)
    state.go                 XDG state file persistence (uses api.State/api.LightingState)
    button.go                button watcher + pure pressTick seam: every press of the chosen
                             button emits gui-toggle, a second within [50ms, 400ms] also emits
                             gui-open-full; drawerButton/resolveDrawerButton + button-set
    button_test.go           pressTick decision table (no evdev device, no clock)
    drawerbutton_test.go     the choice: resolution, button-set, the press filter, wire keys
    hotplug.go               detachable-keyboard reattach watcher (polls sysfs, reopens HID + restores lighting)
    inputplumber.go          the InputPlumber button route: keeps voltaire's mapping in the
                             profile of the composite device holding the chosen button's
                             node (pure ipTarget/ipReconcile over an ipClient), pressRoute
    reconcile.go             custom fan curve / high-TDP floor watcher; pure reconcileTick seam + reconcileOnce;
                             stands down while d.suspending, with a tick-counted staleness ceiling
    policywatch.go           poll(POLLPRI) on the attributes the profile driver names (driver.PolicyWriteNotifier):
                             reports every profile write and fan release, same-value ones included, to the
                             reconcile watcher (z13ctl issue #22)
    profile.go               applyProfileLocked/applyCustomHW/applyStockHW, edit-target resolution,
                             profile create/save/delete/list handlers
    powersource.go           AC/battery autoswitch watcher; pure powerTick seam + powerSourceOnce;
                             UPower nudge + sysfs poll; autoswitchTarget for the Run() startup case
    powersource_test.go      powerTick decision table, settle window, charger flap (no hardware)
    reconcile_test.go        reconcileTick decision table (no hardware) + reconcileOnce race guard +
                             the suspend gate and its ceiling
    server.go                JSON request handler; handleConn(), dispatch(), the command table (each entry
                             says whether it reaches the EC), command handlers, restoreStockPPT(), effectiveProfile()
    hub.go                   event subscribers, each with the events it asked for
    deviceinfo.go            device-get capability document (pure deviceInfoFor) + feature/feature-get handlers
    features.go              tunable toggles a custom profile carries: feature --profile, feature-reset,
                             applied while the profile runs and handed back when none carries them
    chargeonce.go            batterylimit-full-once: the limit lifted until the pack is full, then put back
    rumble.go                controller vibration (rumble/rumble-get), replayed at startup and on resume
    intercept.go             gamepad-intercept: InputPlumber's intercept mode for as long as a client holds it,
                             restored from $XDG_RUNTIME_DIR/voltaire/intercept.json after a crash
    plugins.go               the plugin host's callbacks (make safe when a fan plugin goes, re-apply when
                             it returns) + plugin-status
    reload.go                reload (command, SIGHUP, the file watch): check the new files load, hand back
                             departing plugins' values, re-exec in place keeping the sockets
    session.go               re-assembly when Gaming Mode starts or ends (device.YieldToSteam)
    deviceundervolt.go       a slider device's undervolt setting (State.DeviceUndervolt): bare
                             undervolt set/reset, apply where no profile carries an offset
    telemetry.go             1 Hz sampler → telemetryring; pure telemetryTick seam (stands down while
                             suspending, for a different reason than the other watchers — see below);
                             telemetry-history handler; history() substitutes an empty ring
    telemetry_test.go        telemetryTick decision table + the stand-down through sampleOnce +
                             the history handler's window and defaults
    server_test.go           request validation + dispatch routing (no hardware access)
    state_test.go            state persistence: round-trip, corrupt-file preservation, temp cleanup,
                             legacy migration, reserved-name sanitisation
    clone_test.go            cloneState deep-copy (incl. CustomProfiles), saveState race regression,
                             broadcast wire shape, withLegacyProjection
    resume.go                DBus logind PrepareForSleep watcher; logind delay inhibitor; pure sleepTick seam;
                             on sleep turns off lightbar + releases fans to firmware auto (releaseVolatileState)
                             and holds the suspend for the device's settle (releaseHold); on resume restores
                             lighting + volatile state (restoreVolatileState) off the signal loop
                             (sleepCycle), so a re-suspend during the EC wait abandons it
    resume_test.go           sleepTick decision table + the sleep/resume symmetry invariant (no hardware);
                             sleepCycle cancel/join; releaseHold budget arithmetic; settle from device data
    unitlinks.go             removes pre-2.0 user-unit enable symlinks the old packages left behind
    main_test.go / fakes_test.go / writeguard_test.go / astguard_test.go
                             the test harness: testDev's writes refused, fakeDevice/fakeDaemon with an
                             ordered write log, go/ast rules about where a call may appear
    fakehw_test.go           integration test running examples/plugins/fakehw as a real plugin
    profile_test.go / undervolt_gate_test.go / undervolt_reset_test.go / release_guard_test.go /
    toggle_test.go / events_test.go / hotplug_test.go / deviceinfo_test.go / devices_test.go /
    writepaths_test.go / slider_test.go / chargeonce_test.go / intercept_test.go / reload_test.go / …
                             the guards the decision records cite by name
  hid/
    doc.go                   package doc file only
    device.go                Device type, Known (zone name + USB vendor:product, passed in by
                             the caller — the device file's zone table), Write, SetFeature, Close
    scan.go                  FindDevice, ListDevices, HasDevice (all take []Known), sysfs
                             discovery, hasAuraReport (sysfs report_descriptor, ioctl fallback)
    export_test.go           test-only exports: NewTestDevice, NewTestDeviceAnon,
                             UeventToDevPath, DeviceNameFromUevent, HasDeviceGlob,
                             DescriptorHasAuraReport
  wakeup/                    the wake report the resume watcher logs: wakeup-source and
                             SCI/GPE counters snapshotted before a suspend (Take), diffed
                             after it (Diff → Report.Log); read-only, safe while wedged
  perms/                     what `voltaire setup` grants on one machine: For(device file)
                             → Grants (grants.go), rendered as the udev rules (udev.go: Rules),
                             the boot pass (apply.go: Apply/Revert) and the boot unit (unit.go:
                             Unit); guards.go is what every grant must pass before root acts
                             on it; plugins.go maps a plugin's [[perms]] onto the same kinds;
                             testdata/ holds one rules golden per device file
  plugin/                    what is installed as a plugin: the manifest (plugin.toml,
                             Load/Parse/Validate), Discover over the packaged and user
                             directories (user replaces packaged by id), CheckRootTrusted
                             (setup acts only on a root-owned, unwritable tree), and
                             PermSpec, the closed [[perms]] vocabulary; Fingerprint, what the
                             daemon's reload watch compares; starts nothing
  plughost/                  runs plugins for the daemon (only; host.go, instance.go): one child process each,
                             newline JSON over its pipes, per-op deadlines (timeouts.go; a
                             miss takes it down), restarts with backoff and OnDown/OnRestart,
                             CapDeadlines for sleep; Host is device.PluginProvider and
                             adaptors.go has one driver per class (Remote marks them);
                             mirror_test.go holds the protocol to the driver contract
  session/                   whether the session is Steam Gaming Mode (logind)
  version/                   Version var — one -X ldflag serves both binaries
                             (— device abstraction, M0–M2 —)
  driver/                    the per-hardware-class interfaces the daemon and CLI program
                             against (Fans, Power, Profile, Lighting, Buttons, …) +
                             driver.PowerEnvelope; device support is implementations
                             selected by data, not calls into one machine's sysfs layout.
                             doc.go is the driver contract
  device/                    assembles a Device (per-class driver fields, nil where the
                             machine has no such capability) from the device file this
                             machine matches
    config.go                the devices/*.toml schema and its validation
    device.go                Device, Assemble/AssembleWith/AssembleForSession, YieldToSteam, Identity
    match.go                 machine identity (DMI vendor/product, CPU vendor) and matching: an
                             ordinary file by DMI, a fallback file (generic-amd) by CPU vendor
    load.go                  the Catalog: embedded files, then plugins', then the user's
                             (add a machine, replace one by id, or overlay it)
    overlay.go               [device] extends: an overlay merged onto its base's TOML before decoding
    registry.go              method name → factory registries the drivers fill from init()
    plugins.go               PluginProvider, the seam "plugin:<id>" methods reach the plugin host through
    toggles.go               several Toggles drivers (core + plugin features) served as one
    devices/                 device data, one file per machine family: asus-rog-flow-z13-2025,
                             asus-rog-ally, asus-rog-ally-x, asus-rog-xbox-ally,
                             asus-rog-xbox-ally-x, onexplayer-x2-mini-pro, generic-amd (the
                             fallback). Schema: config.go; documented key by key in
                             website/docs/dev/device-files.md
  devicefixture/             a synthetic second device (TOML + the document the daemon
                             produces from it) for tests of the capability-absence rules
  drivers/
    (split by vendor/subsystem on 2026-11-15 — was one asusz13/ package; method
     names in device files unchanged. No driver package imports another: the
     couplings are injected in register/.)
    asus/                    ASUS firmware interfaces, shared by every asus-wmi/asus-armoury
                             machine; doc.go says what is data vs code
      drivers.go             fanController, powerLimiter, toggles; ThrottlePolicyPath
      fan.go                 hwmon discovery; channels, points and fans enumerated from attribute
                             names; curve read/write (every channel), RPM, mode control,
                             SetAllFansFullSpeed, VerifyFanCurveActive
      tdp.go                 PPT interface choice (asus-armoury, else asus-nb-wmi) and I/O: ReadAllPPT,
                             SetTDPState (clamps into armoury's range), PlanTDPWrites; the envelope
                             overlay; which limits exist (presentLimits) and their wording
                             (pptLimitText, completeLimits)
      armoury.go             boot sound / panel overdrive helpers, charge_mode (ReadCharger,
                             ChargerFromArmoury), pending_reboot
      export.go              what the dry run needs to spell out an exact write; no I/O
      paths.go / main_test.go / sysfs_fake_test.go   its own roots, guard and fake tree
      fan_sysfs_test.go / fan_enum_test.go / tdp_test.go / ppt_test.go / toggles_test.go
    amd/                     AMD silicon
      smu.go                 SMU sysfs mailbox: SMUAvailable, SMUProbeUndervolt, SendSMUCommand
      undervolt.go           Curve Optimizer: SetCurveOptimizer, ResetCurveOptimizer, CurveOptimizerCommand;
                             the per-CPU command table (coPlatforms, from ryzenadj)
      undervolter.go         driver.Undervolter (NewUndervolter) + Text(): the CO's wording
      power.go               the "amd-smu" power method: STAPM, fast and slow PPT over the MP1
                             mailbox (ryzenadj's messages), per-source envelopes (OXP X2 Mini Pro)
      cputable.go            per-CPU power ranges for the "amd-smu-cpu" method (generic-amd's
                             opt-in TDP): CPUClassFor, CPUModelName
      powercap.go            the "amdgpu-power-cap" method: slow/fast PPT through amdgpu's hwmon
                             on Van Gogh-class APUs (the ROG Xbox Ally), only where both labels say so
      pmtable.go             pure pm_table parser (per-version layout); nothing reads the table —
                             fixtures under load in testdata/
      gpu.go                 amdgpu, all from one card: edge temp and sclk (its own hwmon, by
                             label), busy %, VRAM carveout, and the pure gpu_metrics parser
                             (per-revision offset table, 2.0–3.0); GPUSource adapter
      npu.go                 amdxdna NPU power/util/clock over DRM ioctls; queried only
                             while runtime_status reads active (opening it resumes the NPU); NPUSource
      k10temp.go             APU temperature (ReadAPUTemperature)
      doc.go / io.go / export.go   package doc, sysfsio aliases, dry-run windows
      paths.go / main_test.go / sysfs_fake_test.go   its own roots, guard, fake tree + fakeSMU
    linux/                   generic Linux interfaces
      profile.go             platform_profile: FindProfilePath, SetProfile (+ PPD sync via ppdRunner)
      drivers.go             profileController (extra policy paths injected), battery
                             (ChargerFunc injected), cpuBoost, and the telemetry composer
                             (TelemetrySources{Temp, GPU, NPU} injected); RPM is the daemon's
      power.go               FindACOnlinePath, OnACPower (Mains-only discovery), battery threshold,
                             health, capacity, ReadChargerFromSupplies
      rapl.go                powercap package-energy counter (read-only grant) + battery
                             flow, state and the Wh energy pair from power_supply
                             (power_now, or current x voltage; energy_now, or charge x voltage)
      cpu.go                 procfs/cpufreq: jiffie counters, average core clock, memory,
                             and the global boost switch (read/write/verify)
      net.go                 /proc/net/dev byte counters, summed over physical interfaces
                             only (a /sys/class/net/*/device link) so tunnels never double-count
      fanrpm.go              read-only fan RPM from an hwmon by name (telemetry.fans; the OXP's oxp_ec)
      doc.go / io.go / export.go   package doc, sysfsio aliases, dry-run windows
      paths.go / main_test.go / sysfs_fake_test.go   its own roots, guard and fake tree
    internal/sysfsio/        path-parameterised read/write/find-hwmon helpers the three share
    register/                blank-import package: method name → factory, and the one place
                             drivers from different packages meet (charger, policy paths,
                             telemetry sources). docs_test.go holds the developer guide's
                             drift guards (the device-file example assembles; every schema
                             key is documented; every device has a compatibility page);
                             repopath_test.go refuses the pre-move module paths;
                             genericamd_test.go covers generic-amd's opt-in TDP;
                             claudemd_test.go checks the names CLAUDE.md cites exist
    aurahid/                 driver.Lighting over the Aura HID protocol ("aura-hid")
    evdevkey/                driver.Buttons over one key ("evdev-key") or a chord of keys
                             ("evdev-chord") on an evdev node, found by name and optionally
                             USB interface (NodeUSB); read-only, never grabbed, and
                             refuses a typing keyboard unless keyboard_node opts it in
    hidrawbtn/               driver.Buttons over vendor HID report bytes ("hidraw-report",
                             `match` pairs; the Ally's buttons, the OXP's Home); refuses a
                             keyboard interface by its report descriptor
    hidoxp/                  driver.Rumble over hid-oxp's rumble_intensity (the OneXPlayer
                             controller's vibration strength; range from rumble_intensity_range)
    inputplumber/            the InputPlumber route: pure profile merge (SetMapping, YAML),
                             a DBus client (composite devices, Get/LoadProfile, change
                             signals) and the driver.Buttons for voltaire_<id> InputEvents;
                             override.go: the opt-in device-config override that passes the
                             lighting interface through (edit, check, DMI match, plan)
  safety/                    the thermal-safety rules between handlers and drivers, pure and
                             parameterized by driver.PowerEnvelope
    safety.go                pure rules: FanCurveForTDP, FloorPWMAt, FloorAdjustsCurve,
                             CheckCurveAgainstTDP, CheckFanFloorReleaseAt
    limits.go                the ranges: ResolveTDP (shared CLI/daemon validation; raises PL2/PL3 to
                             their minimums), EffectiveTDP, CacheStale, PL1/PL2/PL3Range, TDPStateFor
    curve.go                 what a legal fan curve is: ParseFanCurve (CLI and daemon) and CheckCurve
                             (also the device file's presets and floor curve)
    engine.go                Engine{Fans, Power} — the only path to a PPT write:
                             ApplyTDPSafely, ReleaseTDP, Read, ReadEffective, RestoreStock,
                             CheckFanFloorRelease, Envelope. Device carries the Engine, not
                             the raw driver.PowerLimiter, so the floor cannot be bypassed.
  controls/                  M4: which drawer sections exist, what each needs from the device,
                             and their order — Resolve(gui.toml, device) + Layout (headings and
                             separators). Pure; internal/gui holds only ID→builder.
  mainwin/                   M4: the full window's page list (Dashboard, Profiles, Settings), its
                             window controls (Controls(hosted))
                             and opening geometry — Resolve(device)
                             over the same capabilities controls uses (SupportsAll, so the two
                             cannot disagree) + Fit(screen), which clamps each axis independently.
                             Pure; internal/gui holds only tab ID→view.
  telemetryring/             M4: the daemon's bounded sample history — fixed-capacity ring,
                             copy-in/copy-out, Since(now, d) window. Pure; the one package
                             that carries its own lock, and says why.
                             (— voltaire-gui, merged from z13gui at 2.0 —)
  gui/                       GTK4 overlay drawer: Window, state sync, widgets, theming.
                             The cgo island — excluded from make test/race/cover, except
                             gamepad/ and its hidblocker/, which are cgo-free (see Testing)
    layershell/              Wayland layer-shell backend (KDE, Hyprland, Sway)
    overlay/                 fullscreen click-through backend for compositors without
                             layer-shell — GNOME/Mutter above all
    gamescope/               X11 overlay backend for Steam Gaming Mode
    gamepad/                 evdev gamepad reader → normalized Actions (visible-only dispatch)
      hidblocker/            BPF LSM blocker keeping games from seeing the pad while open
    fonts/                   embedded Inter + fontconfig registration (see NOTICE)
  buttonpref/                which surface the hardware button opens: one value
                             (what a *single* press raises), its parse and its labels
    chooser.go               which button opens voltaire: Choices, Drawer (the daemon's
                             resolved answer), the Settings row's text
  theme/                     theme definitions, config persistence, CSS generation — pure Go
    migrate.go               ~/.config/z13gui → ~/.config/voltaire first-run copy shim
    css.go                   BuildThemeCSS — emits every token twice (@z13-* and
                             @voltaire-*) through 2.x
  apiresult/                 turns api's (handled, err) pair into one error; ErrNotRunning
  limits/                    TDP + fan-curve rules the drawer needs so it never offers a
                             state the daemon would refuse (the testable half of the
                             custom view — gui/customview.go and gui/fancurve.go)
  lighting/                  the drawer's RGB rules: mode from state, controls per mode
  display/                   the screen's refresh rate: kscreen-doctor JSON → outputs,
                             Rates (the rates at the *current* resolution, deduped by
                             rounded label, highest first), Primary, Apply. The one GUI
                             control that does not go through the daemon — see the entry
                             below and the package doc. Pure but for Query/Apply, which
                             go through an exec seam tests replace
    pref.go                  the rate to select on each power source: Prefs{Enabled,AC,
                             Battery} with For (applier) vs Rate (chooser), ParseEnabled/
                             ParsePref/Format* (hertz, never a mode id), DefaultPrefs +
                             WithDefaults (what the switch fills in), PrefOptions, Match
                             (exact on the rounded rate; no nearest-neighbour) and
                             PrefNote — the two cautions the controls cannot show
  audio/                     the GUI's volume slider: wpctl on @DEFAULT_AUDIO_SINK@, pactl
                             fallback; pure reply parsing, exec seam. Session-owned, like display
  settingsui/                the full window's Settings page: which firmware-toggle rows a
                             device offers (from the document, never a written list), each
                             row's value from State.Features — absent means *unknown*, not
                             off — and which kind of nothing an empty page is
  profileui/                 the drawer's profile rules: list rows + affordances, live-vs-stored
                             edit planning (PlanEdit/ForEditor), name pre-checks, autoswitch
                             target options, power-source label
    commit.go                the window's one-commit labels: CommitLabel, UnsavedSummary
    battery.go               the battery card's headline: level, rate, and the
                             time-to-limit/full/empty estimate off the Wh pair
    editor.go                which editor cards a device gets (SectionsFor), the hints
                             naming what a custom profile holds, the undervolt note and
                             readout, the header line
  colorconv/                 RRGGBB ⇄ HSL for the colour picker (separate so it is testable)
  focusgrid/                 D-pad focus navigation over rows/columns/sections
  keyrepeat/                 which held direction owns the gamepad auto-repeat
  panelgeom/                 panel rectangle, edge, slide animation, multi-monitor neighbour test
  popupgeom/                 in-surface popup placement: below/above/shortened, always in bounds
  telemetryplot/             M4: the dashboard's series shaping — Build(samples, now, window,
                             maxGap) → time-placed points, gap-broken segments, per-kind shared
                             axis, Groups/Shape. Pure; internal/gui only strokes the result
    header.go                per-card heading and live readout (HeaderTitle/HeaderValue/FormatValue)
    placeholder.go           the framed, trace-less loading cards + which kinds a device's
                             declarations justify framing at all
    span.go                  the history windows a dashboard offers (Spans/Offered, filtered
                             against what the device retains) and how often each is worth
                             redrawing (RefreshInterval — cost must not grow with the window)
  uiscale/                   UI scale factor for gamescope, where GTK cannot be asked
  togglegate/                debounce window for the toggle signal
  coalesce/                  runs the GUI's state refresh at most once at a time, folding the
                             requests that arrive meanwhile into one more run
  dismiss/                   what a "put it away" gesture (gamepad B, the button) closes first
  startup/                   pre-GTK process startup: argument scan + log filtering
                             (— tools —)
  tools/changelog/           `go run ./internal/tools/changelog check|notes|release`: checks
                             CHANGELOG.md (make test runs it), prints a release's notes,
                             releases the Unreleased section; used by scripts/release.sh and
                             release.yml
contrib/
  systemd/user/
    voltaire.socket          systemd user socket unit (socket activation; TWO ListenStream
                             lines — %t/voltaire/voltaire.sock + the pre-rename
                             %t/z13ctl/z13ctl.sock, served through all of 2.x)
    voltaire.service         systemd user service unit (Type=notify, Restart=on-failure)
    voltaire-gui.service     user service for the drawer (frozen-pid watchdog marker)
  udev/                      99-voltaire-gamepad.rules (uaccess for any controller; the
                             only packaged rules file — setup writes 99-voltaire.rules)
  nfpm/                      package scripts: postinstall/preremove/postremove for the one
                             voltaire package (both binaries; each migrates the pre-rename units)
  aur/                       single voltaire-bin PKGBUILD (both binaries) + its
                             .install; release.yml patches the placeholders and pushes
                             on tag. provides/conflicts cover all four old names;
                             replaces=() is inert on AUR but declared anyway.
                             The retirement runbook for the old AUR packages is
                             .claude/plans/voltaire-aur-playbook.md (Jeff executes).
  voltaire-gui.desktop       desktop entry
examples/themes/             shipped theme TOMLs (catppuccin, gruvbox, nord, rog-*, …)
examples/plugins/fakehw/     an example plugin over plain files; the daemon's plugin integration
                             test runs it
examples/plugins/gpu-perf/   the plugin guide's feature-plugin walkthrough, whole, with tests
examples/plugins/ec-fans/    the plugin guide's capability-plugin walkthrough (fans), with tests
examples/drivers/intel/      the driver guide's worked example (never registered), with tests;
                             register/examples_test.go keeps the guides' copies identical
scripts/
  release.sh                 make release-api / release-prep: preflight, api tag, changelog
                             release, build against the published api, commit, tag (no push)
  check-dist.sh              checks dist/ after a goreleaser run (make snapshot, CI, release.yml):
                             the tarball and each package carry what an install needs
.github/
  workflows/                 ci.yml (tests, race, cover, tidy; build, gofmt, lint, snapshot +
                             check-dist), release.yml (tag → goreleaser → AUR), docs.yml (Pages)
  ISSUE_TEMPLATE/            issue forms: bug report, new machine support, feature request
  pull_request_template.md
docs/                        maintainer material, not on the site: decisions/ (the decision
                             records), releasing.md, smoke-z13.md, history.md, this file
CHANGELOG.md                 Keep a Changelog; user-visible changes go under [Unreleased]
AGENTS.md / CONTRIBUTING.md  the PR rules (coding agents / people); the full guide is the site's
website/                     the docs site (VitePress; see Documentation)
  docs/                      page sources (.md); dev/api-go.md is generated
    .vitepress/config.mts    site config: base /voltaire/, cleanUrls, sidebar (the table of contents)
    .vitepress/anchors.ts    post-build #fragment check (VitePress checks pages only)
```

