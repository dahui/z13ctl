# Plugins ask for any sysfs outside the denied trees, and a user's only on opt-in

**A plugin's `[[perms]]` may name hidraw interfaces, read-only input nodes,
devices of five sysfs classes (with udev rules) or any directory under
`/sys` outside `plugin.DeniedSysfsTrees` (boot pass only). Setup grants the
`[[perms]]` of the plugins the machine's device file names: a packaged
plugin's after `plugin.CheckRootTrusted`, a user's only with
`setup --user-plugins`, read by running `voltaire plugins report` as that
user** (2026-12-18; `internal/plugin/perms.go`, `internal/perms/plugins.go`,
`cmd/setup_plugins.go`, `perms.reachable`).

**Why open.** The closed vocabulary left out cpufreq, powercap,
firmware-attributes and the SMU, so the first real plugin (amd-pstate) could
not be granted anything, and a user's plugin never could be. Jeff
(2026-12-18): limiting plugins to what mainline does removes the reason to
have them. The guards keep what is never acceptable, not what is unwise.

**What stays closed, at two layers (the manifest and `Grants.Validate`).**

- **Denied trees**: `/sys/kernel/{debug,tracing,security,config}`,
  `/sys/firmware` (the ACPI tables), `/sys/power`, `/sys/fs`, `/sys/module`.
- **No sweeping globs**: the first two levels under `/sys` are named, at most
  three globs, files directly in the directory and never the denylisted
  attributes (`bind`, `remove`, `new_id`, `driver_override`, …).
- **The boot pass re-checks what a glob found** after resolving symlinks
  (`reachable`): still under `/sys`, still outside the denied trees.
- The existing ones: no quote, newline or udev substitution reaches the rules
  file (`CheckRules` re-reads it); input read-only and never a typing
  keyboard; hidraw names its interface; a node at mode 0000 is left alone.

**Why a user's plugins are read by the user, not root.** Root reading a
user's home can be pointed at any file by a symlink or hard link, and a parse
error can echo its contents into the journal. Setup instead runs `voltaire
plugins report` with the user's uid, gid and groups and a clean environment,
and takes back JSON it validates exactly as it would a manifest; root never
opens the user's files. At boot (`--perms-only`) a failed report keeps what
is granted, since the user's home may not be mounted yet; a full run refuses,
since it would otherwise take the grants back.

**What a user's files cannot do.** They never decide voltaire's own grants:
setup matches the machine against the embedded and root-trusted packaged
device files only, so a user's overlay cannot point a core grant (a lighting
zone's hidraw interface) somewhere new. They can only name plugins, and only
with the opt-in, and the report must agree on the device id.

**The cost, stated.** A grant is the group's, not the plugin's, and what a
plugin writes (power limits, frequencies, the SMU mailbox) is outside
`safety.Engine`. Setup prints each plugin's grants as it makes them, and the
docs say to opt in only for plugins and users the administrator trusts.
