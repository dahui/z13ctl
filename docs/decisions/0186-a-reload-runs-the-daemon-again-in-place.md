# A reload runs the daemon again in place, keeping its PID and sockets

**SIGHUP (`systemctl --user reload voltaire.service`), `voltaire reload` and
a change to the device files or plugins on disk all end in
`requestReload`: the new files must load with nothing left out that the
running ones did not, values voltaire set through a plugin the new files no
longer run are handed back, and the daemon stops as it would on SIGTERM but
with its listening sockets duplicated. `Run` returns a `*Reexec` and
`cmd/daemon.go` execs the same binary (`os.Executable`, so an upgraded one)
with the sockets' descriptors in `VOLTAIRE_LISTEN_FDS`** (2026-12-18;
`internal/daemon/reload.go`, `plugin.Fingerprint`).

**Why not exit and be restarted.** The unit's `Restart=on-failure` does not
restart a clean exit; exiting non-zero to force it logs a crash per reload
and runs into systemd's start limit after a few quick edits; and a daemon
run by hand has no supervisor at all. `Restart=always` would reach only new
installs: a packaged or `make install-service` unit keeps the old line. The
exec keeps the PID, so systemd sees one process throughout (it logs
"Reloading … Reloaded"; the daemon sends `RELOADING=1` and the new image
`READY=1`, and skips `STOPPING=1` for a reload).

**Why not rebuild the device inside the running daemon.** Every watcher
holds `d.hw`, and the startup path (assembly, the EC probe, the restore) is
what every test and hardware run covers. A second, in-process way to
assemble what the safety engine relies on would be the least-tested code
in the daemon. A restart was already safe: it does not reset the fan
controller or the Curve Optimizer (decision 0093).

**Why the sockets are carried.** Clients connecting during the gap queue
on the same socket and the new image answers them: on the Z13, 60 of 60
`profile --get` calls made across each reload succeeded. A self-made
socket's path is kept across the close (`SetUnlinkOnClose(false)`) and the
new image removes it on a real stop (`VOLTAIRE_LISTEN_UNLINK`).

**Refusals.** A broken overlay is otherwise skipped with a warning, so
taking it up would quietly drop an override the user relies on; a reload
whose files leave out anything new is refused, and the watch does not retry
the same files (`refusedFP`, with a flag: the fingerprint of no files is
"", which the zero value matched — found on the Z13 when the plugin and its
overlay were both removed). Refused too while the machine is going to sleep.

**What the watch looks at.** `plugin.Fingerprint`: each plugin's manifest,
device files and program, and the user's device files, by size, mode and
time. Not anything else in a plugin's directory, so a plugin writing a log
does not reload the daemon. Polled every 2 s; a change is taken up once it
has held for one more poll, so a run of writes is one reload.

**Hand-back.** A feature id is `<plugin>.<name>`; a value whose plugin the
new files do not run for toggles, or that is no longer installed, is
released while that plugin still runs. The next image could not: it would
not know what the old one wrote. On the Z13, removing amd-pstate under a
custom profile put EPP and the minimum frequency back to
power-profiles-daemon's values on all 32 policies.

**Inherited sockets are close-on-exec before any plugin starts.** systemd's
activated sockets (and a reload's) arrive without `FD_CLOEXEC`, and `Run`
started the plugins before taking them, so every plugin process inherited
the daemon's listening sockets and could have accepted a client's
connection in its place (seen on the Z13: amd-pstate held fds 3 and 4,
`voltaire.sock` and `z13ctl.sock`). `closeInheritedOnExec` runs first in
`Run`.

Tests: `reload_test.go` (the watch rule, refusals, hand-back, close-on-exec,
and a child process that re-execs and answers a connection made across it
with its unchanged PID); `fingerprint_test.go`. Negative controls run for
each.
