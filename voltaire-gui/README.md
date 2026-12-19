# voltaire-gui

GTK4 overlay drawer for [Voltaire](https://github.com/voltaire-app/voltaire) on
Wayland. Formerly **z13gui**.

[![License](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](../LICENSE)

![voltaire-gui](../assets/screen3.png)

`voltaire-gui` is the graphical side of Voltaire — a slide-out drawer opened by
your device's hardware button (the Armoury Crate button on ASUS machines),
or from your app menu. It renders as a Wayland layer-shell
overlay (KDE Plasma, Hyprland, Sway), as a transparent click-through overlay on
compositors without layer-shell (GNOME — see
[Desktop support](https://voltaire-app.github.io/voltaire/guide/gui#desktop-support)), or as a
gamescope X11 overlay in Steam Gaming Mode. All hardware communication goes
through the voltaire daemon.

## Install

`voltaire-gui` ships in the same package as the `voltaire` CLI and daemon, so
installing Voltaire installs both:

```sh
# Arch Linux (AUR)
yay -S voltaire-bin

# Debian / Ubuntu
sudo apt install ./voltaire_*.deb

# Fedora / RHEL
sudo dnf install ./voltaire_*.rpm

# Manual (from release tarball, which carries both binaries)
tar xzf voltaire_*_linux_amd64.tar.gz
sudo install -Dm755 voltaire /usr/local/bin/voltaire
sudo install -Dm755 voltaire-gui /usr/local/bin/voltaire-gui
sudo voltaire setup
```

See the [Installation guide](https://voltaire-app.github.io/voltaire/installation)
for systemd service setup, source builds, and uninstall instructions.

## Quick Start

Press your device's hardware button (the **Armoury Crate button** on ASUS
machines; [Buttons and controllers](https://voltaire-app.github.io/voltaire/guide/buttons-and-controllers)
has the rest), or open **Voltaire** from your app menu. Press the button
again, click outside, or press Escape to close it. The built-in controller
navigates it on a handheld.

The drawer holds the quick controls: firmware and custom profile selection
(or a single TDP slider on devices that have one), AC/battery autoswitch,
battery charge limit and RGB lighting, with screen brightness, volume, refresh
rate, CPU boost, controller vibration and more available as extras. The
defaults vary by device; which sections appear, and in what order, is yours to
choose.

**Double-press** the button, or tap the expand button at the bottom of the
drawer, to open the full window. Its **Dashboard** charts live telemetry
beside the same controls; **Profiles** edits custom profiles (power limits,
fan curve, undervolt and plugin controls); **Settings** holds the firmware switches, the quickbar
layout and voltaire's own preferences. All changes go to the voltaire daemon
and persist across reboots.

## Documentation

Full documentation at **<https://voltaire-app.github.io/voltaire>**

- [Installation](https://voltaire-app.github.io/voltaire/installation)
- [GUI Overview](https://voltaire-app.github.io/voltaire/guide/gui)
- [Quick Start](https://voltaire-app.github.io/voltaire/quick-start)
- [Configuration](https://voltaire-app.github.io/voltaire/guide/gui-configuration)
- [Theming](https://voltaire-app.github.io/voltaire/guide/themes)
- [Migrating from z13gui](https://voltaire-app.github.io/voltaire/migrating-from-z13ctl)
- [Contributing](https://voltaire-app.github.io/voltaire/dev/contributing)

## License

[Apache 2.0](../LICENSE)
