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
  matches. The command line notes it (`no device file for this machine;
  using Generic AMD machine`), and so does the daemon's log at startup.
- **Firmware profiles:** whichever profiles the firmware offers (Power saver,
  Balanced, Performance on most), with the limits the manufacturer set for
  this machine.
- **Power limits:** off unless an administrator opts in, and then from the
  CPU's own range ([below](#opting-in-to-power-limits)).
- **Fans, undervolt, charge limit, lighting, firmware switches, buttons:**
  not offered ([why](#needs-a-device-file)).

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ⚠️ | One slider, [opt-in](#opting-in-to-power-limits), on the CPUs listed there, with `ryzen_smu`. |
| Firmware power profiles | ⚠️ | Where the firmware offers them, and not while power limits are on ([below](#firmware-profiles)). |
| Saved custom profiles | ⚠️ | Hold a power limit once [opted in](#opting-in-to-power-limits); otherwise only a [plugin's](/guide/plugins) controls. |
| Switch profile on AC / battery | ⚠️ | Where the firmware offers profiles. |
| CPU boost on/off | ✅ | |
| CPU undervolt | ❌ | [Needs a device file](#needs-a-device-file). |
| **Cooling** | | |
| Fan speed readout | ❌ | [Needs a device file](#needs-a-device-file); the firmware keeps the fans. |
| Custom fan curves | ❌ | [Needs a device file](#needs-a-device-file). |
| Fan curve presets | — | No fan curves. |
| **Lighting** | | |
| RGB lighting | ❌ | [Needs a device file](#needs-a-device-file). |
| **Battery** | | |
| Charge level, rate, time left | ✅ | |
| Charge limit | ❌ | [Needs a device file](#needs-a-device-file). |
| Full charge once | ❌ | Needs the charge limit. |
| **Display and sound** | | |
| Screen brightness and volume | ✅ | On any desktop and in Steam Gaming Mode. |
| Refresh rate | ⚠️ | [KDE Plasma only](/devices/#refresh-rate). |
| HDR on/off | ❌ | No HDR switch on any device ([why](/devices/#hdr)). |
| **Buttons and controller** | | |
| Hardware button opens voltaire | ❌ | [Needs a device file](#needs-a-device-file). |
| Controller vibration strength | ❌ | [Needs a device file](#needs-a-device-file). |
| Controller power saving | ❌ | [Needs a device file](#needs-a-device-file). |
| **Firmware settings** | | |
| Firmware switches | ❌ | [Needs a device file](#needs-a-device-file). |
| **Telemetry** | | |
| Temperatures, power, load, clocks, memory, network | ✅ | Each where its hardware is present. |
| NPU power and load | ✅ | Where the processor has one and its driver is loaded. |
| Up to an hour of history | ✅ | |

## What it needs {#what-it-needs}

- **`sudo voltaire setup`**, once, and membership of the group it grants
  (`users` by default), so voltaire can switch the firmware profile and CPU
  boost and read the package power without root. The packages run setup for
  you; see [Installation](/installation#what-setup-does).
- **For power limits**, the opt-in and the `ryzen_smu` module
  ([below](#opting-in-to-power-limits)).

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

| CPU | Range | Defaults |
|---|---|---|
| Ryzen Z1, Z1 Extreme; Ryzen 5/7 6600U, 6800U, 7840U, 8840U; Ryzen AI HX 360, HX 370 | 4–30 W | 15 W sustained, 20 W slow, 25 W fast |
| Ryzen 7 5700U, 5800U | 4–25 W | 15 W sustained, 20 W slow, 25 W fast |
| Ryzen 5 5560U | 5–18 W | 15 W |

The ranges and defaults are Handheld Daemon's for these CPUs. The range
applies to the slow and fast limits as well as the sustained one. Like the
OneXPlayer's slider, nothing is written until you first set a limit, and
until then the firmware's own limits run. Nothing can read them, so
`voltaire tdp --get` and `voltaire status` say "the firmware's own" and the
GUI's slider reads **Firmware** until you move it. `voltaire tdp --reset`
writes the defaults and forgets your value; the limits shown are then
voltaire's defaults for this CPU. Any other CPU, the Ryzen AI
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

## What needs a device file {#needs-a-device-file}

Everything else depends on the machine, so voltaire offers it only where a
device file describes that machine:

- **Fans.** The firmware keeps its own fan curve. A safe curve belongs to the
  chassis, so voltaire neither shows nor sets fan speeds here.
- **Undervolt.** voltaire undervolts only on machines whose device file
  declares it, with that machine's range.
- **Charge limit.** The kernel does not say which limits a firmware accepts,
  and firmwares differ, so a limit voltaire set might not hold. The full
  charge once needs the charge limit.
- **Lighting, buttons, the controller and firmware switches.** These are the
  manufacturer's own hardware, which only a device file describes.

## Describing your machine

A device file can describe the machine fully: power limits, fan curve,
lighting and the rest. You can try one of your own from
`~/.config/voltaire/devices/`, starting from this one:

```toml
# ~/.config/voltaire/devices/my-machine.toml
[device]
extends = "generic-amd"
```

and adding what the machine has, as [Device Files](/dev/device-files)
describes. See [Plugins and Device Overrides](/guide/plugins#overriding-device-data),
including its warning about power and fan values.

::: warning Setup does not read your own device files
`sudo voltaire setup` grants access only for the device files voltaire ships
and those of packaged plugins, never for files in your home directory. The
daemon runs your file, but on this machine setup still grants only what
generic AMD support needs, so anything your file adds that needs a grant
(fan curves, lighting, buttons, a charge limit) fails with "permission
denied". To get those grants, the file has to ship with voltaire or in a
packaged plugin ([Plugins](/guide/plugins)).
:::

To ask for your machine to be supported, use the
[Support for a new machine](https://github.com/voltaire-app/voltaire/issues/new/choose)
issue form. It asks for the machine's identity, which you can print with:

```sh
cat /sys/class/dmi/id/{sys_vendor,product_name,board_name}
grep -m1 'model name' /proc/cpuinfo
```

## Machines that are not AMD

voltaire does not run on a machine without an AMD CPU that no device file
describes: the daemon and the command line stop with
`no device file matches this machine`, followed by the machine's model names
and CPU vendor, and the daemon exits with status 78 so systemd does not keep
restarting it.
