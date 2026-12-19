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
- **Power limits:** off unless an administrator opts in, and then from the
  CPU's own range ([below](#opting-in-to-power-limits)).
- **Fans, lighting, firmware switches, buttons:** not offered.

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ⚠️ | [Opt-in](#opting-in-to-power-limits), on the CPUs listed there, with ryzen_smu |
| Firmware power profiles | ⚠️ | Where the firmware offers them; [see below](#firmware-profiles) |
| Saved custom profiles | ⚠️ | Hold power limits once [opted in](#opting-in-to-power-limits); otherwise only a [plugin's](/guide/plugins) controls |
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

## Opting in to power limits {#opting-in-to-power-limits}

A power limit is only safe for a machine whose cooling it was chosen for, and
voltaire knows nothing of this machine's. So power limits are off until an
administrator turns them on:

```sh
sudo voltaire setup --generic-tdp
```

voltaire then sets the limits through the SMU, with the range of the CPU
rather than of the machine:

| CPU | Range (sustained) | Held on Balanced until you set one |
|---|---|---|
| Ryzen Z1, Z1 Extreme; Ryzen 5/7 6600U, 6800U, 7840U, 8840U; Ryzen AI HX 360, HX 370 | 4–30 W | 15 W sustained, 20 W slow, 25 W fast |
| Ryzen 7 5700U, 5800U | 4–25 W | 15 W sustained, 20 W slow, 25 W fast |
| Ryzen 5 5560U | 5–18 W | 15 W |

The ranges are Handheld Daemon's for these CPUs. Any other CPU, the Ryzen AI
MAX among them (it ships in machines from about 55 W to 120 W), gets no power
limits without a device file.

It also needs the `ryzen_smu` kernel module, as on the
[OneXPlayer X2 Mini Pro](/devices/onexplayer-x2-mini-pro#tdp-needs-ryzen-smu).
Without the module, the opt-in or a CPU in the table, the power limits are
unavailable and voltaire says which is missing.

While power limits are on, the firmware is held on its Balanced profile (as
on the OneXPlayer): another profile's own limits could cap power below what
you set. `sudo voltaire setup --generic-tdp=false` turns them off again and
gives the firmware profiles back.

::: danger The range is the CPU's, not your machine's
A thin laptop built around one of these CPUs may not be able to cool the top
of its range, and voltaire has no fan control here to help: the firmware's
own fan curve and the CPU's thermal limit are all that stand between a high
setting and a hot machine. Raise the limit in steps and watch the
temperatures. If your machine crashes or gets too hot, turn the opt-in off.
:::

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
