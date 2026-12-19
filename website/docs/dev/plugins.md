---
title: Writing a Plugin
description: Hardware support outside voltaire's tree — two worked plugins, the manifest, lifecycle, protocol, Go SDK, controls, permissions and packaging.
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
repository are complete examples. fakehw is the runnable reference: it
serves fans, power limits, a battery and four controls from plain files, and
is the plugin voltaire's own integration test runs.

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

## Where plugins live

| Where | Who installs it | Granted permissions |
|---|---|---|
| `/usr/share/voltaire/plugins/<id>/` | A package | When a device file setup reads names it, if only root can change its files; when only a user's overlay names it, after `--user-plugins` |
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

## Walkthrough: a feature plugin

This builds `gpu-perf`, a plugin that adds one control: amdgpu's
performance level (`power_dpm_force_performance_level`), which holds the
integrated GPU at its lowest or highest clocks or leaves the choice to the
driver. The control is **tunable**, so a custom profile can carry it, and
it sits in the TDP control's **slot**. Its manifest and program are
`examples/plugins/gpu-perf` in the repository, built, linted and tested
(its release rule against a fake attribute) with the rest of the tree, so
what is shown here is what compiles against today's SDK.

### 1. The manifest

<!-- file: examples/plugins/gpu-perf/plugin.toml -->
```toml
# plugin.toml
id       = "gpu-perf"
name     = "GPU performance level"
version  = "0.1.0"
protocol = 1
exec     = ["bin/gpu-perf"]
classes  = ["toggles"]

[[perms]]
kind  = "sysfs"
dir   = "/sys/class/drm/card*/device"
files = ["power_dpm_force_performance_level"]
write = true
why   = "the integrated GPU's performance level"
```

Every key but `[[perms]]` is required. `classes` is what a device file may
give the plugin; a feature plugin serves `toggles`. The `[[perms]]` entry
asks setup to make the attribute writable by voltaire's group (the daemon
and its plugins run as the user); [Permissions](#permissions) has what
may be asked for.

### 2. The program

Start a module and add the SDK:

```sh
mkdir gpu-perf && cd gpu-perf
go mod init example.com/gpu-perf
go get github.com/voltaire-app/voltaire/api/v2
```

`main.go`, whole:

<!-- file: examples/plugins/gpu-perf/main.go -->
```go
// Command gpu-perf is a voltaire feature plugin: amdgpu's performance level
// as a control a custom profile can carry.
package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

// levels are the values the control takes, in the kernel's words. A custom
// profile stores the index, so the order never changes.
var levels = []string{"auto", "low", "high"}

func main() {
	g := &gpu{}
	err := plugin.Serve(&plugin.Plugin{
		ID:      "gpu-perf",
		Init:    g.init,
		Toggles: g,
	})
	if err != nil {
		log.Fatal(err)
	}
}

// gpu is one card's power_dpm_force_performance_level.
type gpu struct {
	attr  string // the attribute
	state string // where the value before our first write is kept
}

var cardRe = regexp.MustCompile(`^card\d+$`)

func (g *gpu) init(hello plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
	unavailable := func(why string) (plugin.Describe, error) {
		return plugin.Describe{Unavailable: map[string]string{plugin.ClassToggles: why}}, nil
	}
	card, _ := hello.Classes[plugin.ClassToggles].Params["card"].(string)
	if card == "" {
		card = "card0"
	}
	if !cardRe.MatchString(card) {
		return unavailable(fmt.Sprintf("params.card %q is not a DRM card name such as card1", card))
	}
	g.attr = "/sys/class/drm/" + card + "/device/power_dpm_force_performance_level"
	if _, err := os.Stat(g.attr); err != nil {
		return unavailable("no amdgpu performance level for " + card)
	}
	run := os.Getenv("XDG_RUNTIME_DIR")
	if run == "" {
		return unavailable("XDG_RUNTIME_DIR is not set, so a release could not find what to restore")
	}
	g.state = filepath.Join(run, "voltaire-gpu-perf")
	if err := os.MkdirAll(g.state, 0o700); err != nil {
		return plugin.Describe{}, err
	}

	choices := []plugin.ToggleChoice{{Value: 0, Label: "Automatic"}, {Value: 1, Label: "Lowest clocks"}, {Value: 2, Label: "Highest clocks"}}
	return plugin.Describe{Toggles: []plugin.ToggleSpec{{
		ID: "level", Label: "GPU performance", Kind: plugin.KindChoice, Choices: choices,
		Description: "Hold the integrated GPU at its lowest or highest clocks, or let the driver choose.",
		Group:       "GPU", Tunable: true, Slot: "tdp", Quick: true,
	}}}, nil
}

// read is the attribute's current word.
func (g *gpu) read() (string, error) {
	b, err := os.ReadFile(g.attr)
	return strings.TrimSpace(string(b)), err
}

func (g *gpu) Get(id string) (int, error) {
	if id != "level" {
		return 0, plugin.ErrUnsupported
	}
	cur, err := g.read()
	if err != nil {
		return 0, err
	}
	if i := slices.Index(levels, cur); i >= 0 {
		return i, nil
	}
	return 0, fmt.Errorf("the performance level is %q, which this plugin does not offer", cur)
}

// Set writes a level. The value there before the first write is kept in
// "captured" until a release, and the word written in "wrote", so a release
// can tell whether the value is still ours.
func (g *gpu) Set(id string, v int) error {
	if id != "level" {
		return plugin.ErrUnsupported
	}
	if v < 0 || v >= len(levels) {
		return fmt.Errorf("level %d is not one of 0–%d", v, len(levels)-1)
	}
	captured := filepath.Join(g.state, "captured")
	if _, err := os.Stat(captured); errors.Is(err, os.ErrNotExist) {
		cur, err := g.read()
		if err != nil {
			return err
		}
		if err := os.WriteFile(captured, []byte(cur), 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(g.state, "wrote"), []byte(levels[v]), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(g.attr, []byte(levels[v]), 0o644); err != nil {
		return err
	}
	if cur, err := g.read(); err == nil && cur != levels[v] {
		return fmt.Errorf("the performance level reads %q after writing %q", cur, levels[v])
	}
	return nil
}

// Release puts back what was there before the first write, but only while
// the value is still the one written: anything else changing it since is
// its owner taking it back. A release of a level never written does nothing.
func (g *gpu) Release(id string) error {
	if id != "level" {
		return plugin.ErrUnsupported
	}
	captured, err := os.ReadFile(filepath.Join(g.state, "captured"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	wrote, _ := os.ReadFile(filepath.Join(g.state, "wrote"))
	if cur, err := g.read(); err == nil && cur == string(wrote) {
		if err := os.WriteFile(g.attr, captured, 0o644); err != nil {
			return err
		}
	}
	_ = os.Remove(filepath.Join(g.state, "wrote"))
	return os.Remove(filepath.Join(g.state, "captured"))
}
```

What each part is doing:

- **`Init`** runs once, on the daemon's `hello`. It finds the hardware from
  the params the device file gives (here, which DRM card) and returns the
  description, which holds for the daemon's life. Hardware that is not
  there is not an error: it goes in `Unavailable`, with a reason the user
  sees in place of the control. Return an error only for a fault: at daemon
  start, a failed handshake leaves the plugin stopped until the daemon
  restarts or reloads.
- **`Toggles: g`** makes the plugin serve the toggles class: `gpu` has the
  `ToggleHandler` methods `Get` and `Set`, and `Release`, which makes it a
  `ReleaseHandler`. The SDK fills `Describe.Classes` from the handlers set.
- **The control** is a `choice` whose values mean the same on every machine
  (0 is always "auto"), since a custom profile stores the number.
- **`Set` reads back**, as a compiled-in driver's writes do: a value the
  kernel refused is an error, not a success.
- **`Release`** hands the control back when no profile carries it any more.
  It restores what was there before the plugin's first write, and only if
  the value is still the one the plugin wrote. The capture lives in
  `$XDG_RUNTIME_DIR`, so it survives the plugin being restarted (a restarted
  plugin would otherwise capture its own value) and is gone after a reboot,
  as the value written is.

Build it into the directory layout the manifest names:

```sh
go build -o bin/gpu-perf .
```

### 3. Attach it to a machine

The plugin runs only once a device file names it. For a machine voltaire
already supports, that is an overlay in the user's device directory; the
params table is the device file's to give, so one plugin serves any card:

```toml
# ~/.config/voltaire/devices/gpu-perf.toml
[device]
extends = "asus-rog-flow-z13-2025"

[toggles]
plugins = ["gpu-perf"]

[toggles.plugin_params.gpu-perf]
card = "card1"
```

### 4. Install and check it

```sh
mkdir -p ~/.config/voltaire/plugins/gpu-perf/bin
cp plugin.toml ~/.config/voltaire/plugins/gpu-perf/
cp bin/gpu-perf ~/.config/voltaire/plugins/gpu-perf/bin/
voltaire plugins check ~/.config/voltaire/plugins/gpu-perf
```

`voltaire plugins check <dir>` loads a plugin directory as the daemon
would, with its device files, and lists what it asks setup for:

```
gpu-perf 0.1.0: serves toggles
asks setup for (sysfs): the integrated GPU's performance level
no problems
```

`voltaire plugins check` with no directory loads everything installed and
the user's device files, and names each device file an override changed:

```
1 plugins, 7 device files (with voltaire's own)
asus-rog-flow-z13-2025: overridden by /home/you/.config/voltaire/devices/gpu-perf.toml; changes toggles.plugin_params, toggles.plugins
no problems
```

`voltaire plugins list` lists the installed plugins, whose they are and the
classes they serve.

### 5. Grant it and run it

The attribute is root's, so writing the control fails until setup grants
it. A user's plugin is granted only when an administrator opts in:

```sh
sudo voltaire setup --user-plugins
```

The daemon takes the new plugin and the overlay up by itself within a few
seconds; `voltaire reload` does it at once. Then:

```sh
voltaire plugins status
```

```
gpu-perf             up        pid 4211, up 12s
```

A plugin that is down or stopped says why (it exited, it missed a
request's deadline, its handshake was refused) and how often it has been
restarted. The daemon's log has the plugin's stderr.

### 6. What the user sees

- **`voltaire feature --list`** shows `gpu-perf.level`, a choice of
  Automatic, Lowest clocks and Highest clocks, marked as one a profile can
  carry. `voltaire feature --set gpu-perf.level=2` (or the label, `"Highest
  clocks"`) sets it in the active custom profile, or creates and activates
  `custom` from a firmware profile; `--profile <name>` edits another;
  `voltaire feature --reset gpu-perf.level` takes it out of the profile, and
  the daemon calls `Release`.
- **The GUI** draws it in the slot it named: the full window shows it with
  the TDP control, in that control's card, and not on the Settings tab. As
  a `quick` control it is also an entry of its own in Settings → Quickbar,
  placed right after the TDP control and shown in the drawer when the TDP
  control is in the device's default drawer. Being tunable, it is in the
  Profiles editor.
- **Custom profiles** carry it like the TDP: the daemon sets the value when
  the profile becomes active, puts it back if something else changes it,
  and releases it when the user switches to a profile that does not carry
  it.

## Walkthrough: a capability plugin

A plugin can serve a whole class instead. `ec-fans` serves the fans of a
fictional handheld whose embedded controller's hwmon takes a curve the way
`asus_custom_fan_curve` does: `pwm1_auto_point<N>_temp` and `_pwm`, and
`pwm1_enable` 1 for the curve, 2 for the firmware's own control. It is
`examples/plugins/ec-fans` in the repository, built and tested against a
fake hwmon with the rest of the tree.

The manifest asks for the files of one named hwmon, which gets a udev rule,
so the grant follows the device across reboots:

<!-- file: examples/plugins/ec-fans/plugin.toml -->
```toml
# plugin.toml
id       = "ec-fans"
name     = "EC fan curve"
version  = "0.1.0"
protocol = 1
exec     = ["bin/ec-fans"]
classes  = ["fans"]

[[perms]]
kind  = "sysfs"
class = "hwmon"
match = "example_ec"
files = ["pwm1_enable", "pwm1_auto_point*"]
write = true
why   = "the fan curve and its mode"
```

The plugin ships the machine's device file in its `devices/` directory. The
file owns every number; the plugin only drives the fans:

<!-- file: examples/plugins/ec-fans/devices/example-ec-handheld.toml -->
```toml
# devices/example-ec-handheld.toml
[device]
id    = "example-ec-handheld"
model = "EX2"
name  = "Example EC Handheld"

[[device.match]]
vendor  = "Example Corp."
product = "EX2"

[fans]
method   = "plugin:ec-fans"
points   = 8
temp_min = 30
temp_max = 100
[fans.params]
hwmon = "example_ec"

[power]
method         = "amd-smu"
slider         = true
tdp_min        = 5
tdp_max_safe   = 20
tdp_max_forced = 28
# Above 20 W the fans must hold at least this, per point.
floor_curve    = [[30, 90], [50, 120], [70, 180], [85, 255]]

[power.stock_ppt]
balanced = { pl1 = 15, pl2 = 20, fppt = 25 }

[profiles]
method = "platform-profile"
names  = ["balanced"]
```

The program implements `plugin.FanHandler`:

<!-- file: examples/plugins/ec-fans/main.go -->
```go
// Command ec-fans serves voltaire's fans class from a hwmon device that
// takes a curve the way asus_custom_fan_curve does: pwm1_auto_point<N>_temp
// in °C and _pwm in 0–255, and pwm1_enable 1 for the curve, 2 for the
// firmware's own control.
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/voltaire-app/voltaire/api/v2/plugin"
)

const points = 8

type fans struct{ dir string } // the hwmon directory

func main() {
	f := &fans{}
	if err := plugin.Serve(&plugin.Plugin{ID: "ec-fans", Init: f.init, Fans: f}); err != nil {
		log.Fatal(err)
	}
}

func (f *fans) init(hello plugin.Hello, _ *plugin.Host) (plugin.Describe, error) {
	name, _ := hello.Classes[plugin.ClassFans].Params["hwmon"].(string)
	dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, d := range dirs {
		if b, err := os.ReadFile(d + "/name"); err == nil && strings.TrimSpace(string(b)) == name {
			f.dir = d
		}
	}
	if name == "" || f.dir == "" {
		return plugin.Describe{Unavailable: map[string]string{
			plugin.ClassFans: fmt.Sprintf("no hwmon device named %q (is its driver loaded?)", name),
		}}, nil
	}
	return plugin.Describe{Fans: &plugin.FanShape{Points: points, PWMMax: 255, Labels: []string{"Fan"}}}, nil
}

func (f *fans) read(attr string) (int, error) {
	b, err := os.ReadFile(f.dir + "/" + attr)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func (f *fans) write(attr string, v int) error {
	return os.WriteFile(f.dir+"/"+attr, []byte(strconv.Itoa(v)), 0o644)
}

func (f *fans) RPM() ([]int, error) {
	v, err := f.read("fan1_input")
	return []int{v}, err
}

func (f *fans) Mode() (plugin.FanMode, error) {
	switch v, err := f.read("pwm1_enable"); {
	case err != nil:
		return plugin.FanModeUnknown, err
	case v == 1:
		return plugin.FanModeCustom, nil
	case v == 2:
		return plugin.FanModeAuto, nil
	}
	return plugin.FanModeUnknown, nil
}

// ApplyCurve writes the points, turns the curve on, and reads it back: a
// curve the controller dropped is an error, not a success.
func (f *fans) ApplyCurve(pts []plugin.FanCurvePoint) error {
	for i, p := range pts {
		n := strconv.Itoa(i + 1)
		if err := f.write("pwm1_auto_point"+n+"_temp", p.Temp); err != nil {
			return err
		}
		if err := f.write("pwm1_auto_point"+n+"_pwm", p.PWM); err != nil {
			return err
		}
	}
	if err := f.write("pwm1_enable", 1); err != nil {
		return err
	}
	live, err := f.LiveCurve()
	if err != nil {
		return err
	}
	for i := range pts {
		if live[i] != pts[i] {
			return fmt.Errorf("point %d reads %v after writing %v", i+1, live[i], pts[i])
		}
	}
	return nil
}

func (f *fans) LiveCurve() ([]plugin.FanCurvePoint, error) {
	out := make([]plugin.FanCurvePoint, points)
	for i := range out {
		n := strconv.Itoa(i + 1)
		var err error
		if out[i].Temp, err = f.read("pwm1_auto_point" + n + "_temp"); err != nil {
			return nil, err
		}
		if out[i].PWM, err = f.read("pwm1_auto_point" + n + "_pwm"); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Release hands the fans back to the firmware, and checks it took.
func (f *fans) Release() error {
	if err := f.write("pwm1_enable", 2); err != nil {
		return err
	}
	if m, err := f.Mode(); err == nil && m != plugin.FanModeAuto {
		return fmt.Errorf("pwm1_enable did not go back to the firmware (mode %d)", m)
	}
	return nil
}
```

How voltaire's safety rules still sit in front of it:

- **The shape is the file's.** The plugin must describe the file's 8
  points, or the fans are unavailable. The temperature axis is the file's;
  the plugin fills in what the file leaves out (the PWM maximum, the fan
  labels).
- **The floor goes through the plugin.** Before any sustained limit above
  `tdp_max_safe` (20 W here, and only with `--force`), the safety engine
  applies a curve at or above `floor_curve` through `fans.apply`, and
  refuses the limit if that fails. That is why `ApplyCurve` reads back.
- **No fans, no high limit.** While the fans are unavailable (no
  `example_ec` hwmon, or the plugin not running) the engine has no fan
  control and refuses every limit the floor covers; limits up to 20 W still
  work.
- **A plugin that goes down is covered.** If it stops while the limit is
  above 20 W, the daemon brings the limit down until it is back; the
  reconcile watcher then puts the curve and the limit back, floor first.
- **Releases are ordered.** Handing the fans to the firmware (a switch to a
  firmware profile, sleep) lowers the power first, then calls
  `fans.release`.

A packaged plugin like this one is granted when a device file setup reads
names it, and its own `devices/` file is one: `sudo voltaire setup` alone
grants it once the package is installed.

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
| `id` | Lower case, digits and `-`, at most 32; the directory's name, the `plugin:<id>` method, the controls' prefix |
| `name` | For display: 1 to 80 printable characters |
| `version` | The plugin's own version, for display and the log: letters, digits and `.+_-`, at most 32 |
| `protocol` | The protocol version it speaks: `1` |
| `exec` | The program and its arguments. A relative program is inside the plugin's directory; an absolute one is used as written |
| `classes` | Every class it can serve: `fans`, `power`, `profiles`, `lighting`, `toggles`, `battery`, `rumble`, `telemetry`, `buttons`. A device file may give it only these |
| `[[perms]]` | What it asks setup to grant. See [Permissions](#permissions) |

Unknown keys are refused, as in a device file.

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
   the reason, which clients show in place of the control. Every class the
   device file gives the plugin must be served or unavailable, or the
   plugin is stopped. A plugin whose handshake fails when the daemon starts
   stays stopped, its capabilities unavailable with the reason, until the
   daemon restarts or reloads.
3. **Requests.** Each has a deadline. A plugin that misses one is stopped and
   restarted, and everything it serves fails at once until it is back, so a
   handler must never block on anything slower than its hardware.

   | Request | Deadline |
   |---|---|
   | `hello` | 5 s |
   | Reads (`*.get`, `fans.rpm`, `battery.status`, …) | 1 s |
   | Lighting (every `lighting.*`) | 1 s |
   | `telemetry.sample` | 750 ms (the sampler runs at 1 Hz) |
   | Writes (`*.set`, `*.apply`, `battery.set-limit`) and `toggles.release` | 3 s |
   | `fans.release` | 2 s |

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
{"id":1,"op":"hello","args":{"protocol":1,"plugin":"amd-pstate","device":"asus-rog-flow-z13-2025","classes":{"toggles":{}}}}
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
`hello`'s `classes` has one entry per class the device file gives the
plugin, with that block's `params` (omitted when empty); a feature plugin's
`toggles` entry carries its `[toggles.plugin_params.<id>]` table, and the
`buttons` entry lists the button ids with each one's params under its id.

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
serves (`Fans`, `Power`, `Profiles`, `Lighting`, `Toggles`, `Battery`,
`Rumble`, `Telemetry`; a nil one is a class it does not serve) and an `Init`
that answers the handshake. Both walkthroughs above are complete programs.

- Handlers run one at a time, in the order requests arrive, so a plugin needs
  no locking of its own; set `Concurrent` to run each in its own goroutine.
- Return `plugin.ErrUnsupported` for an op that does not apply, and
  `plugin.ErrNotOffered` for a profile name you do not offer.
- A `ToggleHandler` may also implement `ReleaseHandler` (for tunable
  controls) and `RebootPendingHandler` (a firmware setting that waits on a
  restart); one that does not answers those ops `unsupported`.
- `OnSleep`, `OnResume` and `OnShutdown` run on those notifications.
  `OnShutdown` also runs when stdin closes, and on `SIGTERM` or `SIGINT`.
- `Host.Press(id)` sends a button press, for a button `Init` described.
- `Serve` moves `os.Stdout` to stderr before it starts, so a stray print
  reaches the daemon's log instead of corrupting the protocol.
- `plugin.ServeIO` runs a plugin over any reader and writer, for tests.

## Controls

A plugin's controls are toggles: on the Settings page, in `voltaire feature`,
and, when tunable, in custom profiles.

| Field | Meaning |
|---|---|
| `id`, `label`, `description` | The control's id (prefixed `<plugin>.` for a feature plugin), its name, and a line shown beside it |
| `kind` | `bool` (a switch; `values` names its two values where they are not 0 and 1), `choice` (`choices`, each a fixed `value` and a distinct `label`) or `range` (`min`, `max`, `step`, `unit`; `max - min` a whole number of steps) |
| `group` | The card it is drawn in on the Settings and Profiles pages (`CPU`) |
| `read_only` | A value shown and never written |
| `tunable` | A custom profile may carry a value for it |
| `slot` | One of the GUI's controls to draw it with instead of in its group card: a quickbar control id (`cpu-boost`, `lighting`, `tdp`, `profile`, `battery`, `charge-once`, `autoswitch`, `undervolt`, `brightness`, `refresh-rate`, `volume`, `rumble`) |
| `replace` | Take the slot's control's place, where voltaire does not drive it itself; elsewhere it is drawn beside it. Needs `slot` |
| `quick` | Offer it for the drawer: an entry the user shows, hides and moves in Settings → Quickbar, by default right after the slot's control. Needs `slot` |

A description no client can draw (a choice without choices, a range whose
steps do not fit, `replace` without `slot`) leaves all of that plugin's
controls unavailable, with the reason.

Give a choice's values meanings that do not depend on the machine (amd-pstate
numbers its energy preferences 0 to 5 whichever the kernel offers), since a
custom profile stores the number.

**A tunable control is owned by the system until a profile sets it.** A
profile that carries a value has it applied while the profile is active, put
back by the daemon if something else changes it, and handed back with
`toggles.release` when the user leaves the profile or removes the value.
Switching to a firmware profile releases before the profile is written, so
power-profiles-daemon's own answer to that write lands after yours.
Release puts back what was there before your first write (record it when you
write, somewhere that survives your own restart), and only where your value
is still in place: something else may have taken the control back since. A
release of a control you never wrote is a no-op.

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
| `input` | An evdev node, read-only | `name`, and `usb` with `interface` to narrow it |
| `sysfs` | Attribute files of a device in a named class | `class` (`hwmon`, `leds`, `power_supply`, `platform`, `hid-driver`), `match` (the device's name), `files`, `write` |
| `sysfs` | Attribute files in any directory under `/sys` | `dir` (a glob), `files`, `write` |

Every entry has a `why` (1 to 80 printable characters), written beside the
grant and printed by setup. `files` lists 1 to 16 attribute names directly
in the device's directory, each a name or a `*` glob naming at least two
other characters. A key that does not belong to the entry's kind is refused.
A named class gets a udev rule, so a device that appears later is granted
when it does; a `dir` is granted by the boot pass alone.

What no manifest gets, whoever installed it:

- `/sys/kernel/{debug,tracing,security,config}`, `/sys/firmware`,
  `/sys/power`, `/sys/fs` and `/sys/module`; a `dir` whose first two levels
  under `/sys` are not named literally, with more than three globs, or with
  `..`; and the attributes that rebind, remove or reset devices or reach
  their resources (`bind`, `unbind`, `remove`, `new_id`, `driver_override`,
  `reset`, `resource*`, `uevent`, …). The boot pass checks again what a glob
  found, after following links.
- An input node that is writable, or that can reach a typing keyboard; a
  hidraw grant without its interface.

Which plugins setup grants depends on which device files name them. Setup
reads voltaire's own device files and those of root-trusted packaged
plugins, never a user's, so:

- A **packaged plugin** named by one of those files (its own `devices/`
  file) is granted by every setup run.
- A plugin named only by a **user's files** (a user's own plugin, or a
  packaged one a user's overlay attaches, as amd-pstate is) is granted only
  when an administrator opts in for that user:

```sh
sudo voltaire setup --user-plugins          # the plugins of the user running sudo
sudo voltaire setup --user-plugins=alex     # a named user's
sudo voltaire setup --user-plugins=none     # take it back
```

Setup never opens that user's files as root: it runs `voltaire plugins
report` as the user and checks what comes back as it would a manifest, and
grants nothing when the user's files describe the machine as a different
device. The choice is recorded in the boot service, so the boot pass
repeats it.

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
plugin whose fan point count does not leaves the fans unavailable. A plugin
can reach no class it was not given. The
[capability walkthrough](#walkthrough-a-capability-plugin) shows each rule
at work.

## Packaging

Install the plugin's directory to `/usr/share/voltaire/plugins/<id>/`, owned
by root and writable only by root, and have the package's post-install run
`voltaire setup --perms-only` so the grants are made (voltaire's own packages
do the same). The plugin's `devices/` files describe machines voltaire does
not know; for one it does, document the overlay a user adds, as amd-pstate
does, and that its grants then need `sudo voltaire setup --user-plugins`.

Build against the `api` module (`github.com/voltaire-app/voltaire/api/v2`), which
holds the SDK and nothing else of voltaire's.
