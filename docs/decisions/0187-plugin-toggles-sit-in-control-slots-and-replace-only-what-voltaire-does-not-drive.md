# Plugin toggles sit in control slots, and replace only what voltaire does not drive

**A plugin's toggle may name a slot — a quickbar control id (`cpu-boost`,
`lighting`, `tdp`, …) — with `replace` and `quick`
(`api.ToggleInfo.Slot/Replace/Quick`, `api/plugin.ToggleSpec`). The full
window draws every slotted toggle with its control, in that control's card;
a quick one is also a drawer entry of its own, which the user shows, hides
and moves in the quickbar editor; the Settings tab no longer shows them. `replace` hides the control's
own widgets only where its capability is absent or the toggle's own plugin
serves the control's class (`api.DeviceInfo.ServedBy`)**
(2026-12-18; `internal/controls/slots.go`, `internal/gui/togglerows.go`).

**Why declarative.** Jeff (2026-12-18) asked for plugins to extend or
replace built-in GUI controls, and rejected plugin-supplied UI programs: an
external window does not composite under gamescope, and an app outside
voltaire is outside its control. A slot is described with the control kinds
voltaire already draws (switch, choice, range, read-only).

**Why ids, not labels.** Labels are display text and change; the quickbar's
control ids are already a stable, user-visible contract (gui.toml).

**Why replace is conditional** (Jeff's choice of the three offered). A
control voltaire still drives — CPU boost on the Z13, which protocol 1 does
not let a plugin serve — is restored at startup, reconciled and settable from
the CLI. Hiding it in the GUI would leave two writers to one setting with one
of them invisible. Where voltaire does not drive it (the capability is
absent, or the plugin serves its class, `[lighting] method = "plugin:x"`),
the plugin's controls are the slot's whole content; elsewhere they are drawn
beside. A control with no class (autoswitch, the session's brightness) is
never replaced. On a device without the capability, a slot with toggles
makes the control available (`controls.Available`), so the user can put it
in the drawer.

**Why `quick`** (Jeff's choice). The drawer is quick controls and the full
window is in-depth (the drawer/window split); the plugin author marks which
of a slot's controls are quick, rather than the GUI guessing from order.

**Why a quick toggle is its own drawer entry** (Jeff, the same day: "a
configurable option that users can enable or disable"). It was first drawn
under its slot's control, which tied it to that control: amd-pstate's energy
preference could only be in the drawer together with the CPU boost switch.
As an entry of its own (`controls.Control.Toggle`; the per-device catalog in
slots.go) it is shown, hidden and moved like any control. By default it
follows its slot's control and is shown only when that control is in the
default drawer; a saved list naming a plugin that is gone is no complaint,
and the choice is kept for when it returns. A control a plugin replaces is
no drawer entry of its own (`controls.InDrawer`), since it would draw
nothing.

**Why drawn once** (Jeff's choice). A slotted toggle leaves its group card on
the Settings tab; tunable ones stay in the Profiles editor, which edits
profiles rather than the live machine. A slot this build does not know
leaves the toggle in its group, so a plugin written for a newer voltaire
still shows its controls.

Tests: `slots_test.go` (beside vs replace, the own-plugin rule, an absent
capability, unknown slots, quick rows, the signature) with negative controls;
the mirror tests carry the three fields through driver, wire and SDK. GUI
verified on the Z13 with the fakehw example (`internal/gui/CLAUDE.md`).
