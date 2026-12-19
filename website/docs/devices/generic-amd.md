---
title: Other AMD machines
description: What voltaire offers on an AMD machine it has no device file for, and how to describe your machine properly.
---

# Other AMD machines

On an AMD machine that none of voltaire's device files describe, voltaire runs
with generic AMD support. It offers only what needs no knowledge of the
machine, so nothing it does can push the hardware past what the manufacturer
set.

## At a glance

- **Detected as:** any machine with an AMD CPU that no other device file
  matches. `voltaire status` and the daemon's log say so.
- **Firmware profiles:** whichever profiles the firmware offers (Power saver,
  Balanced, Performance on most), with the limits the manufacturer set for
  this machine.
- **Power limits, fans, lighting, firmware switches, buttons:** not offered.

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ❌ | [Why](#power-limits) |
| Firmware power profiles | ⚠️ | Where the firmware offers them; [see below](#firmware-profiles) |
| Saved custom profiles | ⚠️ | Hold only a [plugin's](/guide/plugins) controls: there are no power limits or fan curve to save |
| Switch profile on AC / battery | ⚠️ | Where the firmware offers profiles |
| CPU boost on/off | ✅ | |
| CPU undervolt | ❌ | Needs a device file |
| **Cooling** | | |
| Fan speed readout and curves | ❌ | Needs a device file; the firmware keeps the fans |
| **Lighting** | | |
| RGB lighting | ❌ | Needs a device file |
| **Battery** | | |
| Charge level, rate, time left | ✅ | |
| Charge limit | ❌ | Needs a device file: firmwares differ in what they accept |
| **Display and sound** | | |
| Brightness, volume, refresh rate | ✅ | As on every device ([refresh rate](/devices/#refresh-rate)) |
| **Buttons and firmware settings** | | |
| Hardware button, firmware switches | ❌ | Needs a device file |
| **Telemetry** | | |
| Temperatures, power, load, clocks, memory, network | ✅ | Each where its hardware is present |

## Firmware profiles {#firmware-profiles}

The profiles are the firmware's, through the kernel's platform profile: AMD's
own driver (`amd-pmf`) or the manufacturer's (ASUS, Lenovo, HP and others
have one). The kernel lists what this machine offers in
`/sys/firmware/acpi/platform_profile_choices`, and voltaire offers exactly
those. A machine whose firmware has none gets no profile control; the CPU
boost switch and the telemetry still work.

## Power limits {#power-limits}

A power limit is only safe for a machine whose cooling it was chosen for, so
voltaire does not set one on a machine it has no device file for. The
firmware profiles above are the power control here: each carries the limits
the manufacturer chose for this chassis.

## Describing your machine

A device file of your own can describe the machine fully: power limits, fan
curve, lighting and the rest. Start from this one with an overlay in
`~/.config/voltaire/devices/`:

```toml
# ~/.config/voltaire/devices/my-machine.toml
[device]
extends = "generic-amd"
```

and add what the machine has, as [Device Files](/dev/device-files) describes.
See [Plugins and Device Overrides](/guide/plugins#overriding-device-data),
including its warning about power and fan values. To ask for your machine to
be supported, open an issue on
[GitHub](https://github.com/voltaire-app/voltaire/issues) with the line
`voltaire status` prints about it.

## Machines that are not AMD

voltaire does not run on a machine without an AMD CPU that no device file
describes: the daemon and the command line stop with
`no device file matches this machine`, followed by the machine's model names
and CPU vendor, and the daemon exits with status 78 so systemd does not keep
restarting it.
