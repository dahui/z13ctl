---
title: ASUS ROG Xbox Ally
description: What voltaire controls on the ASUS ROG Xbox Ally (RC73YA, Ryzen Z2 A), what it needs installed, and what does not work yet.
---

# ASUS ROG Xbox Ally

The ROG Xbox Ally (RC73YA, AMD Ryzen Z2 A) is the
[ROG Xbox Ally X](/devices/asus-rog-xbox-ally-x)'s machine with a different
processor, whose power limits go through the graphics driver instead of
ASUS's firmware interface. It shares its power limits and charge limit with
Steam.

::: warning Not yet tested on this machine
Support for the ROG Xbox Ally is built from what the kernel, Handheld Daemon
and Steam's own configuration know about it, not from a run on one. The
limits the kernel reports always win over voltaire's own numbers, but the
firmware profiles' wattages below are not measured, and the fans are
unconfirmed. Reports are welcome on
[GitHub](https://github.com/voltaire-app/voltaire/issues).
:::

## At a glance

- **Detected as:** the Xbox Ally (RC73YA). The Xbox Ally X (RC73XA) has
  [its own page](/devices/asus-rog-xbox-ally-x).
- **Firmware profiles:** Silent, Balanced and Turbo.
- **Power limits:** two, sustained (slow PPT) 4–20 W and fast 4–25 W. In
  Steam Gaming Mode, Steam sets them ([below](#steam-gaming-mode)).
- **Fans:** two fans, one 8-point curve, where the kernel offers it
  ([unconfirmed](#fans)).
- **Lighting:** the joystick rings.
- **Charge limit:** 40–100 %, set by Steam in Gaming Mode.
- **Buttons:** the Armoury Crate button opens voltaire; the Library button
  can be chosen instead.

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ⚠️ | Sustained 4–20 W, fast 4–25 W. On the desktop only: [Steam sets them in Gaming Mode](#steam-gaming-mode). |
| Firmware power profiles | ✅ | Silent, Balanced and Turbo ([wattages](#profiles)). |
| Saved custom profiles | ✅ | Each holds its own power limits and fan curve. |
| Switch profile on AC / battery | ✅ | |
| CPU boost on/off | ✅ | |
| CPU undervolt | ❌ | [Why](#undervolt). |
| **Cooling** | | |
| Fan speed readout | ⚠️ | Where the kernel offers it ([unconfirmed](#fans)). |
| Custom fan curves | ⚠️ | One 8-point curve drives both fans, where the kernel offers it ([unconfirmed](#fans)). |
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
| Hardware button opens voltaire | ✅ | Armoury Crate (the default) or Library, as on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#buttons). |
| Controller vibration strength | ❌ | [Why](#controller-settings). |
| Controller power saving | ✅ | A firmware switch, as on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#controller-power-saving). |
| **Firmware settings** | | |
| Firmware switches | ✅ | POST boot sound and controller power saving. |
| **Telemetry** | | |
| Temperatures, power, load, clocks, memory, network | ✅ | |
| NPU power and load | — | This processor has no NPU. |
| Up to an hour of history | ✅ | |

## What it needs {#what-it-needs}

The same as the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#what-it-needs):
`sudo voltaire setup` once, membership of the `wheel` or `inputplumber`
group where InputPlumber runs, and for the ring lighting under InputPlumber
`sudo voltaire setup --inputplumber-passthrough`.

The power limits need a kernel whose graphics driver reports them for this
processor (it labels them `slowPPT` and `fastPPT`); without that they are
unavailable, and voltaire says so.

## Profiles

The firmware's three profiles, as Handheld Daemon gives them (not measured
here), on the charger and on battery alike:

| Profile | Sustained | Fast |
|---|---|---|
| Silent | 6 W | 6 W |
| Balanced | 15 W | 15 W |
| Turbo | 20 W | 25 W |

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

### Fans

The other Allys have two fans on one custom 8-point curve, and voltaire
expects the same here, but no source confirms it for this model. If the
kernel offers no fan curve on it, the fan controls do not work there.

### Undervolt

There is no undervolt control yet. It would need the separately installed
`ryzen_smu` module, and voltaire's undervolting has not been tried on this
processor.

### Fan presets

Presets wait until the fans have been confirmed and their speeds measured on
this machine, so that a "Quiet" preset is really quiet.

### Controller settings

Vibration strength, deadzones and response curves need a kernel driver for the
Ally's controller that is not in released kernels yet, as on the
[Xbox Ally X](/devices/asus-rog-xbox-ally-x#controller-settings).
