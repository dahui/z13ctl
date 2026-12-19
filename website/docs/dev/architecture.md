---
title: Architecture
description: How voltaire is put together — device files, the driver registry, the safety engine, and how capabilities reach the clients.
---

# Architecture

This page is for people adding support for a machine or changing how voltaire
talks to hardware. It is a map: what each part does, and which other page
covers it in depth.

## The shape in one paragraph

A **device file** (TOML, embedded in the binary, or shipped by a plugin or
written by the user) describes one family of machines: how to recognize it,
and which kernel interface drives each capability. The daemon matches the
running machine against the device files by DMI (or, failing every one,
against the `generic-amd` fallback file by CPU vendor; a machine nothing
matches is refused), then builds each capability from its block's `method`
through a **registry** of compiled-in driver factories, or, for `plugin:<id>`, from a
**plugin**: a separate program the daemon runs, wrapped in the same driver
interfaces. The result is a `device.Device`:
one field per hardware class, `nil` where the machine has no such capability.
Handlers in the daemon program against those fields, with a **safety engine**
between them and the power limits. The daemon serves the result to clients as
the **`device-get` capability document**, and the CLI and GUI draw only what
that document says exists.

```
devices/*.toml ──match──▶ Config ──method──▶ registry ──▶ driver.* implementations
                                                                 │
                       device.Device { Fans, Power(safety.Engine), Profiles, … }
                                                                 │
                     daemon handlers ──▶ get-state / device-get ──▶ CLI, GUI, other clients
```

## Packages

| Package | Holds |
|---|---|
| `internal/driver` | The per-class interfaces (`FanController`, `PowerLimiter`, `ProfileController`, `Lighting`, `Toggles`, `Battery`, `Undervolter`, `CPUBoost`, `Telemetry`, `Buttons`, `Rumble`), the optional interfaces a driver may add (`DeviceEnvelope`, `WritePlanner`, `PolicyWriteNotifier`, `RebootPending`, `ButtonNoder` and others), and the values they carry. Its package comment is the driver contract. |
| `internal/device` | Device files (`devices/*.toml`), their schema and validation (`config.go`), DMI matching, the method registries, `Assemble`, and the Gaming Mode yield. |
| `internal/drivers/asus` | ASUS firmware interfaces: the asus-wmi fan pair, PPT power limits (asus-armoury, else asus-nb-wmi), the allowlisted asus-armoury toggles, `charge_mode`, `throttle_thermal_policy`. |
| `internal/drivers/amd` | AMD silicon: the ryzen_smu mailbox (power limits and the Curve Optimizer), the CPU table behind `amd-smu-cpu`, amdgpu's power caps, the pm_table parser, amdgpu telemetry, the amdxdna NPU, k10temp. |
| `internal/drivers/linux` | Generic Linux: `platform_profile`, `power_supply`, RAPL, cpufreq boost, procfs CPU/memory/network, and the telemetry composer. |
| `internal/drivers/aurahid` | The Aura HID lighting protocol over hidraw. |
| `internal/drivers/evdevkey`, `hidrawbtn` | Buttons: a key or chord on an evdev device; a byte in a vendor HID report. |
| `internal/drivers/hidoxp` | What the kernel's hid-oxp driver exposes beyond input: the controller's vibration strength. |
| `internal/drivers/inputplumber` | Working with InputPlumber: buttons routed over DBus, intercept mode for the GUI, and the opt-in passthrough override. |
| `internal/drivers/register` | Wires method names to factories. The one place allowed to join drivers from different packages. |
| `internal/safety` | The thermal-safety rules (the high-TDP fan floor) and `Engine`, the only path to a power-limit write. |
| `internal/plugin` | Plugin manifests (`plugin.toml`), discovery, the root-trust check for packaged plugins, the `[[perms]]` vocabulary and its guards, and the fingerprint the daemon's reload watches. |
| `internal/plughost` | Runs plugins for the daemon: one child process each, the protocol's deadlines and restarts, and adaptors that implement the `internal/driver` interfaces over the protocol. |
| `internal/perms` | What `voltaire setup` grants: derived from the matched device file, rendered as udev rules and as the boot-time pass. |
| `internal/daemon` | The socket server, state, and the watchers (reconcile, power source, sleep, telemetry, hotplug, button). |
| `api/` | The public client module: wire types, `Send*` functions, `DeviceInfo`. |
| `api/plugin` | The plugin SDK and the protocol's wire types, in the same module, so a plugin imports nothing else of voltaire's. |

## Matching and assembly

`device.Load` builds the catalog: the embedded files, then the files
packaged plugins ship, the user's plugins' files, and the user's own
(`~/.config/voltaire/devices`), each of which may add a machine, replace
one by its `id`, or change one with an overlay (`[device] extends`). A file
from outside voltaire that does not parse or validate is skipped and
reported, never fatal.

`Catalog.Match` then reads the DMI `sys_vendor` and `product_name` and the
CPU's `vendor_id`, and tries every ordinary file in catalog order by DMI,
then every fallback file (`[device] fallback = true`) by CPU vendor. The
first match wins, so a file added later never takes a machine an earlier
one already claims. With no match it returns `device.ErrUnknownDevice`,
wrapped with the identity strings a new device file would need, and the
binary exits with status 78: an unknown machine is never run as another.
`--machine <id>` (on the daemon and on setup) names a file instead.

`device.AssembleForSession`, which first takes out what the file yields to
Steam while a Gaming Mode session runs, then runs each present block's
factory. An unregistered method is an error; a factory's
`device.UnavailableError` leaves that capability `nil` with its reason in
`Device.Unavailable`; any other factory error fails the whole device. The
raw power limiter goes into `safety.NewEngine` with the fan controller and
nowhere else, and the fans are handed out as `driver.FanCurves`, which has
no `Release`.

## Method names

The device file names a driver by its kernel interface, not by vendor.
Several methods are served by a vendor package, but nothing in the name ties
them to one machine. There are sixteen today (`asus-nb-wmi`,
`asus-nb-wmi-ppt`, `amd-smu`, `amd-smu-cpu`, `amdgpu-power-cap`,
`platform-profile`, `asus-armoury`, `power-supply`, `cpufreq`,
`ryzen-smu-co`, `hwmon-rapl`, `aura-hid`, `evdev-key`, `evdev-chord`,
`hidraw-report`, `hid-oxp`), plus the
InputPlumber route for buttons, and `plugin:<id>` for a block a plugin
serves. [Driver reference](/dev/drivers) documents
each one: what it talks to, what it grants, and which machines use it.
Every key of every block is in [Device files](/dev/device-files).

## How drivers from different packages meet

No driver package imports another. Where one capability needs something
another package owns, the factory in `internal/drivers/register` passes it in:

- **Charger kind.** `linux.NewBattery(caps, charger)` takes an optional
  function. With `charger = "asus-armoury"` the registry passes
  `asus.ChargerFromArmoury`; otherwise the battery reads the kind from
  `power_supply`.
- **Policy-write notifications.** `linux.NewProfileController(…, extra...)`
  takes extra sysfs paths to watch. With `handler = "asus-wmi"` the registry
  adds asus-wmi's `throttle_thermal_policy`, which the kernel notifies on every
  profile write and every fan release.
- **Telemetry sources.** `linux.NewTelemetry(info, sources)` composes
  vendor-neutral readings (RAPL, procfs, power_supply) with the sources it is
  handed: AMD's APU temperature, GPU and NPU readers. Each is offered only
  where its hardware is present.
- **Fan speed.** Telemetry drivers leave RPM empty; the daemon merges the fan
  driver's `ReadRPM` into each sample (`liveSample`), so fan speed has one
  reader.

## The safety engine

`device.Device` carries a `safety.Engine`, never the raw `PowerLimiter`. Every
power-limit write goes through `Engine.ApplyTDPSafely`, which writes the
device's fan floor before any sustained limit above `tdp_max_safe` and refuses
the limit if the floor does not take. Releases run the other way round: lower
the power first, then hand the fans back. The rules are pure functions of the
device's envelope (`driver.PowerEnvelope`, from `[power]`), so a new device
gets them by declaring a floor curve and a safe maximum, with no code.

Drivers have no part in this. A driver reports facts and performs the writes
it is handed; it never decides whether a write is safe.

## The daemon's locks

Drivers take no locks; the daemon serializes them with two mutexes, always
in this order:

- **`hwMu`** guards hardware mutation sequences (a profile switch, a fan
  release, a power-limit write and its floor), so a watcher's repair cannot
  interleave with a handler's sequence. Read handlers (`*-get`) do not take
  it.
- **`d.mu`** guards the daemon's state. Handlers snapshot state under it and
  do their hardware I/O outside it, except lighting, whose driver handle is
  used under `d.mu`.

Never take `hwMu` while holding `d.mu`. A plugin call that misses its
deadline takes the plugin down and every later call fails at once, so a
sequence under `hwMu` waits for one timeout at most.

## Plugins and reload

A block whose method is `plugin:<id>`, and each plugin in `[toggles]
plugins`, is served by `internal/plughost`: the daemon starts one child
process per plugin the matched file names, speaks the `api/plugin` protocol
to it over stdin and stdout, and wraps it in adaptors that implement the
same `internal/driver` interfaces, so assembly, the handlers and the safety
engine cannot tell it from a compiled-in driver. Only the daemon runs
plugins; the CLI's own assembly and setup pass no plugin provider, so a
plugin-backed capability is unavailable there.

A **reload** (`voltaire reload`, `systemctl --user reload voltaire.service`,
or a change the daemon sees to a plugin or a device file within a few
seconds) runs the daemon again in place: the new files must load with
nothing left out that the running ones had, values set through a plugin the
new files no longer run are handed back while it still runs, and the same
binary is exec'd with the PID and listening sockets kept. The device is
assembled again from scratch, by the same startup path every run takes.

## Permissions

The daemon runs as the user, so every file a driver writes needs a grant.
`voltaire setup` derives the grants from the matched device file alone
(`internal/perms`): each block's method maps to the nodes and attributes it
needs, and a block the file leaves out grants nothing. One list feeds both
the udev rules (for hotplug) and the boot-time pass (for attributes that
appear after their udev event), so the two cannot disagree. A method with no
grant rule is an error the tests catch for every device file, and each
device file's rules are checked against a reviewed copy in
`internal/perms/testdata`. Setup matches the machine against voltaire's own
files and root-trusted packaged plugins' only: a user's files never decide
what root grants voltaire's drivers.

A plugin's `[[perms]]` join them: a packaged plugin's when a file setup
reads names it, and those of plugins named only by the user's files (a
user's own plugins, or a packaged one their overlay attaches) only after
`setup --user-plugins`, all held to the same guards
([Writing a plugin](/dev/plugins#permissions)).

Two limits are absolute. A hidraw grant names one USB interface, never a whole
device, because a keyboard's other interfaces include the one it types
through. And no grant reaches a typing keyboard's input node unless the
device file opts that node in, with the grant then limited to that machine.

## Discovery by absence

A capability the machine lacks is a `nil` field on the device, a missing
section in `device-get`, and a control nobody draws. Absence is never an error:

- **CLI.** A command for a missing capability says the device does not have
  it.
- **GUI.** The editor builds only the cards the device has; the Profiles tab
  needs something for a custom profile to hold; a device without a hardware
  button gets no button preference.
- **No daemon.** When the daemon did not answer, clients fall back to the
  built-in Z13 defaults rather than blanking. No answer is not evidence the
  machine lacks anything.

A declared capability can also be withdrawn while the daemon runs: it is
**unavailable** when an out-of-tree module is missing or another program has
hidden its node, and **yielded** while Steam Gaming Mode owns it. Both appear
in `device-get` with a reason clients show instead of the control
([details](/dev/drivers#capabilities-that-come-and-go)).

## Where values come from

Every limit, range, count and name follows one precedence, in validation, UI,
help text and docs alike:

1. what the kernel or firmware reports (asus-armoury's PPT bounds, the hwmon
   curve-point count, which power limits exist);
2. the device file, with the user's and plugins' overrides applied
   ([Overriding a device file](/dev/device-files#overriding-a-device-file));
3. a built-in default.

The wording a client shows comes through the same path. Power-limit labels,
the undervolt name and the brightness level names are all in `device-get`, so
the GUI says "PL2 (sPPT)" on an ASUS machine and whatever a device file
declares on another, without knowing which it is.

## Further reading

- [Device files](/dev/device-files): every key, with a complete example.
- [Driver reference](/dev/drivers): every method.
- [Writing a driver](/dev/writing-a-driver): adding a method.
- [Writing a plugin](/dev/plugins): hardware support outside voltaire's tree.
- [Daemon & socket protocol](/dev/socket-protocol#device-capabilities):
  the `device-get` document clients read.
