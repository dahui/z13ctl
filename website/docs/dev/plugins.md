---
title: Writing a Plugin
---

# Writing a Plugin

A plugin is a separate program that gives voltaire hardware support it does
not have built in: a fan controller on an out-of-tree driver, a vendor's
lighting protocol, CPU controls voltaire leaves to the system. The daemon
starts it, speaks to it over a pipe, and wraps it in the same driver
interfaces a compiled-in driver implements, so the rest of voltaire (the
safety rules, the CLI, the GUI, custom profiles) cannot tell the two apart.

Write a plugin rather than a [driver](/dev/writing-a-driver) when the
hardware support should live outside voltaire's own tree: it depends on an
out-of-tree kernel module, it is specific to one machine or one user, or you
want to release it on your own schedule. A plugin can be written in any
language that reads and writes lines of JSON; the Go SDK does the protocol
for you.

The amd-pstate plugin (energy preference and frequency limits of AMD CPUs,
carried by custom profiles) and `examples/plugins/fakehw` in voltaire's
repository are complete examples.

## How a plugin reaches a machine

A plugin runs only when the device file voltaire matched to the machine
names it, in one of two ways:

- **A capability plugin** serves a whole capability block: its `method` is
  `plugin:<id>` (`[fans] method = "plugin:oxp-ec"`). It may serve fans, power
  limits, firmware profiles, lighting, toggles, the battery, rumble,
  telemetry and buttons.
- **A feature plugin** adds controls beside the firmware toggles:
  `[toggles] plugins = ["amd-pstate"]`. Its controls are named
  `<plugin>.<name>` (`amd-pstate.epp`) everywhere.

The device file that names it comes from the plugin itself (a `devices/`
directory beside its manifest, for a machine voltaire does not describe) or
from an overlay that extends one of voltaire's own files, for a machine it
does. voltaire's built-in device files never name a plugin. See
[Plugin-backed capabilities](/dev/device-files#plugin-backed-capabilities)
and [Overriding a device file](/dev/device-files#overriding-a-device-file).
A feature plugin attached to the ROG Flow Z13:

```toml
# ~/.config/voltaire/devices/amd-pstate.toml
[device]
extends = "asus-rog-flow-z13-2025"

[toggles]
plugins = ["amd-pstate"]
```

## Where plugins live

| Where | Who installs it | Granted permissions |
|---|---|---|
| `/usr/share/voltaire/plugins/<id>/` | A package | When the machine's device file names it, if only root can change its files |
| `~/.config/voltaire/plugins/<id>/` | The user | Only after `sudo voltaire setup --user-plugins` |

The directory's name is the plugin's id. A user's plugin with the id of a
packaged one is the one that runs. Inside the directory:

```
amd-pstate/
  plugin.toml          the manifest
  bin/amd-pstate       the program (any path inside the directory)
  devices/*.toml       device files it ships (optional)
```

A packaged plugin is trusted only when its directory, manifest, program,
device files and every directory above them are owned by root and writable
by nobody else; setup ignores one that is not, and says why.

The daemon notices a plugin being installed, updated or removed within a few
seconds and [reloads](/reference/daemon#reloading); `voltaire reload` does it
at once. A value the daemon set through a plugin that is going away is
handed back first, while the plugin still runs.

## The manifest

```toml
# plugin.toml
id = "amd-pstate"
name = "AMD P-State"
version = "0.1.0"
protocol = 1
exec = ["bin/amd-pstate"]
classes = ["toggles"]

[[perms]]
kind = "sysfs"
dir = "/sys/devices/system/cpu/cpufreq/policy*"
files = ["energy_performance_preference", "scaling_min_freq", "scaling_max_freq"]
write = true
why = "energy preference and frequency limits of every CPU policy"
```

| Key | Meaning |
|---|---|
| `id` | Lower case, digits and `-`; the directory's name, the `plugin:<id>` method, the controls' prefix |
| `name`, `version` | For display and the log |
| `protocol` | The protocol version it speaks: `1` |
| `exec` | The program and its arguments. A relative program is inside the plugin's directory |
| `classes` | Every class it can serve: `fans`, `power`, `profiles`, `lighting`, `toggles`, `battery`, `rumble`, `telemetry`, `buttons`. A device file may give it only these |
| `[[perms]]` | What it asks setup to grant. See [Permissions](#permissions) |

`voltaire plugins check <dir>` loads a plugin directory as the daemon would,
with its device files, and lists what it asks setup to grant.

## Lifecycle

Only the daemon starts plugins. The CLI without the daemon, and setup,
report a plugin-backed capability as unavailable.

1. **Start.** The daemon runs `exec` as the user, with the daemon's
   environment, its stdin and stdout as the protocol pipe. Lines on stderr
   go to the daemon's log (20 lines per 10 seconds; more are dropped and
   counted).
2. **Hello.** The daemon's first request is `hello`, carrying each device
   file block the plugin serves with its `params` table. The plugin finds its
   hardware and answers with its description: the fan shape, the lighting
   zones, the controls. **That description holds for the daemon's life**; a
   plugin that restarts and describes itself differently is stopped for
   good. A class that cannot work on this machine goes in `unavailable` with
   the reason, which clients show in place of the control.
3. **Requests.** Each has a deadline. A plugin that misses one is stopped and
   restarted, and everything it serves fails at once until it is back, so a
   handler must never block on anything slower than its hardware.

   | Request | Deadline |
   |---|---|
   | `hello` | 5 s |
   | Reads (`*.get`, `fans.rpm`, …) | 1 s |
   | Lighting | 1 s |
   | `telemetry.sample` | 750 ms (the sampler runs at 1 Hz) |
   | Writes (`*.set`, `*.apply`) | 3 s |
   | Releases (`fans.release`, `toggles.release`) | 2 s |

   While the machine is going to sleep, every deadline is cut to the time
   left before it does.
4. **Restart.** A plugin that exits, or is stopped, is restarted after 0.5,
   1, 2, 4, 8, 16, then every 30 seconds; two minutes up resets the count.
   When it is back the daemon re-applies what it owns: lighting, the charge
   limit, the vibration strength and the active profile's control values.
   The fan curve and power limits come back through the daemon's
   [reconcile watcher](/reference/daemon#custom-fan-curve-reconciliation).
   If a plugin serving fans goes down while the power limit is above the
   device's safe maximum, the daemon lowers it until the fans are back.
5. **Sleep and resume.** `sleep` and `resume` notifications arrive with the
   machine's.
6. **Shutdown.** A `shutdown` notification, then the pipe closes; after 2
   seconds `SIGTERM`, after another `SIGKILL`. The daemon does not touch the
   hardware when a plugin stops, so a plugin that must hand its hardware back
   to firmware does it on shutdown.

`voltaire plugins status` shows each plugin's state, restarts and why it is
down.

## The protocol

One JSON object per line, in both directions, at most 1 MiB. The daemon
sends requests and the `sleep`, `resume` and `shutdown` notifications; the
plugin answers each request once, in any order, and may send `button`
notifications.

```json
{"id":1,"op":"hello","args":{"protocol":1,"plugin":"amd-pstate","device":"asus-rog-flow-z13-2025","classes":{"toggles":{"params":{}}}}}
{"id":1,"ok":true,"result":{"protocol":1,"plugin":"amd-pstate","describe":{"classes":["toggles"],"toggles":[{"id":"epp","label":"Energy preference","kind":"choice","choices":[{"value":0,"label":"Performance"},{"value":1,"label":"Responsive"}],"group":"CPU","tunable":true}]}}}
{"id":2,"op":"toggles.set","args":{"id":"epp","value":1}}
{"id":2,"ok":true}
{"id":3,"op":"toggles.get","args":{"id":"mode"}}
{"id":3,"error":"amd_pstate/status: no such file","code":"unsupported"}
```

A request has an `id` and an `op`; a response has the request's `id` and
`ok` with a `result`, or an `error` with an optional `code`; a notification
has an `op` and no `id`. Fields are only ever added: ignore a field you do
not know, and answer an op you do not know with `code: "unsupported"`.

| Code | Meaning |
|---|---|
| `unsupported` | Not implemented, or not on this machine; the daemon skips it as it would for a built-in driver |
| `not-offered` | A firmware profile name the plugin does not offer |
| `bad-request` | Malformed, or before `hello` |
| `protocol` | `hello` named a protocol or id the plugin does not answer to; the daemon does not restart it |

The ops, by class:

| Class | Ops |
|---|---|
| fans | `fans.rpm`, `fans.mode`, `fans.apply`, `fans.live`, `fans.release` |
| power | `power.read`, `power.apply` |
| profiles | `profiles.get`, `profiles.set` |
| lighting | `lighting.apply`, `lighting.off`, `lighting.brightness`, `lighting.present`, `lighting.reopen` |
| toggles | `toggles.get`, `toggles.set`, `toggles.pending`, `toggles.release` |
| battery | `battery.limit`, `battery.set-limit`, `battery.status` |
| rumble | `rumble.get`, `rumble.set` |
| telemetry | `telemetry.sample` |
| buttons | (the plugin sends `button` notifications) |

The payload of each is in the [Plugin SDK reference](/dev/api-go#plugin-sdk-api-plugin).

## The Go SDK

`github.com/voltaire-app/voltaire/api/v2/plugin` speaks the protocol. A plugin is a
`plugin.Plugin` handed to `plugin.Serve`, with a handler for each class it
serves:

```go
func main() {
	var p *pstate
	err := plugin.Serve(&plugin.Plugin{
		ID: "amd-pstate",
		Init: func(hello plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
			params := hello.Classes[plugin.ClassToggles].Params
			var err error
			if p, err = newPstate(params); err != nil {
				return plugin.Describe{Unavailable: map[string]string{
					plugin.ClassToggles: "no amd-pstate CPU policies: " + err.Error(),
				}}, nil
			}
			return plugin.Describe{Toggles: p.specs()}, nil
		},
		Toggles: handler{&p},
	})
	if err != nil {
		log.Fatal(err)
	}
}
```

- Handlers run one at a time, in the order requests arrive, so a plugin needs
  no locking of its own; set `Concurrent` to run each in its own goroutine.
- Return `plugin.ErrUnsupported` for an op that does not apply, and
  `plugin.ErrNotOffered` for a profile name you do not offer.
- `OnSleep`, `OnResume` and `OnShutdown` run on those notifications.
- `Host.Press(id)` sends a button press, for a button `Init` described.

## Controls

A plugin's controls are toggles: on the Settings page, in `voltaire feature`,
and, when tunable, in custom profiles.

| Field | Meaning |
|---|---|
| `kind` | `bool` (a switch), `choice` (`choices`, each a fixed `value` and a `label`) or `range` (`min`, `max`, `step`, `unit`) |
| `group` | The card it is drawn in on the Settings and Profiles pages (`CPU`) |
| `read_only` | A value shown and never written |
| `tunable` | A custom profile may carry a value for it |
| `slot` | One of the GUI's controls to draw it with instead of in its group card: a quickbar control id (`cpu-boost`, `lighting`, `tdp`, `profile`, `battery`, `charge-once`, `autoswitch`, `undervolt`, `brightness`, `refresh-rate`, `volume`, `rumble`) |
| `replace` | Take the slot's control's place, where voltaire does not drive it itself; elsewhere it is drawn beside it |
| `quick` | Offer it for the drawer: an entry the user shows, hides and moves in Settings → Quickbar, by default right after the slot's control |

Give a choice's values meanings that do not depend on the machine (amd-pstate
numbers its energy preferences 0 to 5 whichever the kernel offers), since a
custom profile stores the number.

**A tunable control is owned by the system until a profile sets it.** A
profile that carries a value has it applied while the profile is active, put
back by the daemon if something else changes it, and handed back with
`toggles.release` when the user leaves the profile or removes the value.
Release puts back what was there before your first write (record it when you
write), and only where your value is still in place: something else may have
taken the control back since. A release of a control you never wrote is a
no-op.

**Slots** put a plugin's controls where a user looks for them: an energy
preference beside the CPU boost switch rather than on the Settings tab. The
full window draws every control in a slot, in the card where that control
lives. A `quick` one is also offered for the drawer as an entry of its own:
it starts right after the slot's control, shown only if that control is in
the device's default drawer, and the user turns it on, off or moves it in
Settings → Quickbar. A control in a slot is not repeated on the Settings
tab.

`replace` hides the built-in control only where voltaire is not driving it:
the device has no such capability, or your plugin serves that capability's
class (`[lighting] method = "plugin:<id>"`, say). A control voltaire still
restores and keeps in force is never hidden, so two things never write one
setting with only one of them on screen; there, your control is drawn beside
it. On a device without the capability at all, your controls are the slot's
whole content, and the user can add that control to their drawer. A slot an
older voltaire does not know leaves the control in its group card.

A feature plugin's `params` come from the device file's
`[toggles.plugin_params.<id>]` table.

## Permissions

Plugins run as the user, as the daemon does, and voltaire never runs
anything as root for them. A plugin asks for access to device files in its
manifest's `[[perms]]`, and `voltaire setup` grants it there with the rest of
the machine's grants: udev rules, plus a pass at every boot.

| `kind` | Grants | Keys |
|---|---|---|
| `hidraw` | One interface of a USB device's hidraw node | `usb` (`vid:pid`), `interface` (required), `write` |
| `input` | An evdev node, read-only | `name`, `usb`, `interface` |
| `sysfs` | Attribute files of a device in a named class | `class` (`hwmon`, `leds`, `power_supply`, `platform`, `hid-driver`), `match` (the device's name), `files`, `write` |
| `sysfs` | Attribute files in any directory under `/sys` | `dir` (a glob), `files`, `write` |

Every entry has a `why`, written beside the grant and printed by setup.
A named class gets a udev rule, so a device that appears later is granted
when it does; a `dir` is granted by the boot pass alone.

What no manifest gets, whoever installed it:

- `/sys/kernel/{debug,tracing,security,config}`, `/sys/firmware`,
  `/sys/power`, `/sys/fs` and `/sys/module`; a `dir` whose first two levels
  under `/sys` are not named literally, with more than three globs, or with
  `..`; and the attributes that rebind or remove devices (`bind`, `unbind`,
  `remove`, `new_id`, `driver_override`, …). The boot pass checks again what a
  glob found, after following links.
- An input node that is writable, or that can reach a typing keyboard; a
  hidraw grant without its interface.

A packaged plugin's `[[perms]]` are granted when the machine's device file
names it. A user's plugin is granted only when an administrator opts in:

```sh
sudo voltaire setup --user-plugins          # the plugins of the user running sudo
sudo voltaire setup --user-plugins=alex     # a named user's
sudo voltaire setup --user-plugins=none     # take it back
```

Setup never opens that user's files as root: it runs `voltaire plugins
report` as the user and checks what comes back as it would a manifest. The
choice is recorded in the boot service, so the boot pass repeats it.

::: danger A plugin that writes power or fan files is outside voltaire's safety rules
voltaire's thermal rules (a fan floor before any power limit above the
device's safe maximum) apply to what goes through voltaire. A plugin granted
the power-limit, fan or cpufreq files can write them directly, and nothing
in voltaire stops it. Serve power and fans as capability classes instead, so
the daemon's rules sit in front of them, and grant write access only to what
the plugin must write itself.
:::

## Safety

A plugin that serves `power` or `fans` sits below voltaire's safety engine
like a built-in driver: the daemon puts the fan floor in place before any
power limit above the device's safe maximum, and refuses the limit if the
floor does not take. The numbers are the device file's (the fan curve's
shape, the power envelope); a plugin's description must match them, and a
plugin whose fan shape does not is refused. A plugin can reach no class it
was not given.

## Packaging

Install the plugin's directory to `/usr/share/voltaire/plugins/<id>/`, owned
by root and writable only by root, and have the package's post-install run
`voltaire setup --perms-only` so the grants are made (voltaire's own packages
do the same). The plugin's `devices/` files describe machines voltaire does
not know; for one it does, document the overlay a user adds, as amd-pstate
does.

Build against the `api` module (`github.com/voltaire-app/voltaire/api/v2`), which
holds the SDK and nothing else of voltaire's.
