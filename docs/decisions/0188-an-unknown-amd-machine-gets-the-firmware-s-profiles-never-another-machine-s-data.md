# An unknown AMD machine gets the firmware's profiles, never another machine's data

**A machine no device file describes is matched by a fallback file
(`[device] fallback = true`, matched by `cpu_vendor` alone, tried only after
every ordinary file): `generic-amd` for an AMD CPU. It offers the firmware's
platform profiles, CPU boost and readings — nothing whose safe value depends
on the chassis. A machine nothing matches (today, any non-AMD machine no file
describes) is refused: `device.ErrUnknownDevice`, exit status 78, which
`voltaire.service` does not restart (`RestartPreventExitStatus=78`)**
(2026-12-18; `internal/device/match.go`, `internal/device/devices/generic-amd.toml`,
`main.go`).

**What it replaced.** Every earlier z13ctl ran on any machine as a Z13, and
2.0 kept that as `device.FallbackID`: an unknown machine was assembled from
the Z13's file — its power envelope, fan shape and floor, lighting zones,
buttons — with a note on stderr. Setup already refused such a machine, so in
practice the writes failed on permissions, but the daemon and GUI described a
Z13 that was not there, and any grant a user made by hand (or an old z13ctl
rule) would have let Z13 numbers reach another machine's hardware. Jeff
(2026-12-18): "this is a problem"; an unknown AMD machine gets a generic
module, an unknown Intel machine fails to launch.

**Why the firmware's profiles are the generic control** (Jeff's suggestion).
A power limit is safe only for the cooling it was chosen for, and an unknown
machine's is unknown. The platform profiles (amd-pmf, or the vendor's
driver) carry limits the manufacturer chose for that chassis, with the
firmware keeping its own fans, so voltaire never picks a number. The file
lists every kernel profile name; the kernel's `choices` decides which this
machine offers (decision 0095).

**Why a file, not code.** The fallback is device data like every machine's:
setup grants exactly what it declares (its perms golden is
`internal/perms/testdata/generic-amd.rules`), a user overlay can extend it,
and a future generic file for another CPU vendor is a data change.
`cpu_vendor` is refused outside a fallback file, where it would claim every
such machine ahead of the files that describe them; a fallback file with a
DMI pattern would be a machine's file in disguise.

**Why 78.** The daemon on an unsupported machine can only refuse again; with
`Restart=on-failure` systemd would restart it until the start limit. 78 is
sysexits' EX_CONFIG, and the CLI exits with it too, so a script can tell
"unsupported machine" from a failure.

**`voltaire daemon --machine <id>`** mirrors setup's flag: it runs a named
file instead of the matched one (the same hardware under another name, or
checking generic support on a described machine).

**Power limits are an opt-in on top, from the CPU's range** (Jeff, the same
day: hhd's approach too, "no reason not to do both"). `[power] method =
"amd-smu-cpu"` is `amd-smu` with the limits of a CPU class from a table
keyed by cpuinfo's model name (`internal/drivers/amd/cputable.go`, Handheld
Daemon's `CPU_DATA` smin/default/smax, never its overclock max). It is
offered only when the CPU is in the table, `ryzen_smu` is loaded and the
mailbox is writable, and the last is the administrator's word:
`sudo voltaire setup --generic-tdp`, recorded in the boot unit like
`--user-plugins`; `perms.For` never grants it, so dropping the flag takes it
back. Each missing piece is the unavailable reason, naming the opt-in.

- *The grant is the opt-in*, as for user plugins (decision 0185): voltaire
  runs unprivileged, so nothing it offers can write the SMU without an
  administrator having said so, and setup prints the warning at that moment.
  Setup refuses the flag on a machine with its own file or a CPU outside the
  table, where the mailbox would serve nothing; a kept flag that stopped
  applying is dropped with a note, so a package upgrade never fails on it.
- *The firmware is pinned to balanced while it is on* (the OXP's model):
  another profile's own limits could cap power below the slider. The table's
  defaults are that profile's stock row, so what voltaire reports there is
  what it wrote. Without the power control the pin is dropped and every
  firmware profile is offered, as before.
- *Slow and fast limits are held to the sustained range* (`NewSMUPower`),
  tighter than hhd's own slow/fast maxima.
- *The Ryzen AI MAX is left out.* hhd gives it 4–120 W, the chip's ceiling;
  the machines it ships in run from about 55 W to 120 W (the Z13 is measured
  safe to 75 W only with its fan floor), so no single range is safe for an
  unknown one. On the Z13 under `--machine generic-amd`, TDP is unavailable
  with that reason and setup refuses `--generic-tdp`.
