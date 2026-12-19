# Custom profiles carry tunable controls, on the TDP's model

**A custom profile carries values for tunable toggles
(`api.CustomProfile.Features`). Unset means the system owns the value
(power-profiles-daemon, the kernel); a value the user sets is an edit of a
custom profile, applied while it runs, put back by the reconcile watcher,
and handed back (`driver.ToggleReleaser`) when no running profile carries
it — and only when voltaire set it** (2026-12-18;
`internal/daemon/features.go`, `applyCustomHW`, `applyStockHW`,
`resetToStock`, `internal/gui/customcontrols.go`).

**Why.** Jeff's rule for anything power-profiles-daemon owns (2026-12-18):
leave it to PPD unless the user specifies a value, as with the TDP. The
z13ctl-plus fork writes EPP directly and fights PPD on every profile change
(decision 0076 rejected that for the core); carrying the value in a profile
gives the user their value without taking the knob from PPD when they have
none, and autoswitch then gives per-power-source values (the fork's
"Plugged In"/"On Battery" presets) with nothing new.

**The rules, each with what it prevents.**

- **A set is a profile edit** (`setTunable`): `resolveEditTargetLocked` and
  `freshImplicit`, exactly like `tdp --set`. On a firmware profile a bare set
  creates and activates `custom` holding only that value (decision 0083); a
  `--profile` edit of a profile not running writes nothing. A direct,
  unpersisted write would last until PPD's next profile change and nothing
  would put it back.
- **Activation clears what it does not carry** (decision 0090): a tunable
  the new profile does not list is handed back, so A → B → A gives the same
  machine.
- **Only what voltaire set is handed back** (`featuresApplied`, the analogue
  of `uvApplied`, decision 0067): handing back a value voltaire never
  replaced would be a write of its own, and a carried value whose plugin
  refused it was never replaced.
- **A firmware profile hands back before its own write** (`applyStockHW`,
  and `resetToStock` for `tdp-reset`/`tuning-reset`): writing
  `platform_profile` is what PPD answers with its values for the new
  profile, and those must land last. `tuning-reset` also forgets the
  profile's values; `tdp-reset` keeps them for a later recall.
- **The reconcile watcher puts a carried value back** (`reassertFeatures`,
  beside `reassertBoost`), standing down while suspending. It also applies a
  value whose plugin was down at activation, which is what re-applies after a
  plugin restart.
- **A reset never conjures `custom`** (decision 0084): `feature --reset` on
  a firmware profile does nothing.
- **What a plugin's release must do** is in `api/plugin.ReleaseHandler`:
  restore its captured value only while the value is still the one it wrote,
  and keep the capture across its own restart.

**What was not done.** A stored CPU boost "on" is still not re-asserted (only
a stored off is, decision 0181): the GUI's boost switch has no way to clear
the stored choice, so a user who turned boost off and back on would silently
keep boost on in power-saver for good.
