---
title: Supported devices
description: Which machines voltaire supports, and which features work on each one.
---

# Supported devices

voltaire recognizes a supported machine by its firmware's model name, so
there is nothing to select or configure. Each machine offers only what its
hardware and kernel support: a feature it lacks is left out of the GUI, and
the command line refuses it with a reason.

| Device | Detected as |
|---|---|
| [ASUS ROG Flow Z13 (2025)](/devices/asus-rog-flow-z13-2025) | every GZ302 variant (GZ302EA and others) |
| [ASUS ROG Xbox Ally X](/devices/asus-rog-xbox-ally-x) | the Xbox Ally X (RC73XA) |
| [ASUS ROG Ally](/devices/asus-rog-ally) | the original Ally (RC71L), Z1 and Z1 Extreme; not yet tested on one |
| [ASUS ROG Ally X](/devices/asus-rog-ally-x) | the Ally X (RC72LA); not yet tested on one |
| [ASUS ROG Xbox Ally](/devices/asus-rog-xbox-ally) | the Xbox Ally (RC73YA); not yet tested on one |
| [OneXPlayer X2 Mini Pro](/devices/onexplayer-x2-mini-pro) | the X2 Mini Pro (AMD Strix Halo) |
| [Other AMD machines](/devices/generic-amd) | any other machine with an AMD CPU: the firmware's profiles, CPU boost and telemetry only |

## Compatibility

| Symbol | Meaning |
|---|---|
| ✅ | Works |
| ⚠️ | Works, with a condition (follow the link) |
| ❌ | Not supported yet (follow the link for why) |
| — | Not applicable to this hardware |

Most gaps are in the kernel, not in voltaire, and close when a kernel with the
support is released.

| Feature | ROG Flow Z13 (2025) | ROG Xbox Ally X | OneXPlayer X2 Mini Pro | ROG Ally | ROG Ally X | ROG Xbox Ally |
|---|---|---|---|---|---|---|
| **Power** | | | | | | |
| Power limits (TDP) | ✅ three limits, 28–80 W sustained | ⚠️ three limits, 7–35 W sustained; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ one slider, 10–85 W; [needs ryzen_smu](/devices/onexplayer-x2-mini-pro#tdp-needs-ryzen-smu) | ⚠️ three limits, 7–30 W sustained; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ three limits, 7–30 W sustained; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ two limits, 4–20 W sustained; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) |
| Firmware power profiles | ✅ Quiet, Balanced, Performance | ✅ Silent, Balanced, Turbo | ⚠️ [only without ryzen_smu](/devices/onexplayer-x2-mini-pro#tdp-needs-ryzen-smu) | ✅ Silent, Balanced, Turbo | ✅ Silent, Balanced, Turbo | ✅ Silent, Balanced, Turbo |
| Saved custom profiles | ✅ power limits, fan curve, undervolt | ✅ power limits, fan curve | ✅ power limit, undervolt | ✅ power limits, fan curve | ✅ power limits, fan curve | ✅ power limits, fan curve |
| Switch profile on AC / battery | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| CPU boost on/off | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| CPU undervolt | ⚠️ [needs ryzen_smu](/devices/asus-rog-flow-z13-2025#what-it-needs) | ❌ [why](/devices/asus-rog-xbox-ally-x#undervolt) | ⚠️ [needs ryzen_smu](/devices/onexplayer-x2-mini-pro#undervolt) | ❌ | ❌ | ❌ |
| **Cooling** | | | | | | |
| Fan speed readout | ✅ two fans | ✅ two fans | ✅ | ✅ two fans | ✅ two fans | ⚠️ [unconfirmed](/devices/asus-rog-xbox-ally) |
| Custom fan curves | ✅ | ✅ | ❌ [why](/devices/onexplayer-x2-mini-pro#fan-control) | ✅ | ✅ | ⚠️ [unconfirmed](/devices/asus-rog-xbox-ally) |
| Fan curve presets | ✅ Quiet, Balanced, Turbo | ❌ [why](/devices/asus-rog-xbox-ally-x#fan-presets) | — | ❌ | ❌ | ❌ |
| **Lighting** | | | | | | |
| RGB lighting | ✅ keyboard and lightbar | ⚠️ joystick rings; [one setup option with InputPlumber](/devices/asus-rog-xbox-ally-x#joystick-lighting) | ❌ [why](/devices/onexplayer-x2-mini-pro#joystick-lighting) | ⚠️ joystick rings; [one setup option with InputPlumber](/devices/asus-rog-xbox-ally-x#joystick-lighting) | ⚠️ joystick rings; [one setup option with InputPlumber](/devices/asus-rog-xbox-ally-x#joystick-lighting) | ⚠️ joystick rings; [one setup option with InputPlumber](/devices/asus-rog-xbox-ally-x#joystick-lighting) |
| **Battery** | | | | | | |
| Charge level, rate, time left | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Charge limit | ✅ 40–100 % | ⚠️ 40–100 %; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ❌ [why](/devices/onexplayer-x2-mini-pro#charge-limit) | ⚠️ 40–100 %; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ 40–100 %; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ 40–100 %; [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) |
| Full charge once | ✅ | ⚠️ [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ❌ [needs the charge limit](/devices/onexplayer-x2-mini-pro#charge-limit) | ⚠️ [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) | ⚠️ [desktop only](/devices/asus-rog-xbox-ally-x#steam-gaming-mode) |
| **Display and sound** | | | | | | |
| Screen brightness | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Volume | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| Refresh rate | ⚠️ [KDE Plasma only](#refresh-rate) | ⚠️ [KDE Plasma only](#refresh-rate) | ⚠️ [KDE Plasma only](#refresh-rate) | ⚠️ [KDE Plasma only](#refresh-rate) | ⚠️ [KDE Plasma only](#refresh-rate) | ⚠️ [KDE Plasma only](#refresh-rate) |
| HDR on/off | ❌ [why](#hdr) | ❌ [why](#hdr) | ❌ [why](#hdr) | ❌ [why](#hdr) | ❌ [why](#hdr) | ❌ [why](#hdr) |
| **Buttons and controller** | | | | | | |
| Hardware button opens voltaire | ✅ Armoury Crate button | ✅ Armoury Crate or Library button | ✅ Keyboard, OneXPlayer or Home button | ❌ [why](/devices/asus-rog-ally#buttons) | ✅ Armoury Crate or Command Center button | ✅ Armoury Crate or Library button |
| Controller vibration strength | — | ❌ [why](/devices/asus-rog-xbox-ally-x#controller-settings) | ✅ off to 5 | ❌ | ❌ | ❌ |
| Controller power saving | — | ✅ | — | ✅ | ✅ | ✅ |
| **Firmware settings** | | | | | | |
| Firmware switches | ✅ POST boot sound, panel overdrive | ✅ POST boot sound, controller power saving | ❌ [why](/devices/onexplayer-x2-mini-pro#firmware-settings) | ✅ POST boot sound, controller power saving | ✅ POST boot sound, controller power saving | ✅ POST boot sound, controller power saving |
| **Telemetry** | | | | | | |
| Temperatures, power, load, clocks, memory, network | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |
| NPU power and load | ✅ | ✅ | ❌ [why](/devices/onexplayer-x2-mini-pro#npu-telemetry) | — | — | — |
| Up to an hour of history | ✅ | ✅ | ✅ | ✅ | ✅ | ✅ |

The ranges above are what each machine's kernel reports today. Each device's
page has the details: what to install, the numbers for each profile, and what
does not work yet.

## On every device

### Refresh rate

The refresh-rate control, and the option to switch rate with the power source,
work on **KDE Plasma** only. A screen's video mode belongs to the desktop, and
KDE's is the one voltaire can drive. Other desktops get no refresh-rate
control. In Steam Gaming Mode it is hidden, because Steam's Quick Access menu
sets the refresh rate there.

Brightness and volume work on every desktop and in Gaming Mode.

### HDR

voltaire has no HDR switch on any device. Only the desktop (or gamescope, in
Gaming Mode) can turn HDR on or off, and each does it differently, so use your
desktop's display settings, or Steam's in Gaming Mode. Whether HDR is possible
at all depends on the screen: the ROG Flow Z13's panel does not support it,
and the X2 Mini Pro's does.

## A machine that is not listed

An AMD machine that is not listed runs with
[generic AMD support](/devices/generic-amd): the firmware's own power
profiles, CPU boost and telemetry, and nothing whose safe values depend on the
machine.

Any other machine is not supported yet, and voltaire does not start on it:
the daemon and the command line stop with
`no device file matches this machine`, followed by the machine's firmware
vendor and model names and its CPU vendor. To ask for a machine, open an issue
on [GitHub](https://github.com/voltaire-app/voltaire/issues) with that line.
Adding a machine means writing a device file that describes its hardware
([Device Files](/dev/device-files)).
