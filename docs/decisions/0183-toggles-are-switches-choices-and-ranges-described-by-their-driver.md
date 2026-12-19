# Toggles are switches, choices and ranges, described by their driver

**A toggle (`driver.ToggleSpec`, `api.ToggleInfo`, `api/plugin.ToggleSpec`)
is a `bool`, a `choice` or a `range`, every value an int, with `read_only`,
`group` and `tunable`; `driver.ToggleReleaser` hands a tunable back. Every
client draws them from the description alone** (2026-12-18; `internal/driver`,
`internal/plughost/adaptors.go`, `internal/settingsui`,
`internal/gui/settingsview.go`, `cmd/feature.go`).

**Why.** Plugins exist so people extend voltaire instead of forking it
(decision 0182), and a plugin whose controls are on/off switches cannot
express most of what anyone wants to add: an energy preference is one of
several values, a frequency floor is a number. The alternative, a typed
socket command per new capability, puts the plugin's domain into the core.
A described control keeps the core ignorant of what the control means, the
same way the firmware switches already were.

**How it is bounded.**

- **The description is checked once, where it enters.** `ToggleSpec.Check`
  refuses a shape no client can draw (an unknown kind, a choice without
  distinct values and labels, a range its step does not divide). The plugin
  host runs it on what a plugin describes; one bad toggle makes that
  plugin's toggles unavailable with the reason, rather than reaching clients
  that would have to guess.
- **One value rule for every write path.** `Accepts` covers all three kinds
  and refuses everything for `read_only`; the daemon also refuses a read-only
  write by name before parsing, and the CLI checks the same rule before
  sending. The GUI's slider snaps to the step (`settingsui.Snap`), so what it
  sends is legal.
- **A client skips what it cannot draw.** The rule `ToggleKindBool` already
  stated: an unknown kind drawn as a switch would send 0 or 1 to something
  that means neither.
- **Groups are cards.** Ungrouped toggles stay the FIRMWARE card; each group
  gets its own card, and the Settings rows are rebuilt when a new document
  draws different ones.
- **`tunable` and `Release` are for custom profiles** (the next decision):
  unset means power-profiles-daemon or the kernel owns the value.

**What was not added: a CPU boost plugin class.** The plan had one, so a
plugin could take over `[cpu] boost`. Its only consumer would have been the
amd-pstate plugin, and since decision 0181 the core boost driver already
writes per policy, which is what that plugin would have done. A protocol
class that exists for one plugin is a hack in the main application (Jeff,
2026-12-18: the core must make sense architecturally on its own). It is
additive if a real need appears.
