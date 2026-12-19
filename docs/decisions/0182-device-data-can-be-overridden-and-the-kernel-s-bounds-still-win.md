# Device data can be overridden, and the kernel's bounds still win

**A device file from a plugin or from `~/.config/voltaire/devices/` may
replace a built-in one whole (same `id`) or change it with an overlay
(`[device] extends`), deep-merged onto the base's TOML before the strict
decode; drivers that read the kernel's bounds keep enforcing them whatever
the file says** (2026-12-18; `internal/device/load.go`, `overlay.go`,
`TestAnOverrideCannotWidenTheKernelsBounds` in `internal/drivers/asus`).

**Why.** Until this change an extra device file could describe a new machine
and nothing else: built-in files always won, and could not name a plugin.
That left the plugin tier unable to attach to any machine voltaire supports,
and a user who wanted a different number had only one route, a fork.
Jeff's rule: the plugin system exists so people extend voltaire instead of
forking it, so built-in data must be overridable, both ways, with the docs
saying plainly that a power override is at the user's own risk.

**How it is bounded.**

- **Merging happens on TOML, not on the decoded struct.** Tables merge key
  by key; every other value, arrays of tables included, replaces the base's
  whole. The merged document is re-encoded and goes through `ParseConfig`, so
  a misspelt key in an overlay is refused and the result is validated as a
  whole, exactly as a hand-written file would be. Merging structs would have
  needed a zero-means-unset convention the schema does not have.
- **A replacement drops every earlier override of that id**, since it is the
  machine's whole description; an overlay keeps the base's source and adds
  itself to `Overrides`.
- **Precedence is packaged plugins, user plugins, the user's device
  directory**, each rank applying whole files before overlays so an overlay
  can extend a machine a later-named file adds.
- **A new id never steals a match.** New machines are appended after every
  existing file, so a file claiming the Z13's DMI under another id matches
  after the built-in one. Changing a known machine takes its id.
- **`keyboard_node` stays built-in only.** A file from outside voltaire may
  not use it; an overlay that leaves `[[buttons]]` alone keeps the built-in
  buttons, reviewed `keyboard_node` and all. Built-in files still may not name
  a plugin, but an override may: that is how a plugin is attached.
- **The kernel's bounds still win.** asus-armoury's PPT `min_value`/
  `max_value` replace the file's PL1 range and PL2/PL3 ranges in the envelope
  every check reads, and every write is clamped to them; a fan point count
  that disagrees with hwmon turns curve control off (decision 0053). Where the
  kernel reports nothing (asus-nb-wmi, the AMD SMU) the override is what is
  enforced, which is what the docs' danger callout says.
- **Every override is visible.** The daemon logs it at start with the keys
  it changed (`Config.Changed`, measured against the file before any
  override); `device-get` carries `source` and `overrides`, and
  `voltaire status` lists them.
