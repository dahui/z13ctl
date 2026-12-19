# Voltaire

Power limits, performance profiles, fan curves, RGB lighting, the battery
charge limit and firmware switches for ASUS and OneXPlayer laptops and
handhelds on Linux — the settings the vendor's Windows app would otherwise
own.

> **Formerly z13ctl and z13gui.** The two projects merged and were renamed for
> 2.0 because they now ship together and support more than the ROG Flow Z13.
> Your settings, profiles and scripts carry over:
> [Upgrading from z13ctl](https://voltaire-app.github.io/voltaire/migrating-from-z13ctl).

[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)

voltaire comes as two programs in one package: **`voltaire-gui`**, a
touch-friendly overlay that works on the desktop and in Steam Gaming Mode
(by touch, mouse or the built-in controller), and **`voltaire`**, the
command-line tool whose background daemon keeps your settings in force
through reboots, suspends and the firmware's own resets. It talks to the
kernel's interfaces directly (asus-wmi, asus-armoury, hidraw, amdgpu,
ryzen_smu): no kernel patches of its own, and nothing runs as root after a
one-time `sudo voltaire setup`.

## Supported devices

| Device | |
|---|---|
| [ASUS ROG Flow Z13 (2025)](https://voltaire-app.github.io/voltaire/devices/asus-rog-flow-z13-2025) | |
| [ASUS ROG Xbox Ally X](https://voltaire-app.github.io/voltaire/devices/asus-rog-xbox-ally-x) | |
| [OneXPlayer X2 Mini Pro](https://voltaire-app.github.io/voltaire/devices/onexplayer-x2-mini-pro) | |
| [ASUS ROG Ally](https://voltaire-app.github.io/voltaire/devices/asus-rog-ally) | not yet tested on hardware |
| [ASUS ROG Ally X](https://voltaire-app.github.io/voltaire/devices/asus-rog-ally-x) | not yet tested on hardware |
| [ASUS ROG Xbox Ally](https://voltaire-app.github.io/voltaire/devices/asus-rog-xbox-ally) | not yet tested on hardware |
| [Other AMD machines](https://voltaire-app.github.io/voltaire/devices/generic-amd) | firmware profiles, CPU boost and monitoring; power limits on opt-in |

Not every feature works on every machine. The
[compatibility table](https://voltaire-app.github.io/voltaire/devices/) shows
what works on yours, and why something does not. Machines with an Intel
processor are not supported yet.

## What it does

- **Performance profiles**: switch between the firmware's profiles, or save
  your own with their own power limits, fan curve and undervolt, and use one
  on the charger and another on battery.
- **Power limits (TDP)**, kept in force when the firmware resets them.
- **Fan curves**: draw your own, or start from a preset.
- **CPU undervolt and boost.**
- **RGB lighting**: keyboard, lightbar or joystick rings, depending on the
  machine.
- **Battery**: a charge limit, with a one-time charge to full.
- **Buttons and controller**: open voltaire with a hardware button and drive
  it with the built-in controller; Steam keeps its own controls in Gaming
  Mode.
- **Monitoring**: temperatures, power draw, clocks, fans and battery, with up
  to an hour of history.
- **Plugins**: add controls, or support for hardware voltaire does not know,
  without changing voltaire itself.

> [!TIP]
> **New to Linux? Use voltaire-gui.** Press your device's hardware button, or
> open **Voltaire** from your app menu, and change everything by touch, mouse
> or controller. The command line is there for scripting and fine tuning; you
> never need it.

## Install

```sh
# Arch Linux (AUR)
yay -S voltaire-bin

# Debian / Ubuntu
sudo apt install ./voltaire_*.deb

# Fedora / RHEL
sudo dnf install ./voltaire_*.rpm

# Manual (from release tarball)
tar xzf voltaire_*_linux_amd64.tar.gz
sudo install -Dm755 voltaire /usr/local/bin/voltaire
sudo install -Dm755 voltaire-gui /usr/local/bin/voltaire-gui
sudo voltaire setup
```

The packages run `voltaire setup` for you. See the
[Installation guide](https://voltaire-app.github.io/voltaire/installation) for
the systemd services, source builds and uninstalling.

## Quick start

```sh
# What this machine offers, and what it is doing now
voltaire status

# Switch firmware profile (the names are your machine's: see --list)
voltaire profile --list
voltaire profile --set balanced

# Set the power limits to 25 W (the daemon keeps them in force)
voltaire tdp --set 25

# Cap the battery charge at 80%
voltaire batterylimit --set 80

# Lighting
voltaire apply --color cyan --brightness high
voltaire apply --mode breathe --color red --speed slow
voltaire off

# A different profile on the charger and on battery.
# --profile stores a setting without applying it, so you can build the
# battery profile while plugged in.
voltaire profile --create battery
voltaire tdp --set 15 --profile battery
voltaire autoswitch --ac balanced --battery battery
```

A command for something your machine lacks says so. Ranges and names come
from the machine itself: `voltaire tdp --get` prints the current power
limits and the range each accepts.

## Documentation

Full documentation at **<https://voltaire-app.github.io/voltaire>**

- [Supported devices](https://voltaire-app.github.io/voltaire/devices/)
- [Installation](https://voltaire-app.github.io/voltaire/installation)
- [Quick Start](https://voltaire-app.github.io/voltaire/quick-start)
- [Upgrading from z13ctl](https://voltaire-app.github.io/voltaire/migrating-from-z13ctl)
- [The GUI](https://voltaire-app.github.io/voltaire/guide/gui)
- [Commands](https://voltaire-app.github.io/voltaire/reference/commands)
- [Daemon](https://voltaire-app.github.io/voltaire/reference/daemon)
- [Plugins and Device Overrides](https://voltaire-app.github.io/voltaire/guide/plugins)
- [Go API](https://voltaire-app.github.io/voltaire/dev/go-api)
- [Writing a Plugin](https://voltaire-app.github.io/voltaire/dev/plugins)
- [Contributing](https://voltaire-app.github.io/voltaire/dev/contributing)

What changed in each release: [CHANGELOG.md](CHANGELOG.md).

## License

Apache 2.0, see [LICENSE](LICENSE). The GUI embeds the Inter typeface under
the SIL Open Font License ([LICENSE-Inter.txt](internal/gui/fonts/LICENSE-Inter.txt)).
