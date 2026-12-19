---
title: ASUS ROG Ally
description: What voltaire controls on the original ASUS ROG Ally (RC71L, Ryzen Z1 and Z1 Extreme), what it needs installed, and what does not work yet.
---

# ASUS ROG Ally

The original ROG Ally (RC71L, AMD Ryzen Z1 or Z1 Extreme) uses the same ASUS
interfaces as the [ROG Xbox Ally X](/devices/asus-rog-xbox-ally-x), with its
own limits, and shares its power limits and charge limit with Steam.

::: warning Not yet tested on this machine
Support for the ROG Ally is built from what the kernel, Handheld Daemon and
G-Helper know about it, not from a run on one. The limits the kernel reports
always win over voltaire's own numbers, but the firmware profiles' wattages
below are not measured. Reports are welcome on
[GitHub](https://github.com/voltaire-app/voltaire/issues).
:::

## At a glance

- **Detected as:** every RC71L, the Z1 and the Z1 Extreme models alike.
- **Firmware profiles:** Silent, Balanced and Turbo.
- **Power limits:** sustained 7–30 W on the charger and 7–25 W on battery,
  with slow and fast limits as the kernel reports them. In Steam Gaming Mode,
  Steam sets them ([below](#steam-gaming-mode)).
- **Fans:** two fans, one 8-point curve.
- **Lighting:** the joystick rings.
- **Charge limit:** 40–100 %, set by Steam in Gaming Mode.
- **Buttons:** not yet ([why](#buttons)).

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ⚠️ | Sustained 7–30 W (25 W on battery), slow 15–43 W (30 W on battery), fast 15–53 W (35 W on battery). On the desktop only: [Steam sets them in Gaming Mode](#steam-gaming-mode). |
| Firmware power profiles | ✅ | Silent, Balanced and Turbo ([wattages](#profiles)). |
| Saved custom profiles | ✅ | Each holds its own power limits and fan curve. |
| Switch profile on AC / battery | ✅ | |
| CPU boost on/off | ✅ | |
| CPU undervolt | ❌ | [Why](#undervolt). |
| **Cooling** | | |
| Fan speed readout | ✅ | Both fans. |
| Custom fan curves | ✅ | One 8-point curve drives both fans. |
| Fan curve presets | ❌ | [Why](#fan-presets). |
| **Lighting** | | |
| RGB lighting | ⚠️ | The joystick rings. With InputPlumber it needs one setup option ([how](#joystick-lighting)). |
| **Battery** | | |
| Charge level, rate, time left | ✅ | |
| Charge limit | ⚠️ | 40–100 %. On the desktop only: [Steam sets it in Gaming Mode](#steam-gaming-mode). |
| Full charge once | ⚠️ | On the desktop only, like the charge limit. Needs the daemon running. |
| **Display and sound** | | |
| Screen brightness and volume | ✅ | On any desktop and in Steam Gaming Mode. |
| Refresh rate | ⚠️ | [KDE Plasma only](/devices/#refresh-rate). |
| HDR on/off | ❌ | No HDR switch on any device ([why](/devices/#hdr)). |
| **Buttons and controller** | | |
| Hardware button opens voltaire | ❌ | [Why](#buttons). |
| Controller vibration strength | ❌ | [Why](#controller-settings). |
| Controller power saving | ✅ | A firmware switch, as on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#controller-power-saving). |
| **Firmware settings** | | |
| Firmware switches | ✅ | POST boot sound and controller power saving. |
| **Telemetry** | | |
| Temperatures, power, load, clocks, memory, network | ✅ | |
| NPU power and load | — | The Z1's NPU is disabled. |
| Up to an hour of history | ✅ | |

## What it needs {#what-it-needs}

The same as the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#what-it-needs):
`sudo voltaire setup` once, membership of the `wheel` or `inputplumber`
group where InputPlumber runs, and for the ring lighting under InputPlumber
`sudo voltaire setup --inputplumber-passthrough`.

If Handheld Daemon is installed, it hides the Ally's controller from every
other program, voltaire included: the ring lighting is then unavailable.

## Profiles

The firmware's three profiles, as Handheld Daemon and G-Helper give them (not
measured here):

| Profile | On the charger | On battery |
|---|---|---|
| Silent | 10 W | 10 W |
| Balanced | 15 W | 15 W |
| Turbo | 30 W | 25 W |

The whole range is the firmware's own, so there is no `--force` step and no
fan floor.

## Steam Gaming Mode

In Gaming Mode, Steam sets the power limits and the charge limit, so voltaire
leaves both to it there, as on the
[Xbox Ally X](/devices/asus-rog-xbox-ally-x#steam-gaming-mode).

## Joystick lighting

As on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#joystick-lighting):
color, effect and four brightness levels, and the same setup option where
InputPlumber runs.

## Not supported yet, and why

### Buttons

voltaire cannot open from the Command Center or Armoury Crate buttons on this
model yet: the kernel delivers them through a device whose name no source
records, and voltaire grants access to a button's device by name. A report of
the device names in `/proc/bus/input/devices` from an Ally would close this.

### Undervolt

There is no undervolt control yet. It would need the separately installed
`ryzen_smu` module, and voltaire's undervolting has not been tried on this
machine.

### Fan presets

Custom fan curves work, but the presets wait until the fans' speeds have been
measured on this machine, so that a "Quiet" preset is really quiet.

### Controller settings

Vibration strength, deadzones and response curves need a kernel driver for the
Ally's controller that is not in released kernels yet, as on the
[Xbox Ally X](/devices/asus-rog-xbox-ally-x#controller-settings).
