# CPU boost is written per policy, because power-profiles-daemon owns it

**Where amd-pstate gives each policy a `boost` file, the CPU boost driver
writes those and leaves the global `cpufreq/boost` switch on; a stored "off"
is re-asserted by the reconcile watcher; the power-profiles-daemon sync is
bounded and logged** (2026-12-18; `internal/drivers/linux/cpu.go`,
`internal/daemon/reconcile.go` `reassertBoost`, `linux/profile.go`
`execPPD`, the boost grant in `internal/perms/grants.go`). Found while
studying the z13ctl-plus fork for the amd-pstate plugin, and measured on the
Z13 with power-profiles-daemon 0.30.

**What was measured.** PPD's amd-pstate driver writes per-policy `boost` on
every profile change: 0 on power-saver, 1 on balanced and performance. With
the global switch at 0 the kernel rejects those writes, and PPD refuses the
whole profile: `powerprofilesctl set power-saver` failed with "Failed to
activate CPU driver 'amd_pstate': Error writing
'/sys/devices/system/cpu/cpufreq/policy11/boost': Invalid argument", and
platform_profile and EPP stayed where they were. voltaire wrote that global
switch for "boost off", so a user who turned boost off silently stopped PPD
following any profile switch, voltaire's own included. `execPPD` discarded
the error, and ran with no timeout under hwMu.

**Why per policy, and why that changes ownership.** Writing the policies
instead keeps PPD working. But it also means boost now fails the ownership
test of decision 0076 as stated there: PPD replays per-policy boost on every
profile change, so a voltaire "off" lasts until the next one. The rule
applied is Jeff's for every knob PPD owns: PPD keeps it unless the user sets
a value of their own. voltaire stores boost only when the user sets it
(unchanged), and the reconcile watcher now puts a stored "off" back when
anything turns it on, as it does for a custom TDP after a profile write. A
stored "on" is not enforced yet (PPD's power-saver turns it off); that, and
a way to hand boost back to PPD, come with profile-carried controls.

**Details.** Policies that disagree read as unknown. A global 0 left by an
earlier voltaire is set back to 1 first, since the policies refuse writes
under it. Until `voltaire setup` has granted the per-policy files (root's,
0644) the driver falls back to the global switch. A failed policy write puts
back the ones already written. `execPPD` now checks PPD is running, gives up
after 5 s, and logs a refused set with PPD's message.
