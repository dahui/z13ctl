---
title: ASUS ROG Ally X
description: What voltaire controls on the ASUS ROG Ally X (RC72LA, Ryzen Z1 Extreme), what it needs installed, and what does not work yet.
---

# ASUS ROG Ally X

The ROG Ally X (RC72LA, AMD Ryzen Z1 Extreme) is the
[ROG Ally](/devices/asus-rog-ally)'s platform with the
[ROG Xbox Ally X](/devices/asus-rog-xbox-ally-x)'s controller, and shares its
power limits and charge limit with Steam.

::: warning Not yet tested on this machine
Support for the ROG Ally X is built from what the kernel, Handheld Daemon and
G-Helper know about it, not from a run on one. The limits the kernel reports
always win over voltaire's own numbers, but the firmware profiles' wattages
below are not measured, and the button's device name is inferred from the
Xbox Ally X. Reports are welcome on
[GitHub](https://github.com/voltaire-app/voltaire/issues).
:::

## At a glance

- **Detected as:** the Ally X (RC72LA). The ROG Xbox Ally X is a different
  machine with [its own page](/devices/asus-rog-xbox-ally-x).
- **Firmware profiles:** Silent, Balanced and Turbo.
- **Power limits:** sustained 7–30 W on the charger and 7–25 W on battery.
  In Steam Gaming Mode, Steam sets them.
- **Fans:** two fans, one 8-point curve.
- **Lighting:** the joystick rings.
- **Charge limit:** 40–100 %, set by Steam in Gaming Mode.
- **Buttons:** the Armoury Crate button opens voltaire; the Command Center
  button can be chosen instead.

## Compatibility

| Feature | Status | Notes |
|---|---|---|
| **Power** | | |
| Power limits (TDP) | ⚠️ | Sustained 7–30 W (25 W on battery), slow 15–43 W, fast 15–53 W. On the desktop only: [Steam sets them in Gaming Mode](/devices/asus-rog-xbox-ally-x#steam-gaming-mode). |
| Firmware power profiles | ✅ | Silent, Balanced and Turbo ([wattages](#profiles)). |
| Saved custom profiles | ✅ | Each holds its own power limits and fan curve. |
| Switch profile on AC / battery | ✅ | |
| CPU boost on/off | ✅ | |
| CPU undervolt | ❌ | Not offered on the Ally X. |
| **Cooling** | | |
| Fan speed readout | ✅ | Both fans. |
| Custom fan curves | ✅ | One 8-point curve drives both fans. |
| Fan curve presets | ❌ | Not until the fans are measured. |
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
| Hardware button opens voltaire | ✅ | Armoury Crate (the default) or Command Center ([below](#buttons)). |
| Controller power saving | ✅ | A firmware switch, as on the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#controller-power-saving). |
| **Firmware settings** | | |
| Firmware switches | ✅ | POST boot sound and controller power saving. |
| **Telemetry** | | |
| Temperatures, power, load, clocks, memory, network | ✅ | |
| NPU power and load | — | The Z1 Extreme's NPU is disabled. |

## What it needs {#what-it-needs}

The same as the [Xbox Ally X](/devices/asus-rog-xbox-ally-x#what-it-needs):
`sudo voltaire setup` once, membership of the `wheel` or `inputplumber`
group where InputPlumber runs, and for the ring lighting under InputPlumber
`sudo voltaire setup --inputplumber-passthrough`.

If Handheld Daemon is installed, it hides the Ally X's controller from every
other program, voltaire included: the ring lighting and the buttons are then
unavailable.

## Profiles

The firmware's three profiles, as Handheld Daemon gives their sustained
limits (not measured here):

| Profile | On the charger | On battery |
|---|---|---|
| Silent | 13 W | 13 W |
| Balanced | 17 W | 17 W |
| Turbo | 30 W | 25 W |

The whole range is the firmware's own, so there is no `--force` step and no
fan floor.

## Buttons

The **Armoury Crate** button (right of the screen) opens voltaire by default;
the **Command Center** button (left of the screen) can be chosen instead, in
Settings or with `voltaire button --set command-center`. With InputPlumber
running, the chosen button stops doing its InputPlumber job (Steam's Quick
Access menu for Armoury Crate, the Steam button for Command Center) while it
opens voltaire. See
[Buttons and controllers](/guide/buttons-and-controllers#opening-voltaire).
