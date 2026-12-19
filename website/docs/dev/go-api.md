---
title: Go API Module
description: The stdlib-only Go client library for the voltaire daemon — connection model, custom profiles, and examples.
---

# Go API Module

The `api/` module is a standalone Go library for communicating with the
voltaire daemon from external tools — GUI frontends, Decky plugins, shell
integrations, or anything else that wants to control voltaire
programmatically. It is the same library `voltaire-gui` itself uses.

## Import

```go
import "github.com/voltaire-app/voltaire/api/v2"
```

The package name is `api`. The module is deliberately stdlib-only (no
third-party dependencies) so that integrations can pull it in without
inheriting the CLI's dependency tree. The same module carries the plugin SDK,
`github.com/voltaire-app/voltaire/api/v2/plugin`, for programs the daemon
runs as [plugins](/dev/plugins); this page covers the client package.

The pre-rename module, `github.com/dahui/z13ctl/api`, is frozen at its last
1.x release and keeps resolving for existing importers — see
[Upgrading from the z13ctl API](#upgrading-from-the-z13ctl-api).

It is a separate Go module at `./api` with its own `go.mod`. If you are
working on both the main binary and the API library simultaneously, create a
[go.work](https://go.dev/ref/mod#workspaces) file:

```sh
go work init . ./api
```

## Connection model

All `Send*` functions open a fresh Unix socket connection to the daemon, send
one JSON request, read one JSON response, and close the connection. This is
intentionally simple and stateless.

The client dials the voltaire socket first and falls back to the pre-rename
z13ctl path, so it also reaches a 1.x daemon that has not been restarted since
the upgrade.

If the daemon is not running (connection refused), every `Send*` function
returns `handled` false with a nil error — the first return value
(`handled bool`) signals whether the daemon was reached. Callers can use this to decide whether to fall
back to direct hardware access.

```go
handled, err := api.SendApply("", "FF0000", "000000", "static", "normal", 3)
if !handled {
    // daemon not running; do your own HID access here
}
```

`Subscribe` follows the same pattern but holds the connection open to receive
a stream of events. Always call the returned cancel func when you stop
consuming the channel — it releases the reader goroutine, which otherwise
parks once the channel buffer fills. Calling it more than once is safe.

```go
ch, cancel, err := api.Subscribe([]string{api.EventGUIToggle})
if err != nil || ch == nil {
    return // daemon not running (all three nil), or it refused the subscription
}
defer cancel()
for range ch {
    // toggle your window
}
```

::: info Timeouts
Connecting is bounded at 1 second and the whole request/response exchange at
10 seconds, so a wedged daemon returns an error rather than hanging your
process. `Subscribe` bounds only its handshake — the stream itself is
open-ended, since subscriptions are idle by design between events.
:::

## Custom profiles

Since api v1.2.0, custom settings live in named profiles.
`State.CustomProfiles` is the source of truth; `State.FanCurve`, `State.TDP`,
and `State.Undervolt` remain as a projection so existing clients keep working
unchanged. They carry the active custom profile's settings, or `custom`'s
when a firmware profile is active — the same values selecting `custom` would
recall. `Undervolt.Active` is what says whether an offset is applied to
hardware right now.

Two things to move to:

**`State.Profile == "custom"` is no longer the test for custom settings.** A
named profile makes that comparison false. Use the method instead:

```go
if state.InCustomProfile() {
    // show the fan curve / TDP / undervolt controls
}
if p, ok := state.ActiveCustomProfile(); ok {
    fmt.Println(p.Name, p.TDP)
}
```

**Profile-targeted setters.** `SendFanCurveSet`, `SendTdpSet`, and
`SendUndervoltSet` are unchanged and edit the active profile. The `…For`
variants take a profile name and store the setting without applying it, which
is how a client builds the profile `SendAutoswitchSet` selects on battery:

```go
api.SendTdpSetFor("battery-uv", "35", "", "", "", false)
api.SendAutoswitchSet(true, "balanced", "battery-uv")
```

::: danger Probe before offering profile targeting
The wire field behind the `…For` variants is additive, so a daemon from before
custom profiles drops it, **applies the setting to the running machine**, and
answers `ok`. Call `SendProfileList` first: an older daemon answers
`unknown command`, and that is the only reliable signal.
:::

**Power limit ranges.** Bound TDP controls with the range the daemon reports
rather than a hard-coded one. `SendDeviceGet` returns the device document,
whose `Power` section carries PL1's range (`TDPMin`–`TDPMaxForced`, with
`TDPMaxSafe` the highest value accepted without force), `PL2`/`PL3` ranges and
the `Interface` in use — on asus-armoury these are the kernel's, PL1 28–80,
PL2 32–92 and PL3 45–93 W on the GZ302EA. A PL2 or PL3 below its minimum is
raised to it; a PL1 outside its range is refused. The kernel's ranges can
change with the power source, so lay `State.TDPLimits` from each `get-state`
over the document; it is nil when no power-limit interface is known, or while
the embedded controller is not answering — keep the last ranges then. On
asus-armoury `State.TDP` reports `APUSPPT` and `PlatformSPPT` as 0, because
that interface does not expose them.

```go
_, dev, _ := api.SendDeviceGet()
if dev != nil && dev.Power != nil {
    slider.SetRange(dev.Power.TDPMin, dev.Power.TDPMaxForced) // above TDPMaxSafe needs force
}
if l := state.TDPLimits; l != nil {
    slider.SetRange(l.PL1.Min, l.PL1.Max) // the live answer wins
}
```

## Socket path

```go
paths := api.SocketPaths()
// [$XDG_RUNTIME_DIR/voltaire/voltaire.sock, $XDG_RUNTIME_DIR/z13ctl/z13ctl.sock]
```

`SocketPath()` returns the canonical voltaire path alone; `SocketPaths()`
returns it plus the legacy path the client dials as a fallback.

## Examples

**Apply lighting:**

```go
// Static cyan at full brightness on all devices
handled, err := api.SendApply("", "00FFFF", "000000", "static", "normal", 3)

// Breathe between red and blue on the keyboard only
handled, err := api.SendApply("keyboard", "FF0000", "0000FF", "breathe", "slow", 3)
```

**System settings:**

```go
// Battery limit, and a one-time charge to full
handled, limit, err := api.SendBatteryLimitGet()
handled, err       := api.SendBatteryLimitSet(80)
handled, err       := api.SendChargeOnce(true)

// Performance profile
handled, profile, err := api.SendProfileGet()
handled, err          := api.SendProfileSet("performance")

// Firmware toggles, by the ids DeviceInfo.Toggles lists
handled, value, err := api.SendFeatureGet("boot_sound")
handled, err         := api.SendFeatureSet("panel_overdrive", 1)

// CPU boost and controller vibration (where device-get has cpu / rumble)
handled, err := api.SendCPUBoostSet(false)
handled, err := api.SendRumbleSet(2)

// Fan curves (one curve, applied to every fan; device-get's fans.points long)
handled, curve, err := api.SendFanCurveGet() // *api.FanCurveState
handled, err         := api.SendFanCurveSet("48:2,53:22,57:30,60:43,63:56,65:68,70:89,76:102")
handled, err         := api.SendFanCurveReset()

// TDP (PPT power limits)
handled, tdp, err := api.SendTdpGet() // *api.TDPState
handled, err       := api.SendTdpSet("50", "", "", "", false)  // all PPTs to 50W
handled, err       := api.SendTdpReset()

// Undervolt (Curve Optimizer — requires ryzen_smu kernel module)
handled, uv, err := api.SendUndervoltGet() // *api.UndervoltReading
handled, err      := api.SendUndervoltSet("-20")  // CPU CO -20
handled, err      := api.SendUndervoltReset()

// All three at once, in the safe order
handled, err := api.SendTuningReset()
```

**Full state snapshot (for GUI initialization):**

```go
handled, state, err := api.SendGetState()
if handled && err == nil {
    fmt.Println("lighting mode:", state.Lighting.Mode)
    fmt.Println("profile:", state.Profile)
    fmt.Println("battery limit:", state.Battery)
    fmt.Println("fan curve:", state.FanCurve)
    fmt.Println("tdp:", state.TDP)
    fmt.Println("power limit ranges:", state.TDPLimits)
    fmt.Println("undervolt:", state.Undervolt)
    fmt.Println("undervolt available:", state.UndervoltAvailable)
    fmt.Println("CPU temp:", state.Temperature, "°C")
    fmt.Println("fan RPM:", state.RPM) // every fan, in driver order
}
```

**Device document and telemetry:**

```go
_, dev, _ := api.SendDeviceGet()
if dev != nil && dev.Telemetry != nil {
    _, samples, _ := api.SendTelemetryHistory(60) // 0 for everything retained
    for _, s := range samples {
        fmt.Println(time.Unix(s.At, 0), s.TempC) // plot against At, never the index
    }
}
```

**Subscribe to events:**

```go
ch, cancel, err := api.Subscribe(nil) // nil: every event
if err != nil || ch == nil {
    return // daemon not running, or it refused
}
defer cancel()
for event := range ch {
    switch event {
    case api.EventGUIToggle:
        toggleWindow()
    case api.EventPowerSource, api.EventStateChanged:
        refreshFromGetState()
    }
}
```

`InterceptGamepad` is the other streaming call: it takes the controller from
games while an overlay is open, where InputPlumber manages it, and returns its
navigation as `GamepadEvent`s until you call the release func. See
[Controller intercept](/dev/socket-protocol#controller-intercept).

## Upgrading from the z13ctl API

The module moved and gained the v2 semantic-import suffix; the package name is
still `api`:

```go
import "github.com/voltaire-app/voltaire/api/v2"
```

The old path, `github.com/dahui/z13ctl/api`, is frozen at its final 1.x
release but keeps resolving: the repository redirect stays in place and the Go
module proxy has the tags cached. Existing programs keep building; they never
see 2.x features. The 1.x tags (`v1.*`, `api/v1.*`) are permanent, so a pinned
one never changes.

New in the v2 api, relevant to migration:

- `api.SocketPaths()` returns the canonical and legacy socket paths in dial
  order; `SocketPath()` returns the canonical one. The client dials both, so
  it also reaches a 1.x daemon that has not been restarted since an upgrade.
- `api.ErrUnknownCommand` distinguishes "this daemon predates the command"
  from a real failure: `errors.Is(err, api.ErrUnknownCommand)`. Probe with it;
  never gate on a version number.
- `api.ErrECWedged` marks a refusal while the embedded controller is not
  answering after a resume; it clears on its own.
- The named firmware-toggle functions (`SendBootSoundSet` and the like) are
  gone: use `SendFeatureGet`/`SendFeatureSet` with the toggle's id
  (`boot_sound`, `panel_overdrive`). `SendFanCurveGet`, `SendTdpGet`,
  `SendUndervoltGet`, `SendProfileList` and `SendAutoswitchGet` return typed
  values rather than a JSON string.

```go
if handled, err := api.SendCPUBoostSet(false); handled && errors.Is(err, api.ErrUnknownCommand) {
    // older daemon: hide the control, or fall back
}
```

## Full API reference

See the [Go API Reference](/dev/api-go) page for full
documentation of all exported types and functions.
