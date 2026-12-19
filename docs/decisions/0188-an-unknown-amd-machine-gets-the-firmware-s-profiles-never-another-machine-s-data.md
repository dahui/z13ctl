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
