---
title: Driver reference
description: Every compiled-in driver method — what it drives, the kernel interface it speaks, the device-file keys it reads, what voltaire setup grants it, and which machines use it.
---

# Driver reference

A device file names one **method** per capability block, and the registry
builds that block's driver from it. This page lists every method voltaire
ships. Each entry gives:

- **Interface**: the `internal/driver` interface it implements.
- **Package**: where its code lives under `internal/drivers/`.
- **Talks to**: the kernel interface it reads and writes.
- **Grants**: what `voltaire setup` grants the group so the unprivileged
  daemon can use it.
- **Used by**: the device files that name it today.

For how the pieces fit together, see [Architecture](/dev/architecture). For
every device-file key, see [Device files](/dev/device-files). To add a method,
see [Writing a driver](/dev/writing-a-driver).

## Summary

| Block | Method | Interface | Package | Used by |
|---|---|---|---|---|
| `[fans]` | [`asus-nb-wmi`](#asus-nb-wmi) | `FanController` | `asus` | Z13, the four Allys |
| `[power]` | [`asus-nb-wmi-ppt`](#asus-nb-wmi-ppt) | `PowerLimiter` | `asus` | Z13, Ally, Ally X, Xbox Ally X |
| `[power]` | [`amd-smu`](#amd-smu) | `PowerLimiter` | `amd` | X2 Mini Pro |
| `[power]` | [`amdgpu-power-cap`](#amdgpu-power-cap) | `PowerLimiter` | `amd` | Xbox Ally |
| `[power]` | [`amd-smu-cpu`](#amd-smu-cpu) | `PowerLimiter` | `amd` | generic-amd |
| `[profiles]` | [`platform-profile`](#platform-profile) | `ProfileController` | `linux` | every file |
| `[toggles]` | [`asus-armoury`](#asus-armoury) | `Toggles` | `asus` | Z13, the four Allys |
| `[battery]` | [`power-supply`](#power-supply) | `Battery` | `linux` | every file |
| `[cpu] boost` | [`cpufreq`](#cpufreq) | `CPUBoost` | `linux` | every file |
| `[undervolt]` | [`ryzen-smu-co`](#ryzen-smu-co) | `Undervolter` | `amd` | Z13, X2 Mini Pro |
| `[telemetry]` | [`hwmon-rapl`](#hwmon-rapl) | `Telemetry` | `linux` + `amd` | every file |
| `[lighting]` | [`aura-hid`](#aura-hid) | `Lighting` | `aurahid` | Z13, the four Allys |
| `[[buttons]]` | [`evdev-key`](#evdev-key) | `Buttons` | `evdevkey` | Z13, Ally X, Xbox Ally, Xbox Ally X |
| `[[buttons]]` | [`evdev-chord`](#evdev-chord) | `Buttons` | `evdevkey` | X2 Mini Pro |
| `[[buttons]]` | [`hidraw-report`](#hidraw-report) | `Buttons` | `hidrawbtn` | X2 Mini Pro |
| `[[buttons]]` `inputplumber` key | [InputPlumber route](#inputplumber-route) | `Buttons` | `inputplumber` | Ally X, Xbox Ally, Xbox Ally X, X2 Mini Pro |
| `[rumble]` | [`hid-oxp`](#hid-oxp) | `Rumble` | `hidoxp` | X2 Mini Pro |
| any block but `[cpu]` and `[undervolt]` | [`plugin:<id>`](#plugin) | the block's | `plughost` | none built in |

"The four Allys" are the ROG Ally, ROG Ally X, ROG Xbox Ally and ROG Xbox
Ally X; "every file" includes the `generic-amd` fallback.

A block a device file leaves out is a capability the machine does not have:
no driver, no grant, no control. A method `voltaire setup` has no grant rule
for is an error in `perms.For`, which the tests run against every device
file, so a new method cannot ship without saying what it needs.

## Fans

### `asus-nb-wmi` {#asus-nb-wmi}

The ASUS fan pair: a custom curve per fan, and the fan mode (auto or full
speed).

- **Interface**: `FanController`. The daemon hands it out as `FanCurves`,
  which has no `Release`. Releasing the fans to the firmware resets the power
  limits on these machines, so a release only happens through the safety
  engine, which puts the intended limit back.
- **Talks to**: two hwmon devices created by asus-wmi. `asus_custom_fan_curve`
  holds the curve points (`pwm*_auto_point*_temp`, `pwm*_auto_point*_pwm`) and
  `pwm*_enable`. `asus` holds the fan speeds (`fan*_input`) and the mode.
- **Shape**: the number of fans and curve points is enumerated from the
  kernel. If it doesn't match what `[fans]` declares, the controller refuses
  to write.
- **Writes verify**: every curve write is read back, and a release is checked
  too.
- **Grants**: `pwm*` on `asus_custom_fan_curve`, and `pwm*_enable` on `asus`.
- **Keys**: `[fans]` (`points`, `labels`, presets). The fan floor for high
  power limits lives in `[power]`.
- **Used by**: ROG Flow Z13 (2025) and the four Allys.

## Power limits

### `asus-nb-wmi-ppt` {#asus-nb-wmi-ppt}

The ASUS PPT power limits: sustained (PL1), short-term (PL2) and, where
present, fast (PL3).

- **Interface**: `PowerLimiter`. It also implements `DeviceEnvelope` and
  `WritePlanner`.
- **Talks to**: asus-armoury's `ppt_*/current_value` firmware attributes
  where they exist and are writable. Otherwise it uses asus-nb-wmi's older
  `ppt_*` attributes. It chooses on each call.
- **Ranges**: asus-armoury reports each limit's minimum and maximum, and those
  win over the device file. The device file's ranges are used with
  asus-nb-wmi, and while the embedded controller is not answering
  (`DeviceEnvelope`).
- **Grants**: both attribute sets. They are created late during asus-nb-wmi's
  probe, so the boot pass of `voltaire setup` is the grant that reliably
  lands. The udev rules cover hotplug.
- **Keys**: `[power]`, including `stock_ppt` (each firmware profile's own
  limits) and `yield_in_gaming_mode`.
- **Used by**: ROG Flow Z13 (2025), ROG Ally, ROG Ally X, ROG Xbox Ally X.

The firmware re-applies a profile's own limits after a profile write or a fan
release, and sysfs doesn't change when it does. The profile controller's
[policy-write notifications](#platform-profile) are how the daemon notices
and puts a custom limit back.

### `amd-smu` {#amd-smu}

Generic AMD power limits for machines with no vendor interface: STAPM, slow
PPT and fast PPT sent straight to the SMU.

- **Interface**: `PowerLimiter`. It also implements `WritePlanner`, which
  names each SMU message a dry run would send.
- **Talks to**: the out-of-tree `ryzen_smu` module's mailbox
  (`/sys/kernel/ryzen_smu_drv`). The commands are ryzenadj's. A CPU family
  without a known command is refused before anything is written, and every
  SMU message is serialized.
- **Readback**: none. The SMU has nothing to read back, so the driver reports
  what it wrote, or the firmware's stock row after a power-source change.
  `stock_ppt_battery` gives the battery-side row.
- **Unavailable without the module**: if `ryzen_smu` isn't loaded, the device
  has no power control. `device-get` lists it as unavailable and names the
  module fork the CPU needs.
- **Grants**: `smu_args`, `mp1_smu_cmd` and `rsmu_cmd`. These are plain
  kernel objects with no udev event, so only the boot pass grants them.
- **Keys**: `[power]` with exactly one `stock_ppt` row (the firmware profile
  it runs under), and usually `slider = true`.
- **Used by**: OneXPlayer X2 Mini Pro.

### `amdgpu-power-cap` {#amdgpu-power-cap}

The APU's slow and fast PPT through the amdgpu driver, on Van Gogh-class
APUs (the Steam Deck's, the ROG Xbox Ally's Ryzen Z2 A), the interface
steamos-manager uses there.

- **Interface**: `PowerLimiter`, with `WritePlanner` and `DeviceEnvelope`.
- **Talks to**: `power1_cap` (the slow PPT, the sustained limit here: there
  is no STAPM file) and `power2_cap` (the fast PPT) in the amdgpu hwmon, in
  microwatts. It uses a hwmon only when `power1_label` reads `slowPPT` and
  `power2_label` `fastPPT`, which the kernel writes on these APUs alone; on
  any other amdgpu the same files are `PPT`/`PPT1`, a discrete card's board
  power. Every amdgpu card is checked, not only the first.
- **Bounds**: the device file's, narrowed by `power*_cap_min`/`_max`. The
  kernel's Van Gogh bounds (0–29 W slow, 0–30 W fast) are the same on every
  machine, so they never widen the file's. The fast limit may reach the
  highest stock row's `fppt`.
- **Readback**: both caps. `pl2` reads as `pl1`; there are two limits.
- **Unavailable** where no amdgpu hwmon carries both labels.
- **Grants**: `power1_cap` and `power2_cap` in the hwmon whose `name` is
  `amdgpu` and whose `power1_label` is `slowPPT`, by udev rule.
- **Keys**: `[power]` as for `asus-nb-wmi-ppt`; list `pl1` and `pl3` in
  `[[power.limits]]`.
- **Used by**: ROG Xbox Ally.

### `amd-smu-cpu` {#amd-smu-cpu}

`amd-smu` for a machine voltaire has no device file for: the same SMU
messages, with the limits of the CPU instead of the machine.

- **Interface**: `PowerLimiter`, the `amd-smu` driver itself.
- **Limits**: from a table of known CPUs, matched by cpuinfo's model name
  (`internal/drivers/amd/cputable.go`, Handheld Daemon's ranges). The
  sustained range is the CPU's; the slow and fast limits are held to it too.
  The table's defaults are the stock row of the pinned profile, which is what
  the daemon holds there until a value is set. The Ryzen AI MAX is left out:
  no single range is safe across the machines it ships in.
- **Unavailable** until three things are true, and `device-get` says which is
  missing: the CPU is in the table, `ryzen_smu` is loaded, and the mailbox is
  writable. The last is the administrator's opt-in.
- **Grants**: none from the device file. `setup --generic-tdp` adds the
  mailbox (as `amd-smu`'s), and the grant record carries it, so
  `--generic-tdp=false` or `--remove` takes it back.
- **Keys**: `[power]` with `method`, `slider`, `yield_in_gaming_mode` and
  `[[power.limits]]`; no `tdp_*`, `boot_cache_pl1`, `floor_curve` or stock
  rows (use `amd-smu` to give your own). It needs `[profiles] pin`, the
  profile it holds the limits under.
- **Used by**: generic-amd.

## Profiles

### `platform-profile` {#platform-profile}

The firmware's performance profiles, through the kernel's generic interface.

- **Interface**: `ProfileController`. It also implements
  `PolicyWriteNotifier` when the firmware needs one.
- **Talks to**: `/sys/class/platform-profile/*/profile`. The names offered are
  the kernel's `choices`, filtered and ordered by `names` in the device file.
  A fallback file may leave `names` out and offer the kernel's list as it
  stands; where there is none, the capability is unavailable.
  power-profiles-daemon is kept in step through `powerprofilesctl` when it is
  running.
- **Policy-write notifications**: with `handler = "asus-wmi"`, the registry
  adds asus-wmi's `throttle_thermal_policy` to the paths it watches. The
  kernel notifies that attribute whenever the firmware re-applies a profile's
  limits. The daemon polls it and restores a custom power limit.
- **Pin**: `pin` names one profile the daemon holds, putting it back if
  anything else selects another.
- **Grants**: `profile` on every platform-profile device.
- **Keys**: `[profiles]` (`names`, `default`, `labels`, `handler`, `pin`).
- **Used by**: every device file, generic-amd included.

## Firmware switches

### `asus-armoury` {#asus-armoury}

The ASUS firmware toggles: boolean BIOS settings the kernel exposes as
firmware attributes.

- **Interface**: `Toggles`. It also implements `RebootPending`, which reports
  asus-armoury's `pending_reboot`.
- **Talks to**: `/sys/class/firmware-attributes/asus-armoury/attributes/*/current_value`.
- **The allowlist**: the driver offers only attributes on a list kept in
  code: `boot_sound`, `panel_overdrive` and `mcu_powersave`. Attribute names
  are kernel ABI, and some ASUS models expose attributes that can black-screen
  the machine. Every allowlisted attribute the kernel exposes is offered,
  unless the device file hides it. A device file that names an attribute
  outside the allowlist fails to load.
- **Wording**: the device file's `label` and `description`, else the kernel's
  `display_name`.
- **Grants**: each allowlisted attribute the device file doesn't hide.
- **Keys**: `[toggles]` entries (`id`, `label`, `description`, `hidden`).
- **Used by**: ROG Flow Z13 (2025) (boot sound, panel overdrive), the four
  Allys (boot sound, controller power saving).

## Battery

### `power-supply` {#power-supply}

The battery's state and, where the kernel offers it, the charge limit.

- **Interface**: `Battery`.
- **Talks to**: the `power_supply` class: the `Battery`-type supply for
  `capacity`, `status`, the charge or discharge rate and
  `charge_control_end_threshold`; the `Mains`-type supply for whether the
  machine is plugged in.
- **Charger kind**: read from `power_supply` by default. With
  `charger = "asus-armoury"`, the registry passes in the ASUS driver's
  `charge_mode` reading instead, which tells USB-C from the barrel adapter on
  the Z13.
- **Charging that isn't**: some embedded controllers report "Charging" while
  the pack is held at its limit. With `charging_needs_flow = true`, a
  Charging status is checked against the measured flow first.
- **Charge-limit range**: device data (`charge_limit_min`,
  `charge_limit_max`). The kernel publishes no range.
- **Grants**: `charge_control_end_threshold`, only when the device file
  declares a charge limit. It is created after the battery's own udev event,
  so change events and the boot pass grant it.
- **Keys**: `[battery]`.
- **Used by**: every device file. The X2 Mini Pro and `generic-amd` declare
  no charge limit.

## CPU

### `cpufreq` {#cpufreq}

The global CPU boost switch.

- **Interface**: `CPUBoost`. cpufreq comes up boosting on every boot, so the
  daemon saves a user's "off" and replays it when it starts.
- **Talks to**: the per-policy switches, `cpufreq/policy*/boost`, where the
  scaling driver has them (amd-pstate), and otherwise the global
  `/sys/devices/system/cpu/cpufreq/boost`. With per-policy files the global
  switch is left on (set back to 1 if an earlier write left it at 0),
  because the kernel refuses per-policy writes under a global 0 and
  power-profiles-daemon writes per-policy boost on every profile change.
  Policies that disagree read as unknown. A write the scaling driver
  refuses is read back and reported as an error.
- **Ownership**: power-profiles-daemon sets per-policy boost on every
  profile change, so a stored "off" is put back by the daemon's reconcile
  watcher.
- **Grants**: `boost` and `policy*/boost` in `/sys/devices/system/cpu/cpufreq`.
  There is no udev event for them, so the boot pass is the only grant. Until
  the per-policy files are granted the driver uses the global switch.
- **Keys**: `[cpu] boost = "cpufreq"`.
- **Used by**: every device file.

### `ryzen-smu-co` {#ryzen-smu-co}

The Curve Optimizer undervolt: one all-core offset sent to the SMU.

- **Interface**: `Undervolter`. It also implements `UndervoltDescriber` and
  `UndervoltCommander`.
- **Talks to**: the `ryzen_smu` mailbox, like [`amd-smu`](#amd-smu), with the
  per-CPU-family Curve Optimizer command.
- **No readback**: the SMU can't report the active offset, so the daemon
  tracks what it applied. Probing whether the command works is itself a
  write, so the probe runs only when an offset is about to be written, never
  on a status read.
- **Unavailable without the module**: as for `amd-smu`.
- **Grants**: the `ryzen_smu` mailbox files (boot pass only).
- **Keys**: `[undervolt]` (`min`, `max`, wording).
- **Used by**: ROG Flow Z13 (2025), OneXPlayer X2 Mini Pro.

## Telemetry

### `hwmon-rapl` {#hwmon-rapl}

The readings behind the Dashboard and `status`: temperatures, power, load,
clocks, memory, network and battery flow.

- **Interface**: `Telemetry`.
- **How it is built**: the `linux` package's telemetry driver reads the
  vendor-neutral sources itself: RAPL package energy
  (`/sys/class/powercap/*/energy_uj`), `/proc/stat`, `/proc/meminfo`,
  `/proc/net/dev`, ACPI thermal zones and `power_supply`. The registry passes
  in AMD's sources: k10temp's `Tctl` die temperature, amdgpu (hwmon and
  `gpu_metrics`) and the amdxdna NPU.
- **Fan speed**: not read here. The daemon merges the fan driver's speeds into
  each sample, so fan speed has one reader.
- **Absent sources**: a source the machine doesn't have is left out, not
  charted at zero.
- **Grants**: read-only `energy_uj` on the `package-0` powercap zone, only
  with `power_draw = "rapl"`. Powercap also holds the package power caps, so
  nothing there is ever made writable.
- **Keys**: `[telemetry]`.
- **Used by**: every device file.

## Lighting

### `aura-hid` {#aura-hid}

ASUS Aura RGB lighting over hidraw: color, effect, speed and brightness per
zone.

- **Interface**: `Lighting`.
- **Talks to**: one hidraw node per zone, found by USB vendor:product and
  interface number. Only the interface carrying Aura report `0x5D` is
  opened. The packets are documented in the [HID protocol
  reference](/dev/hid-protocol).
- **Per-device protocol**: `report` (output or feature reports),
  `dynamic_lighting_init` and `power_flags` cover the differences between
  machines. Their defaults are the Z13's.
- **Hotplug**: the daemon reopens the nodes when a zone's device comes back
  (the Z13's detachable keyboard) and re-applies the saved effect.
- **Hidden by InputPlumber**: if InputPlumber has hidden the zone's node
  (mode `0000`), lighting is unavailable, and the reason says so. See
  [Ally lighting](/guide/buttons-and-controllers#ally-lighting) for the
  opt-in fix.
- **Grants**: read-write on exactly the declared interface of each zone,
  never the device's other interfaces. On a keyboard those include the one
  it types through.
- **Keys**: `[lighting]` and `[[lighting.zones]]`.
- **Used by**: ROG Flow Z13 (2025) (keyboard and lightbar), the four Allys
  (joystick rings).

## Buttons

Every button driver opens its node **read-only** and **shared**. It never
takes an exclusive grab, so the desktop and other tools keep seeing the same
events. Every button driver also refuses a node that is a typing keyboard,
unless the device file opts that node in with `keyboard_node` and a reason.
The udev grant applies the same rule from the other side. See [Typing
keyboards are refused](/dev/device-files#typing-keyboards-are-refused).

### `evdev-key` {#evdev-key}

One key on an evdev input device.

- **Talks to**: `/dev/input/event*`, found by the device's sysfs name
  (`device`), optionally narrowed to a USB interface (`usb`, `interface`).
  It reports a press of `keycode`.
- **Grants**: read access to that input node. The rule is written so it can't
  match a typing keyboard.
- **Used by**: ROG Flow Z13 (2025) (the Armoury Crate key on "Asus WMI
  hotkeys"), ROG Ally X, ROG Xbox Ally, ROG Xbox Ally X.

### `evdev-chord` {#evdev-chord}

A button that arrives as several keys pressed together, as the OneXPlayer's
buttons send Ctrl+Alt+Meta on the controller's keyboard interface.

- **Talks to**: the same as `evdev-key`, with `keys` in place of `keycode`.
  A press is reported once, when the last key of the chord goes down, and
  re-arms when any key is released. Every key must be held, so typing one of
  them alone never fires.
- **Grants**: as `evdev-key`. With `keyboard_node`, the grant is limited to
  machines matching the device file's DMI.
- **Used by**: OneXPlayer X2 Mini Pro.

### `hidraw-report` {#hidraw-report}

A button that never becomes an input event: a byte in a vendor HID report.

- **Talks to**: the hidraw node at `usb` and `interface`. A report with
  `report_id` whose `match` bytes (`[offset, value]` pairs) all agree is a
  press. A node whose report descriptor declares a keyboard is refused before
  it is opened.
- **Grants**: read-only access to that one interface.
- **Used by**: OneXPlayer X2 Mini Pro (the Home button).

### InputPlumber route {#inputplumber-route}

Not a method of its own: the `inputplumber` key on any `[[buttons]]` entry.
InputPlumber grabs and hides the nodes of the devices it manages, so a direct
button driver would hear nothing there.

- **How it works**: when InputPlumber has taken the button's node, the daemon
  loads a mapping from the named capability (for example `QuickAccess`) to its
  own DBus action into InputPlumber's running profile, over DBus. It then
  watches for that action's signal. Only the button chosen to open voltaire is
  mapped, and the previous mapping is restored when the choice changes or the
  daemon stops.
- **Which route**: button drivers that read one node (`ButtonNoder`) report
  which node they would open, and the daemon compares it with the nodes
  InputPlumber has claimed.
- **Files**: none. The mapping lives only in InputPlumber's running profile,
  and the daemon re-applies it when InputPlumber restarts.
- **Grants**: none from `voltaire setup`. Whether the daemon may load a
  profile is decided by InputPlumber's own DBus and polkit policy.
- **Used by**: ROG Ally X, ROG Xbox Ally, ROG Xbox Ally X, OneXPlayer X2
  Mini Pro.

The same package also owns InputPlumber's **intercept mode**, which lets the
GUI take the controller while it is open, and the opt-in
`--inputplumber-passthrough` override that leaves the Ally's lighting
interface visible. Both are described in [Buttons and
controllers](/guide/buttons-and-controllers#inputplumber).

## Controller

### `hid-oxp` {#hid-oxp}

The OneXPlayer controller's vibration strength, through the kernel's hid-oxp
driver.

- **Interface**: `Rumble`. The daemon saves the setting and puts it back at
  startup and after a resume.
- **Talks to**: `rumble_intensity` on the hid-oxp device for the controller
  at `usb`, under `/sys/bus/hid/drivers/hid-oxp/`. The range is the kernel's
  `rumble_intensity_range` (0–5 on the X2 Mini Pro). A value outside it is
  refused before any write.
- **Grants**: `rumble_intensity`, granted when hid-oxp binds the device.
- **Keys**: `[rumble]` (`usb`).
- **Used by**: OneXPlayer X2 Mini Pro.

## Plugins {#plugin}

### `plugin:<id>` {#plugin-method}

- **Interface**: whichever the block's class needs; `[toggles] plugins`
  adds a plugin's controls beside the block's own.
- **Package**: `internal/plughost`, over the protocol in `api/plugin`.
- **Talks to**: the plugin, a child process of the daemon, over its stdin
  and stdout. The plugin talks to the hardware.
- **Grants**: the plugin manifest's `[[perms]]`. Setup reads only voltaire's
  own device files and those of root-trusted packaged plugins, so a packaged
  plugin is granted when one of those names it; a plugin named only by the
  user's files (a user's plugin, or a packaged one a user's overlay
  attaches) is granted after `sudo voltaire setup --user-plugins` alone.
- **Used by**: no device file built into voltaire; they may not name plugins.
  Plugins' own device files and user overlays do.

Fans, power limits and the rest keep the device file's numbers: a plugin's
power limiter sits below the safety engine like any other. See
[Writing a plugin](/dev/plugins).

## Capabilities that come and go

Two things can withdraw a capability a device file declares:

- **Unavailable.** A factory that finds what its driver needs missing
  returns `device.UnavailableError` instead of a driver: an out-of-tree
  module that is not loaded (`ryzen_smu`), a node another program has hidden
  (InputPlumber), an interface this machine's kernel does not offer
  (`amdgpu-power-cap`, `platform-profile` with no profiles), an opt-in not
  given (`amd-smu-cpu`), or a plugin that is not running. The daemon lists
  it under `unavailable` in `device-get`, with a reason that says what to
  install or change, and clients show that reason instead of a control.
- **Yielded to Steam.** With `yield_in_gaming_mode = true` in `[power]` or
  `[battery]`, the daemon withdraws that capability while a Steam Gaming Mode
  session runs, because steamos-manager writes the same limits there. Only
  the power limits and the charge limit can be yielded. Grants are unchanged,
  since the desktop session still uses them.
