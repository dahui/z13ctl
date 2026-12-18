# Setup checks what it writes, and records what it granted so the next run can take it back

**Every grant passes `Grants.Validate` before it is rendered, the rendered
rules pass `CheckRules` before setup writes them, the boot pass leaves a
mode-0000 sysfs file alone, and the rules file records its grants
(`# voltaire-grants:`) so a later run revokes what it no longer grants**
(2026-12-18; `internal/perms/guards.go`, `udev.go`, `apply.go`, `cmd/setup.go`).
Phase P0 of the plugin tier (`.claude/plans/plugin-tier.md`), done first
because it holds with or without plugins.

**Why validate trusted values.** Until now every grant came from compiled-in
constants and the embedded device files, and `Rules` interpolated them into
the udev file unescaped: names into `ATTRS{name}=="…"`, paths into the
single-quoted `sh -c` of a `RUN+=`, descriptions into `#` comment lines. The
boot pass globbed and chowned whatever a `Sysfs` grant named, with no prefix
check. That was safe only because nobody could put another value there. The
plugin tier will (packaged manifests' `[[perms]]`), so the check now lives
where the values are used rather than in review: `Validate` refuses any value
that could close a quote, start a line, use a udev substitution (`$`, `%`) or
glob, or name a path outside `/sys` or with `..`; a sysfs rule's `Udev` may
hold only `==` matches on ACTION/SUBSYSTEM/KERNEL/DRIVER/ATTR{…}. `For` runs
it, so an embedded device file that trips it fails `make test`.

**`CheckRules` is `TestRulesGuards` moved into production.** The test held
every device's rules to a closed set of line shapes (input read-only and
keyboard-guarded or DMI-scoped, hidraw by ENV interface, RUN only as the
missing-file-skipping grant loop, the energy counter read-only). setup now
runs the same check on the file it is about to write and refuses on a
failure, since udev runs that file as root. The test calls it, and
`TestCheckRulesRefuses` is its negative control. Comment text is sanitized
(`comment()`): a newline in a description would end the comment and make the
rest a rule. `--group` must be a portable group name (`ValidGroup`), since it
is written into `GROUP=` and the loop.

**Mode 0000 for sysfs too.** Decision 0032 covered device nodes (`hidden()`
in the input and hidraw passes); `set()`, which grants sysfs files, did not
check. It does now: a file another tool hid is skipped and counted.

**Revocation needs a record.** setup used to forget what an earlier run
granted: a device file that dropped a section, or a run for another machine,
left the old grants in place until the next boot recreated the nodes, and
forever for files nothing recreates. The rules file now carries its grants as
one JSON comment line; `ParseGrants` reads it back (a missing, unparsable or
invalid record reads as nothing, so nothing unknown is revoked). A full run
revokes `previous.Minus(new)` before applying the new grants (so anything the
two share is re-granted at once), comparing by target and access rather than
description, and re-triggers input nodes when a button grant went.
`--remove` reverts the recorded grants as well as every embedded device
file's — read before it deletes the file, which the first version of it got
wrong and `TestSetupRemoveRevertsRecordedGrants` caught.

Negative controls run: identity `comment()`, `Validate`/`CheckRules`
returning nil (30 refused inputs accepted), the hidden check removed, and the
revocation block disabled each fail their test.
