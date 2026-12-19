# Changelog

All notable changes to voltaire are recorded here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project uses
[Semantic Versioning](https://semver.org/spec/v2.0.0.html). The Go client
library (`api/`) is versioned on its own (`api/vX.Y.Z` tags); its changes are
noted in the release that ships them.

Before 2.0 the project was z13ctl. The GUI, z13gui, kept its own releases
until it merged in at 2.0: see
[its release history](https://github.com/dahui/z13gui/releases).

## [Unreleased]

The 2.0 release. z13ctl and z13gui become one project, voltaire, and it
supports more than the ROG Flow Z13.
[Upgrading from z13ctl](https://voltaire-app.github.io/voltaire/migrating-from-z13ctl)
covers what carries over.

### Added

- Support for the ASUS ROG Xbox Ally X and the OneXPlayer X2 Mini Pro, and
  untested support for the ASUS ROG Ally, ROG Ally X and ROG Xbox Ally, built
  from what the kernel, Handheld Daemon and G-Helper know about them.
- Generic support for AMD machines with no device file of their own: the
  firmware's power profiles, CPU boost, battery readings and monitoring. Power
  limits are available on opt-in, with `sudo voltaire setup --generic-tdp`, for
  the processors in voltaire's table.
- The full window, opened by a double press of the hardware button or the
  drawer's expand button, with three pages: a Dashboard of live charts
  (temperatures, power, clocks, fans, battery and network, up to an hour of
  history) beside the live controls; Profiles, the custom profile editor; and
  Settings, for firmware switches, the drawer layout and voltaire's own
  preferences. It works in Steam Gaming Mode too.
- The drawer can be rearranged (which controls it shows, in what order) and
  moved to the left edge of the screen.
- Fan curve presets taken from the firmware's own curves, and a dot on the
  fan curve editor showing where the fans are on the curve now.
- A refresh rate control that can follow the power source (KDE Plasma).
- `voltaire cpuboost` and a CPU boost switch in the GUI.
- A one-time charge to full that leaves the saved charge limit in place.
- `voltaire button`: choose which of the machine's hardware buttons opens
  voltaire, and which surface a single or double press opens.
- InputPlumber support: buttons and the controller reach voltaire through
  InputPlumber where it manages them, and
  `sudo voltaire setup --inputplumber-passthrough` makes the Ally family's
  joystick lighting reachable under it.
- `voltaire rumble`: the controller's vibration strength.
- On the Ally family, Steam sets the power limits and charge limit in Gaming
  Mode, and voltaire leaves them to it there.
- Plugins: separate programs that add drivers or controls (choices, ranges and
  read-only values, which custom profiles can carry), over a versioned
  protocol with a Go SDK (`api/plugin`). `voltaire plugins list|status|check`
  inspects them, `sudo voltaire setup --user-plugins` grants what a user's
  plugins ask for, and `voltaire reload` (or a change on disk) has the daemon
  take them up without dropping clients.
- Device files can be overridden or extended from `~/.config/voltaire/devices`;
  the kernel's bounds still win.
- `voltaire feature` gets and sets firmware switches and plugin controls by id.
- `voltaire tuning --reset` clears the fan curve, power limits and undervolt
  together and returns to the default firmware profile.
- `voltaire status --watch`, a notice when a firmware change needs a reboot,
  and the charger kind in the battery readout.
- `voltaire daemon --machine <id>` runs a named device file instead of the
  matched one.

### Changed

- The commands are `voltaire` and `voltaire-gui`, shipped together in one
  package (`voltaire-bin` on the AUR, one deb and one rpm). `z13ctl` and
  `z13gui` remain as links that print a reminder on stderr, with unchanged
  output and exit codes, until 3.0.
- Settings live in `~/.local/state/voltaire` and `~/.config/voltaire`. They are
  copied from z13ctl's and z13gui's on first start, and the old files are left
  untouched.
- The daemon socket is `$XDG_RUNTIME_DIR/voltaire/voltaire.sock`, and the
  daemon answers on the old z13ctl socket too until 3.0. The systemd units are
  `voltaire.socket`, `voltaire.service`, `voltaire-gui.service` and
  `voltaire-perms.service`.
- The GUI's environment variables are `VOLTAIRE_GUI_*` (the `Z13GUI_*` names
  still work), its application id is `io.github.voltaire_app.Voltaire`, and
  theme colors are `@voltaire-*` (the `@z13-*` names still work).
- The project lives at `github.com/voltaire-app/voltaire`, with documentation
  at <https://voltaire-app.github.io/voltaire>. The Go client library's module
  is `github.com/voltaire-app/voltaire/api/v2`.
- Every machine is described by a device file, and every limit, range and name
  comes from the kernel first, then the device file. Help text and errors name
  this machine's values, not the Z13's.
- Several custom profiles can be kept at once, and autoswitch can pick any of
  them. The drawer has a profile picker; profiles are edited in the full
  window.
- CPU boost is written per CPU policy, so power-profiles-daemon no longer
  overrides it on a profile change.
- A machine with no device file and no AMD processor is refused at startup
  (exit status 78, which the systemd unit does not restart on) instead of
  running as a Z13.

### Security

- `voltaire setup` grants only what this machine's device file declares,
  records what it granted, and takes back anything a later run no longer
  grants; `setup --remove` restores the previous permissions. The packages run
  setup instead of shipping fixed udev rules. No button grant can reach a
  typing keyboard.

## [1.4.5] - 2026-12-18

### Fixed

- `z13ctl-perms.service` no longer fails at boot when a file it grants is missing on that machine; previously a failed step skipped every later grant, so on kernels without the `asus-nb-wmi` power-limit files `z13ctl undervolt` failed with "permission denied" after every reboot (#34). A real failure to change a permission still fails the unit; setup-based installs need `sudo z13ctl setup` re-run to pick up the fixed unit.

## [1.4.4] - 2026-11-27

### Changed

- The "no Aura devices found" errors now point at `sudo z13ctl setup` instead of suggesting a vendor-wide udev rule.

### Security

- The lighting permission now grants the setup group access to hidraw interface 0 of the keyboard cover and lightbar only. Every earlier release granted every interface, including the cover's typing and touchpad interface, so any process in that group could read raw keystrokes. Package upgrades and `sudo z13ctl setup` take the old grant back.

## [1.4.3] - 2026-11-16

### Changed

- Building from source now requires Go 1.26 or later; dependencies were updated (`golang.org/x/sys`, `godbus/dbus` 5.2.4, `go-evdev`, `spf13/pflag` 1.1.0). Release binaries and packages are unaffected.

### Fixed

- Turning one lighting zone off (`z13ctl off --device keyboard`) no longer discards that zone's saved mode, colors, speed and brightness, so turning it back on restores its own effect instead of leaving it dark or applying the shared one.
- Building from source works again; `go.sum` was missing the checksum for the api module that 1.4.0 required (#29).

## [1.4.2] - 2026-10-09

### Added

- The daemon logs a wake report after every resume (time slept, time in hardware low-power state, which wakeup sources fired) and notes before each suspend whether it had just written the fans or power limits.

### Fixed

- A machine on a custom fan curve no longer wakes straight back up after suspending: the daemon now waits 3 seconds after handing the fans back to the firmware before letting the suspend proceed (#24).
- A suspend requested while the daemon is still waiting to restore the custom profile after a resume now cancels that restore, so the fans are no longer turned back on as the machine goes to sleep.

## [1.4.1] - 2026-10-09

### Changed

- `tdp --get`, `tdp --set`, `fancurve --set`, `fancurve --reset` and `status` ask the daemon for power limits when it is running instead of reading them directly.

### Fixed

- The daemon no longer reads asus-armoury power limits while the embedded controller is unresponsive after resume, since each read reaches the EC and can hard-lock the machine; `tdp --get` is refused and status omits the limits until it recovers.
- TDP control keeps working on `make install` and tarball installs that have not re-run `sudo z13ctl setup` since 1.4.0: z13ctl uses asus-armoury only when it can write to it, and falls back to the old interface otherwise.

## [1.4.0] - 2026-10-09

### Added

- `get-state` reports the accepted power-limit ranges, the safe maximum and the interface in use in a new `tdp_limits` field (api v1.3.0, additive).
- `tdp --get` shows the accepted range and which power-limit interface is in use.

### Changed

- Power limits are set through asus-armoury on kernels that provide it, instead of the deprecated asus-nb-wmi `ppt_*` attributes; older kernels keep the old path. Package installs apply the new permission on upgrade; other installs need `sudo z13ctl setup` re-run.
- On asus-armoury the TDP range comes from the kernel (28–80 W sustained on the GZ302EA) instead of a fixed 5–93 W: values below the sustained minimum are refused, a short or fast limit below its minimum is raised with a notice, and saved profiles outside the range apply at the nearest accepted value.
- The undervolt availability check, which sends the same command as a reset, now runs only when an undervolt is about to be applied rather than on the first status request after every daemon start.
- `undervolt --reset` with nothing applied reports that there is nothing to reset.

### Fixed

- A custom TDP at or below 75 W was silently undone when the fans were handed back to firmware auto, which makes the firmware re-apply its profile limits; the custom limit is now re-written after every fan release (#22).
- A custom TDP now survives other tools writing the platform profile or releasing the fans (power-profiles-daemon on a charger change, Fn+F5, asusctl): the daemon detects these writes and re-applies the limit within two seconds (#22).
- Quiet and balanced no longer run at higher boost limits than the firmware's own after a profile switch or daemon start.
- Curve Optimizer resets are no longer sent to the CPU when no undervolt is applied, removing a suspected cause of a hard lock on machines with `ryzen_smu` loaded.

## [1.3.4] - 2026-10-09

### Fixed

- `z13ctl autoswitch --get` no longer reads the AC adapter state while the embedded controller is unresponsive after resume; it reports the power source as unknown until the EC answers.

## [1.3.3] - 2026-10-09

### Fixed

- A resume that leaves the embedded controller unresponsive no longer hard-locks the machine: the fan curve, power limits and undervolt are held back until the EC answers, while lighting is still restored (#23).
- While the EC is unresponsive, the reconcile watcher, autoswitch and the pre-sleep fan release stand down, and power, fan, profile, battery-limit, boot-sound and panel-overdrive commands are refused with an explanation instead of reaching it.
- The `ppt_*` udev rule no longer logs `failed with exit code 1` at every boot; it skips files that do not exist yet (#25).

## [1.3.2] - 2026-08-28

### Fixed

- Resuming from suspend could hard-lock the machine when the embedded controller came back slowly; the daemon now waits for the EC to answer (up to 20 seconds) before restoring saved state.
- Lighting is restored on resume again; the daemon reopens the keyboard and lightbar devices first, where before every restore after a suspend failed.

## [1.3.1] - 2026-08-07

### Added

- `z13ctl daemon --no-sleep-release` keeps a custom fan curve in force through sleep instead of handing the fans back to the firmware.

### Changed

- A sustained TDP above 75 W no longer replaces your fan curve with the built-in one: each point is raised to the built-in curve's value at that temperature only where it falls below it, and the rest is applied as drawn.
- `fancurve --set` at a sustained TDP above 75 W refuses a curve that dips below the built-in ramp at any point, not only below its 50% bottom.
- The daemon hands the fans back to the firmware before suspending and restores your curve on resume, so the fans spin down while the machine sleeps; a sustained limit above 75 W is lowered first.
- `tdp --set` reports whether your curve was kept as drawn, had points raised, or was replaced by the built-in curve because none was set.

### Fixed

- `tdp --reset`, `fancurve --reset` and `undervolt --reset` while a firmware profile was active silently cleared the saved `custom` profile; they now affect hardware only and leave every saved profile intact.
- Autoswitch no longer loses an AC/battery transition that happens just before the machine suspends.
- The reconcile watcher no longer pins the fans to the high-TDP floor on a custom profile that has no fan curve.
- An undervolt lost because the resume signal never arrived is now re-applied, instead of reported as applied while the CPU ran at stock.
- A firmware profile chosen by autoswitch at daemon startup is now saved to the state file.
- `fancurve --reset` and the pre-sleep release now verify that the kernel actually returned the fans to firmware auto.
- A profile switch whose power-limit write failed part-way no longer releases the fan floor while the limit is still high.
- The reconcile log no longer blames the fans when it was restoring a drifted power limit.
- The release tarball now includes the udev rules file, so a tarball install keeps its sysfs permissions across reboots; re-run `sudo z13ctl setup` after upgrading.
- `go install` and source builds of 1.3.0 failed with `missing go.sum entry`; fixed.

## [1.3.0] - 2026-08-06

### Added

- Named custom profiles, each holding a fan curve, TDP and undervolt, managed with `profile --create`, `--list`, `--save-as` and `--delete`. Existing custom settings are migrated into a profile called `custom` on first start.
- `--profile <name>` on `fancurve`, `tdp` and `undervolt` stores a setting in a profile that is not running without touching hardware.
- `z13ctl autoswitch --ac <profile> --battery <profile>` selects a profile automatically when the charger is plugged in or unplugged (#6); an empty target leaves that side to the desktop's power management.
- `z13ctl status` shows the power source and, with autoswitch on, the profile it selects; the profile line shows the custom profile with its firmware profile underneath.
- New `power-source` and `state-changed` events for socket clients, and `get-state` gains `custom_profiles`, `autoswitch` and `on_ac` (api v1.2.0, additive).

### Changed

- `subscribe` now honors its `events` list; previously every subscriber received every event.
- Selecting a custom profile clears any subsystem it does not set: no fan curve releases the fans, no undervolt resets the Curve Optimizer, no TDP restores the firmware profile's limits.
- Profile names are lowercase, 1–32 characters of `a-z`, `0-9`, `-` and `_`; `quiet`, `balanced` and `performance` are reserved for the firmware profiles.
- `profile --set` rejects an unknown profile name before touching hardware.
- A daemon older than 1.3.0 ignores `--profile` and applies the setting live, so the CLI now checks for support and refuses instead; restart the daemon after upgrading.

### Fixed

- Lowering the TDP from above 75 W left the fans stuck at the 50% floor on a profile with no fan curve of its own.
- A fan curve stored in a profile is now checked against that profile's own power limit, so a profile cannot be saved in a state that is unsafe to activate.
- Autoswitch configured in the first seconds after the daemon starts is no longer ignored until the next plug or unplug.
- `--dry-run profile --set custom` no longer describes a write to `platform_profile` that never happens.

## [1.2.2] - 2026-08-05

### Added

- The daemon watches the kernel's custom fan curve flag every two seconds and re-applies your curve when something else drops it, while the `custom` profile is active (#15).

### Changed

- The fan floor for a sustained TDP above 75 W is now 50% PWM instead of 80%, still reaching 100% at 80 °C; custom curves may go as low as 127 PWM at high TDP.
- The daemon keeps the high-TDP fan floor in force for as long as the power limit is, restoring the floor curve rather than a saved curve that falls below it.

### Fixed

- Custom fan curves silently stopped working after any `platform_profile` write (power-profiles-daemon, Fn+F5, asusctl, tuned); `fancurve --set` now verifies the kernel accepted the curve and fails if it did not (#15).
- z13ctl no longer writes a fan mode to the base `asus` hwmon device, which can disable custom fan curves.
- `z13ctl tdp --help` no longer claims the fans go to full speed above 75 W.

## [1.2.1] - 2026-07-29

### Changed

- Returning to a stock profile writes that profile's power limits explicitly and lowers power before releasing the fans, with or without the daemon.
- `fancurve --reset` and below-floor `fancurve --set` are refused while sustained TDP is above 75 W; `tdp --reset` remains the way out.
- `status` asks the daemon whether undervolting is actually usable rather than only checking that `ryzen_smu` is loaded.
- CLI commands time out after 10 seconds against an unresponsive daemon, and the daemon drops connections that send no request within 30 seconds.
- Streamed events such as `gui-toggle` now carry `"ok":true`, as the protocol documents.

### Fixed

- Custom TDP failed with "permission denied" after a reboot on package installs because the packaged udev rules and `z13ctl-perms.service` lacked the `ppt_*` grants; the packaged rules also lacked the fan-curve grants (#12).
- Switching from a custom TDP to a stock profile left the custom limits in force; stock limits are now restored while the custom values stay saved (#12).
- A custom TDP of exactly 5 W was reported as the stock profile's 52 W.
- Recalling a custom profile above 75 W raised power before the fans; the fan floor is now applied first and the power limit is declined if that fails.
- The fan floor check used cached TDP instead of reading hardware, so it could be skipped.
- Turning a lighting zone off and then setting its brightness broke every later lighting restore; damaged state files are repaired on load, and each zone is restored independently.
- `tdp --reset` left an active undervolt applied.
- A profile switch could report success while writing nothing.
- A corrupt `state.json` is now preserved as `state.json.corrupt` instead of being silently overwritten.
- The daemon could crash when two commands ran at once.
- `--dry-run` output now matches what the commands actually do.
- `undervolt --set` now rejects malformed values such as `"-20 40"` instead of truncating them.
- The Armoury Crate button watcher no longer takes an exclusive grab of its input device, which hid tablet-mode changes and left the detachable keyboard dead after attaching it (#10).
- The button watcher no longer leaks a file descriptor on each retry, and `api.Subscribe`'s cancel function now releases its reader goroutine.

## [1.2.0] - 2026-06-25

### Added

- Keyboard backlight is restored automatically after the keyboard cover is detached and reattached, and on resume, including per-device overrides (#8).

### Changed

- The documentation now recommends z13gui for fan curves, TDP and undervolting.

## [1.1.6] - 2026-04-06

### Fixed

- `z13ctl setup` now grants the permissions needed for the boot sound and panel overdrive settings to persist across reboots.

## [1.1.5] - 2026-03-18

### Fixed

- `z13ctl-perms.service` no longer fails when the `ryzen_smu` module is not loaded.

## [1.1.4] - 2026-03-10

### Fixed

- Panel overdrive is restored on boot.
- The AUR package and documentation now explain how to keep the Armoury Crate button working alongside InputPlumber.

## [1.1.3] - 2026-03-07

### Changed

- The AUR package lists `ryzen_smu` as an optional dependency.

### Fixed

- The lightbar turns off when the system sleeps.
- Undervolting on Strix Halo no longer applies an iGPU Curve Optimizer offset, and z13ctl detects a `ryzen_smu` fork that does not support the platform.

## [1.1.2] - 2026-03-06

### Fixed

- Lighting is restored after sleep and resume. This tag had no published release notes.

## [1.1.1] - 2026-03-06

### Changed

- No user-visible changes from 1.1.0; rebuilt from the merged release branch.

## [1.1.0] - 2026-03-06

### Added

- Custom fan curves with `z13ctl fancurve`, with points given as PWM or percentages.
- Custom power limits with `z13ctl tdp`.
- CPU undervolting (Curve Optimizer) with `z13ctl undervolt` when the `ryzen_smu` kernel module is installed.
- `z13ctl status` command.

### Fixed

- Custom TDP, fan curve and undervolt state are reported and restored correctly when switching between custom values and stock profiles.

## [1.0.3] - 2026-03-04

### Fixed

- Package scripts no longer pass an invalid `--global` flag to `systemctl daemon-reload`.

## [1.0.2] - 2026-03-04

### Fixed

- Corrected the AUR package checksum.

## [1.0.1] - 2026-03-03

### Added

- RPM and deb packages.

### Fixed

- The binary path in the systemd unit file.
- udev rule generation, and packages now run setup after install so the rules take effect.
- AUR package build and publishing.

## [1.0.0] - 2026-02-25

### Added

- Initial release: RGB lighting through the Aura HID protocol, firmware performance profiles, battery charge limit, boot sound and panel overdrive toggles for the 2025 ASUS ROG Flow Z13, with a daemon that persists state and watches the Armoury Crate button.

[Unreleased]: https://github.com/voltaire-app/voltaire/compare/v1.4.5...HEAD
[1.4.5]: https://github.com/voltaire-app/voltaire/compare/v1.4.4...v1.4.5
[1.4.4]: https://github.com/voltaire-app/voltaire/compare/v1.4.3...v1.4.4
[1.4.3]: https://github.com/voltaire-app/voltaire/compare/v1.4.2...v1.4.3
[1.4.2]: https://github.com/voltaire-app/voltaire/compare/v1.4.1...v1.4.2
[1.4.1]: https://github.com/voltaire-app/voltaire/compare/v1.4.0...v1.4.1
[1.4.0]: https://github.com/voltaire-app/voltaire/compare/v1.3.4...v1.4.0
[1.3.4]: https://github.com/voltaire-app/voltaire/compare/v1.3.3...v1.3.4
[1.3.3]: https://github.com/voltaire-app/voltaire/compare/v1.3.2...v1.3.3
[1.3.2]: https://github.com/voltaire-app/voltaire/compare/v1.3.1...v1.3.2
[1.3.1]: https://github.com/voltaire-app/voltaire/compare/v1.3.0...v1.3.1
[1.3.0]: https://github.com/voltaire-app/voltaire/compare/v1.2.2...v1.3.0
[1.2.2]: https://github.com/voltaire-app/voltaire/compare/v1.2.1...v1.2.2
[1.2.1]: https://github.com/voltaire-app/voltaire/compare/v1.2.0...v1.2.1
[1.2.0]: https://github.com/voltaire-app/voltaire/compare/v1.1.6...v1.2.0
[1.1.6]: https://github.com/voltaire-app/voltaire/compare/v1.1.5...v1.1.6
[1.1.5]: https://github.com/voltaire-app/voltaire/compare/v1.1.4...v1.1.5
[1.1.4]: https://github.com/voltaire-app/voltaire/compare/v1.1.3...v1.1.4
[1.1.3]: https://github.com/voltaire-app/voltaire/compare/v1.1.2...v1.1.3
[1.1.2]: https://github.com/voltaire-app/voltaire/compare/v1.1.1...v1.1.2
[1.1.1]: https://github.com/voltaire-app/voltaire/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/voltaire-app/voltaire/compare/v1.0.3...v1.1.0
[1.0.3]: https://github.com/voltaire-app/voltaire/compare/v1.0.2...v1.0.3
[1.0.2]: https://github.com/voltaire-app/voltaire/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/voltaire-app/voltaire/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/voltaire-app/voltaire/releases/tag/v1.0.0
