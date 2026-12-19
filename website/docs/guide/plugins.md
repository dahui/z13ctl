---
title: Plugins and Device Overrides
description: Install plugins that add hardware support or controls, and change what voltaire knows about your machine with a device file of your own.
---

# Plugins and Device Overrides

voltaire can be extended without changing voltaire itself, in two ways:

- **Plugins** are separate programs that add hardware support or controls,
  such as the CPU's energy preference and frequency limits.
- **Device overrides** change what voltaire knows about your machine: its
  limits, its fan curve, which plugins it uses.

## Plugins {#plugins}

A plugin is installed either by a package, for everyone, or by you, for
yourself. A plugin only runs on a machine whose device data names it: a
plugin for a machine voltaire does not support brings that machine's
description with it, and a plugin that adds controls to a machine voltaire
already supports is attached with a small [override](#overriding-device-data).
The plugin's own instructions say which.

To install one for yourself, put its directory under
`~/.config/voltaire/plugins/` (most plugins have a `make install-user`), then
give it the access it asks for. That takes an administrator, once:

```sh
sudo voltaire setup --user-plugins
```

Setup prints what each plugin is granted and why. voltaire notices the new
plugin on its own within a few seconds; you do not need to restart anything.

### In the GUI

A plugin's controls appear on the full window's **Settings** tab, in a card
named for what they control (**CPU**, say). Values that are read-only are
shown without a control.

Some sit with voltaire's own controls instead: the amd-pstate plugin's
energy preference is beside **CPU boost** on the Dashboard. A plugin may also
offer a control for the drawer; it is listed in Settings → **Quickbar**,
where you turn it on or off and move it like any section (see
[Drawer sections](/guide/gui-configuration#drawer-sections)).

Controls a custom profile can hold also appear on the **Profiles** tab. See
[Custom profiles](/guide/profiles-and-power#custom-profiles).

When a plugin is removed, its controls disappear from both tabs.

### On the command line

```sh
voltaire plugins list                 # what is installed, and what each serves
voltaire plugins status               # how each one is running
voltaire plugins check                # whether your plugins and overrides load
voltaire feature --list               # every control, a plugin's included
voltaire feature --set amd-pstate.epp=efficient
voltaire reload                       # pick up a change at once
```

A plugin's controls are named `<plugin>.<name>`. See
[plugins](/reference/commands#plugins) and
[feature](/reference/commands#feature).

### Things to know

- **A plugin runs as you**, started by voltaire's daemon. It can do anything
  you can, plus what setup granted it. Install plugins you trust.
- **Removing a plugin** hands back anything it set through voltaire first
  (the energy preference goes back to power-profiles-daemon's, say). Custom
  profiles keep their values for it, for when it returns.
- **If a plugin stops responding**, voltaire restarts it and puts its settings
  back. `voltaire plugins status` says why it stopped.
- **Without the daemon**, a plugin's controls are unavailable: only the
  daemon runs plugins.
- **`sudo voltaire setup --user-plugins=none`** takes back what your plugins
  were granted.
- A plugin installed by a package is granted without `--user-plugins`, and
  only if nobody but root can change its files.

::: warning Plugins with access to power or fan files
voltaire's thermal rules, which keep the fans up before any power limit
above the machine's safe maximum, cover what goes through voltaire. A plugin
granted direct access to power-limit or fan files is outside them. Check
what setup prints before you grant it.
:::

## Overriding device data {#overriding-device-data}

Everything voltaire knows about a machine comes from its device file: the
power limits and the safe maximum above which the fans are held up, the fan
curve's shape, the firmware profiles, which plugins it uses. You can change
any of it with a file of your own in `~/.config/voltaire/devices/`.

An **overlay** changes some keys of voltaire's file and keeps the rest. Your
machine's file is named in the daemon's log when it starts (`device assembled`,
with its `id`), and is the last part of its [device page's](/devices/)
address. This one attaches the amd-pstate plugin to the 2025 ROG Flow Z13:

```toml
# ~/.config/voltaire/devices/amd-pstate.toml
[device]
extends = "asus-rog-flow-z13-2025"

[toggles]
plugins = ["amd-pstate"]
```

A table in an overlay merges key by key; a list or a single value replaces
the original's. A file that takes the original's `id` instead of extending it
**replaces** it whole. Every key is described in the
[device file reference](/dev/device-files).

voltaire picks up a new, changed or deleted file within a few seconds. If the
file has a mistake, voltaire keeps what it is running and says why: in the
daemon's log, and from `voltaire reload` or `voltaire plugins check`.

::: danger Power and fan overrides are at your own risk
The power limits, the safe maximum and the fan curve in voltaire's device
files are measured for each machine; they are what keep a sustained load
from overheating it. An override can change them, and voltaire then enforces
your numbers. Where the kernel reports its own limits (the power-limit range
on newer ASUS kernels, the fan curve's size), those still win whatever the
file says. Where it reports none, nothing checks your values but you.
:::

### Things to know

- `voltaire status` lists every override in use, and the daemon logs each
  one with the keys it changed when it starts or reloads.
- Overrides are per user, like the rest of voltaire's settings.
- **Setup does not grant anything for your files.** `sudo voltaire setup`
  grants what voltaire's own device file declares, plus what plugins ask for
  (yours only with `--user-plugins`), because a file any user can write must
  not decide what root grants. Something your file adds that voltaire's own
  file does not declare, such as fans on a machine whose file has none, gets
  no access from setup, so its writes fail with "permission denied".
- Delete the file to go back to voltaire's own description.
