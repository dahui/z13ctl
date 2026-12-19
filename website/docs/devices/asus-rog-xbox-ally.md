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
- **Power limits:** two, sustained 4–20 W and a boost limit up to 25 W. In
  Steam Gaming Mode, Steam sets them.
- **Fans:** two fans, one 8-point curve, where the kernel offers it.
- **Lighting:** the joystick rings.
- **Charge limit:** 40–100 %, set by Steam in Gaming Mode.
- **Buttons:** the Armoury Crate button opens voltaire; the Library button
  can be chosen instead.

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ⚠️ | Sustained 4–20 W, boost up to 25 W. On the desktop only: [Steam sets them in Gaming Mode](/devices/asus-rog-xbox-ally-x#steam-gaming-mode). |
| Firmware power profiles | ✅ | Silent, Balanced and Turbo ([wattages](#profiles)). |
| Saved custom profiles | ✅ | Each holds its own power limits and fan curve. |
| Switch profile on AC / battery | ✅ | |
| CPU boost on/off | ✅ | |
| CPU undervolt | ❌ | Not offered on this processor. |
| **Cooling** | | |
| Fan speed readout | ⚠️ | Where the kernel offers it (unconfirmed). |
| Custom fan curves | ⚠️ | Where the kernel offers it (unconfirmed). |
| **Lighting** | | |
| RGB lighting | ⚠️ | The joystick rings. With InputPlumber it needs one setup option ([how](/devices/asus-rog-xbox-ally-x#joystick-lighting)). |
| **Battery** | | |
| Charge level, rate, time left | ✅ | |
| Charge limit | ⚠️ | 40–100 %. On the desktop only, as on the Xbox Ally X. |
| Full charge once | ⚠️ | On the desktop only, like the charge limit. |
| **Display and sound** | | |
| Screen brightness and volume | ✅ | On any desktop and in Steam Gaming Mode. |
| Refresh rate | ⚠️ | [KDE Plasma only](/devices/#refresh-rate). |
| **Buttons and controller** | | |
| Hardware button opens voltaire | ✅ | Armoury Crate (the default) or Library, as on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#buttons). |
| Controller power saving | ✅ | A firmware switch, as on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#controller-power-saving). |
| **Firmware settings** | | |
| Firmware switches | ✅ | POST boot sound and controller power saving. |
| **Telemetry** | | |
| Temperatures, power, load, clocks, memory, network | ✅ | |
| NPU power and load | — | This processor has no NPU. |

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

| Profile | Sustained | Boost |
|---|---|---|
| Silent | 6 W | 6 W |
| Balanced | 15 W | 15 W |
| Turbo | 20 W | 25 W |

The whole range is the firmware's own, so there is no `--force` step and no
fan floor.
