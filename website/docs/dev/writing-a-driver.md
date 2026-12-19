---
title: Writing a driver
description: Adding a driver for a new kernel interface — the contract, a worked example from interface to grant, hermetic tests, and the hardware check.
---

# Writing a driver

You need a driver when a machine drives a capability through a kernel
interface voltaire does not speak yet. If an existing method already fits
(another ASUS laptop's `asus-nb-wmi` fans, another machine's `power_supply`
battery), you need only a [device file](/dev/device-files).
[Driver reference](/dev/drivers) lists every method that exists. If the
support should live outside voltaire's tree, write a
[plugin](/dev/plugins) instead.

Read [Architecture](/dev/architecture) first for where drivers sit.
The contract below is also the package comment of `internal/driver`
(`doc.go`), which is the authoritative copy.

## The contract

- **One class, many machines.** Implement one of the interfaces in
  `internal/driver` (`FanController`, `PowerLimiter`, `ProfileController`,
  `Lighting`, `Toggles`, `Battery`, `Undervolter`, `CPUBoost`, `Telemetry`,
  `Buttons`, `Rumble`). What differs between machines arrives as constructor
  arguments from the device file, not as a branch on the model. Optional
  interfaces (`WritePlanner`, `DeviceEnvelope`, `RebootPending`,
  `ButtonNoder` and others) add what only some drivers can do; callers
  type-assert, and absence means "this driver cannot say".
- **Passive.** No goroutines, no locks held across calls, no policy. The daemon
  serializes hardware access; `internal/safety` holds every safety rule. A
  driver reports facts and performs the writes it is handed.
- **Absent, not failed.** A capability the machine lacks is a `nil` driver,
  never one that errors on every call. A method a driver cannot support returns
  `driver.ErrUnsupported`, which callers treat as "skip", not as a failure.
- **Unavailable, not broken.** When the machine has the hardware but a
  dependency outside voltaire is missing (an out-of-tree module such as
  `ryzen_smu`) or another program has hidden the node, the factory returns a
  `device.UnavailableError` whose reason says what to install or change.
  `device-get` lists it under `unavailable`, and clients show the reason
  instead of a control whose every write would fail. Any class's factory may
  return it; an unavailable button is left out of the buttons a user can
  choose. Any other factory error fails the whole device.
- **Writes verify.** Read back whatever can be read back, and return an error
  when the value did not take. Kernel interfaces that accept a write and ignore
  it are common (a fan curve dropped by a profile write, a boost switch
  amd-pstate refuses). A readback that fails is not an error (the write
  probably landed); one that contradicts the write is.
- **Know your expensive reads.** A read that is a firmware transaction (an
  ACPI method, an SMU message, waking a device) belongs behind the cheap
  question where the interface offers one (`Undervolter.Present` against
  `ProbeAvailable`, `Lighting.PresentZones` against `Reopen`).
- **Declared means read.** A capability the device file declares must be one
  the driver actually reads, or clients draw a chart flat at zero.
- **Precedence.** A value the kernel can report beats the device file's, which
  beats a built-in default.

## A worked example: `intel-pstate`

This walks through a whole driver, from the interface to the grant, for an
interface voltaire does not have: the CPU boost switch of Intel's
`intel_pstate` scaling driver, `/sys/devices/system/cpu/intel_pstate/no_turbo`
(1 when turbo is off). It is small, writes one sysfs attribute, and touches
every place a new method has to reach. The driver and its tests are in the
repository, in `examples/drivers/intel`, where `make test` builds and runs
them with the rest of the tree (no device file uses the method, so voltaire
never registers it). The registration and grant snippets show where the
same code would go in a real method.

The closest real driver is `internal/drivers/hidoxp` (one attribute, the
`Rumble` class): read it beside this.

### 1. Pick the interface and the method name

`[cpu] boost` is served by `driver.CPUBoost`, whose whole method set is:

```go
type CPUBoost interface {
	Get() (bool, error)
	Set(on bool) error
}
```

Name the method after the kernel interface it speaks, not a machine:
`intel-pstate`, as `cpufreq`, `platform-profile` and `power-supply` are. A
second machine with the same interface then reuses it as is.

A new driver package gets the vendor's name (`internal/drivers/intel`);
generic Linux interfaces go in `internal/drivers/linux`.

### 2. Every outside path is a variable

Keep each sysfs root the package touches in `paths.go`, as a variable a test
can redirect. Export the constant setup needs, so the grant and the driver
name one path:

<!-- file: examples/drivers/intel/paths.go -->
```go
package intel

// paths.go — every sysfs root this package touches, as a var so tests can
// point it at a fake tree.

// PstateDir is the intel_pstate driver's global attributes. Exported for
// voltaire setup, which grants NoTurboAttr there.
const PstateDir = "/sys/devices/system/cpu/intel_pstate"

// NoTurboAttr is the turbo switch: 1 when turbo is off.
const NoTurboAttr = "no_turbo"

// sysPstateDir is PstateDir as a var, so tests point it at a fake tree.
var sysPstateDir = PstateDir
```

Opening devices, running programs and mailbox I/O go through function
variables the same way (`evdevkey.openEventDevice`, `linux.ppdRunner`,
`amd.smuWriteFile`), so a test can replace them.

### 3. The driver

The package comment lives in exactly one file. The constructor is **pure**:
`device.Assemble` runs at daemon start and in every CLI invocation, and the
test suite assembles real device files, so a constructor that touched
hardware would make all of that unsafe.

<!-- file: examples/drivers/intel/intel.go -->
```go
// Package intel drives Intel CPU interfaces: today intel_pstate's turbo
// switch, no_turbo.
//
// Passive like every driver here: it reads and writes one attribute and
// keeps nothing.
package intel

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Boost is driver.CPUBoost over intel_pstate's no_turbo, which reads 1 when
// turbo is off: the inverse of cpufreq's boost.
type Boost struct{}

// NewBoost returns the switch. Pure: nothing is read until it is used.
func NewBoost() *Boost { return &Boost{} }

// Available reports whether intel_pstate is the scaling driver here: the
// attribute exists only then. A stat, for the registry's factory.
func Available() bool {
	_, err := os.Stat(sysPstateDir + "/" + NoTurboAttr)
	return err == nil
}

// Get reports whether turbo is on.
func (b *Boost) Get() (bool, error) {
	raw, err := os.ReadFile(sysPstateDir + "/" + NoTurboAttr)
	if err != nil {
		return false, err
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return false, fmt.Errorf("%s: %q is not a number", NoTurboAttr, strings.TrimSpace(string(raw)))
	}
	return v == 0, nil
}

// Set turns turbo on or off and reads it back: intel_pstate refuses the
// change when the firmware has turbo disabled.
func (b *Boost) Set(on bool) error {
	v := "1"
	if on {
		v = "0"
	}
	if err := os.WriteFile(sysPstateDir+"/"+NoTurboAttr, []byte(v), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", NoTurboAttr, err)
	}
	got, err := b.Get()
	if err != nil {
		return nil // the write landed; an unreadable readback is not a failure
	}
	if got != on {
		return fmt.Errorf("turbo did not take: asked %v, reads %v (is turbo disabled in the firmware setup?)", on, got)
	}
	return nil
}
```

`Get` returns an error rather than `false` when it cannot read: a device
that cannot report its state must not be shown as "off".

### 4. Test it on a fake sysfs tree

A new driver package gets a `main_test.go` in the same commit. Its
`TestMain` points every writable root at a path that does not exist before
any test runs, so a test that forgets its fake fails with "no such file"
instead of writing the developer's machine:

<!-- file: examples/drivers/intel/main_test.go -->
```go
package intel

import (
	"os"
	"testing"
)

// TestMain points the sysfs root nowhere before any test runs, so a test
// that forgets the fake fails with "no such file" instead of writing the
// machine's turbo switch.
func TestMain(m *testing.M) {
	sysPstateDir = "/nonexistent/voltaire-test-sysfs" + sysPstateDir
	os.Exit(m.Run())
}
```

Then a `newFakeSysfs(t)` builds the files the driver expects in a temp
directory, swaps the variable to point into it, and restores it on cleanup:

<!-- file: examples/drivers/intel/intel_test.go -->
```go
package intel

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// newFakeSysfs builds an intel_pstate directory with no_turbo set to
// noTurbo, points sysPstateDir at it, and restores it on cleanup.
func newFakeSysfs(t *testing.T, noTurbo string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "intel_pstate")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, NoTurboAttr), []byte(noTurbo+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	orig := sysPstateDir
	sysPstateDir = dir
	t.Cleanup(func() { sysPstateDir = orig })
	return dir
}

func TestBoostIsTheInverseOfNoTurbo(t *testing.T) {
	dir := newFakeSysfs(t, "0")
	b := NewBoost()
	if on, err := b.Get(); err != nil || !on {
		t.Fatalf("Get = %v, %v; want on", on, err)
	}
	if err := b.Set(false); err != nil {
		t.Fatalf("Set(false): %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, NoTurboAttr))
	if strings.TrimSpace(string(raw)) != "1" {
		t.Errorf("no_turbo = %q after Set(false), want 1", raw)
	}
}

func TestWithoutIntelPstate(t *testing.T) {
	if Available() {
		t.Fatal("Available with no intel_pstate directory")
	}
	if _, err := NewBoost().Get(); err == nil {
		t.Error("Get succeeded with no intel_pstate directory")
	}
}
```

The larger driver packages (`asus`, `amd`, `linux`) keep one
`sysfs_fake_test.go` whose `newFakeSysfs(t)` builds their whole subtree.
Interfaces plain files cannot imitate get a small emulator (the ryzen_smu
mailbox's write-then-read-response protocol is `amd`'s `fakeSMU`), and
anything that runs a program (`powerprofilesctl`) goes through a function
variable the fake replaces with a recorder.

### 5. Register the factory

Factories are wired in `internal/drivers/register/register.go`, keyed by the
method name. The factory reads the block's parsed keys (here
`device.CPUConfig`, which carries nothing more) and builds the driver. It may
ask a cheap question to decide whether the driver can work at all, and
answer `device.UnavailableError` when it cannot:

```go
// intelPstateAvailable is whether intel_pstate is the scaling driver here; a
// variable so tests decide.
var intelPstateAvailable = intel.Available

func init() {
	// …the other registrations…

	// intel_pstate's turbo switch, where intel_pstate is the scaling driver.
	device.RegisterCPUBoost("intel-pstate", func(device.CPUConfig) (driver.CPUBoost, error) {
		if !intelPstateAvailable() {
			return nil, &device.UnavailableError{Reason: "turbo control needs the intel_pstate driver, " +
				"which is not in use here (booted with intel_pstate=disable?)"}
		}
		return intel.NewBoost(), nil
	})
}
```

The reason is served in `device-get`'s `unavailable` list, which clients
show in place of the control, and CLI commands read it with
`Device.Missing`, so write it for the user: what is missing, and what to
install or change. Say nothing that is only true of one machine. The
capability is recorded as `cpu-boost`, the name `Device.Missing` takes.

The availability check is a variable for the same reason `smuMissing` and
`powerCapAvailable` are: what the machine running the tests has is not the
test's answer. If a device file built into voltaire uses the method, set the
variable in the package's `TestMain` so every device file assembles the same
on any machine, and test the other answer:

```go
func TestIntelPstateMissingIsUnavailable(t *testing.T) {
	prev := intelPstateAvailable
	intelPstateAvailable = func() bool { return false }
	t.Cleanup(func() { intelPstateAvailable = prev })
	c := z13Config(t)
	c.CPU = &device.CPUConfig{Boost: "intel-pstate"}
	d, err := device.Assemble(c)
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if d.CPUBoost != nil {
		t.Error("boost assembled without intel_pstate")
	}
	if got := d.Missing("cpu-boost", ""); !strings.Contains(got, "intel_pstate") {
		t.Errorf("Missing(cpu-boost) = %q", got)
	}
}
```

`register.go` is the only place drivers from different packages meet. If
your driver needs something another package owns (a reading, a path to
watch), take it as a constructor argument and pass it in here; never import
the other driver package. The battery's charger (`asus.ChargerFromArmoury`)
and the profile controller's extra policy path are the existing examples.

### 6. Say what setup must grant

The daemon runs as the user, so `no_turbo` (root's, `0644`) needs a grant.
`perms.For` (`internal/perms/grants.go`) refuses a method it has no case
for, so a device file naming the method fails setup, and the perms tests,
until it has one. The case goes in the block's switch:

```go
	if c.CPU != nil {
		switch c.CPU.Boost {
		case "":
		case "cpufreq":
			// …
		case "intel-pstate":
			// A plain kobject, not a device: no udev event reaches it, so
			// the boot pass is the only grant.
			g.Sysfs = append(g.Sysfs, Sysfs{
				Capability: "cpu", Why: "CPU turbo switch (intel_pstate)",
				Dir: intel.PstateDir, Files: []string{intel.NoTurboAttr}, Write: true,
			})
		default:
			unknown("cpu boost", c.CPU.Boost)
		}
	}
```

`Udev` is the rule's match keys when a udev event reaches the files (then
the rule grants hotplugged devices and the boot pass what appeared late);
leave it empty for a kobject like this one. Grant exactly what the driver
writes: one attribute, never a directory, and for hidraw one interface,
never a whole device. `Grants.Validate` refuses a path outside `/sys`, a
denied tree, or a value that could break the rules file. Pin it with a test
beside the others in `grants_test.go`:

```go
// TestIntelPstateGrantsNoTurbo: a device whose [cpu] boost is intel-pstate
// gets no_turbo, and not cpufreq's switch.
func TestIntelPstateGrantsNoTurbo(t *testing.T) {
	c := configByID(t, "asus-rog-flow-z13-2025")
	c.CPU = &device.CPUConfig{Boost: "intel-pstate"}
	rules := mustFor(t, c).Rules(testHeader(c.Device.ID))
	if err := CheckRules(rules); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, s := range mustFor(t, c).Sysfs {
		if s.Dir == "/sys/devices/system/cpu/intel_pstate" && s.Files[0] == "no_turbo" && s.Write {
			found = true
		}
		if s.Dir == "/sys/devices/system/cpu/cpufreq" {
			t.Error("cpufreq's boost switch came with intel-pstate")
		}
	}
	if !found {
		t.Error("no no_turbo grant")
	}
}
```

When a device file built into voltaire starts using the method, regenerate
its rules golden (`go test ./internal/perms -run TestGoldens -update`) and
read the diff: it should grant `no_turbo` and nothing else new.

### 7. Select it in a device file

```toml
[cpu]
boost = "intel-pstate"
```

A new key for an existing block goes in `internal/device/config.go` with a
validation rule, and on the [Device files](/dev/device-files) page:
`TestEveryDeviceFileKeyIsDocumented` fails until every schema key is
written there. This method needs none.

### 8. Document the method

Add an entry to [Driver reference](/dev/drivers), with a row in its summary
table, in the shape every entry has:

```md
### `intel-pstate` {#intel-pstate}

Intel's CPU turbo switch, through the intel_pstate scaling driver.

- **Interface**: `CPUBoost`.
- **Talks to**: `/sys/devices/system/cpu/intel_pstate/no_turbo` (1 when
  turbo is off). A change the driver refuses (turbo disabled in the
  firmware) is read back and reported as an error.
- **Unavailable** where intel_pstate is not the scaling driver.
- **Grants**: `no_turbo`, by the boot pass only (no udev event reaches it).
- **Keys**: `[cpu] boost = "intel-pstate"`.
- **Used by**: none yet.
```

### What else a method may need

- **A dry run.** `--dry-run` prints the writes a command would make. Power
  limiters say theirs through `driver.WritePlanner`; the CPU boost dry run
  (`cli.DryRunCPUBoost`) still prints cpufreq's path whatever the method,
  so a second boost method should give it a way to ask the driver.
- **A new class**, rather than a new method for an existing one, also needs a
  block in `internal/device/config.go`, a field on `device.Device`, a
  `Register*` function, a section in the `device-get` document, and the
  daemon's handlers, persistence and restore for it.
- **A safety rule** never goes in the driver. A power limiter's `Apply` is
  raw; `safety.Engine` is its only caller, and the floor and envelope checks
  live there.

## Testing on hardware

Unit tests cannot see firmware behavior. The Z13's power-limit reset on a fan
release and its early wake from suspend were both invisible to them. A driver
that changes power, fan or sleep handling needs a run on the machine:

- Build with `make build-hwtest`. It points the SMU mailbox path at nowhere, so
  nothing can send a Curve Optimizer write, and checks the binary's symbol
  table to prove the override landed.
- Stop the installed daemon (`systemctl --user stop voltaire.service
  voltaire.socket`), back up `~/.local/state/voltaire/state.json`, and run
  `./voltaire-hwtest daemon --no-button` in the foreground with its log in a
  file.
- Measure power with RAPL under sustained load (`yes` ×32), never from a power
  limit's own readback, which does not move when firmware resets it.
- Restore the state file and restart the installed units afterwards.

Write down what you checked and how, so the next change to the same driver
can repeat it.

Run the **negative control** for any guard you add: break the thing it guards
and confirm the test fails. A guard that passes with the safeguard deleted
protects nothing, and several in this repository were caught that way.

## Read next

- `internal/drivers/hidoxp`: the closest real driver to the example, one
  attribute found under a driver's directory by USB id, with its range read
  from the kernel.
- `internal/drivers/evdevkey`: a seam that carries a safety rule. Its
  `eventDevice` interface, the part of an evdev device the watcher needs,
  deliberately has no `Grab` method: an exclusive grab on the Z13's button
  node also takes the tablet-mode switch away from the desktop, so
  reintroducing it is a compile error rather than a review catch.
- `internal/drivers/amd/powercap.go` (`amdgpu-power-cap`): a power limiter
  with a kernel-narrowed envelope (`DeviceEnvelope`), a dry-run plan
  (`WritePlanner`), and an availability check in its factory.

## Checklist

- [ ] The driver implements one `internal/driver` interface; constructor
      parameters come from the device file.
- [ ] Constructors are pure; no goroutines; no locks held across calls.
- [ ] Every sysfs root is a variable in `paths.go`; exec and device opens go
      through function variables.
- [ ] `TestMain` points every writable root nowhere.
- [ ] Writes are read back; a mismatch is an error.
- [ ] Expensive reads sit behind the cheap question.
- [ ] The method is registered in `internal/drivers/register` and named after
      its kernel interface; a missing dependency is a
      `device.UnavailableError` whose reason says what to do.
- [ ] Any new device-file key is documented in Device files (`make test` checks).
- [ ] The method has an entry in [Driver reference](/dev/drivers).
- [ ] Files the driver writes get a grant: a case for its method in
      `perms.For` (`internal/perms/grants.go`), and the device goldens
      regenerated and reviewed (`go test ./internal/perms -run TestGoldens -update`).
- [ ] `make test`, `make lint` and `make build-all` pass; power, fan and sleep
      changes have had a `make build-hwtest` run on the machine.
