package daemon

// reconcile_test.go — decision coverage for the watcher that puts a custom fan
// curve back after the kernel drops it.
//
// Every case here goes through the pure reconcileTick. That is deliberate:
// the Z13 driver's sysfs path vars are unexported, so a daemon test that reached
// the apply path would write the developer's actual fan hardware.

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// tick is reconcileTick judged against the Z13 envelope, which is what every
// table case in this file describes. The envelope parameter exists for other
// devices; the decisions under test do not vary with it beyond the numbers.
func tick(prev reconcileState, obs reconcileObs) (reconcileState, reconcileAction) {
	return reconcileTick(prev, obs, testEnv)
}

// curveFor is reconcileCurveFor against the same envelope.
func curveFor(floorLimit int, want []api.FanCurvePoint) []api.FanCurvePoint {
	return reconcileCurveFor(testEnv, floorLimit, want)
}

// rampedFrom is curve(pwm) after the high-TDP ramp has raised the points it
// exceeds. The PWM values are the Z13 envelope's floor curve's, written out rather
// than computed, so the test states the expected outcome instead of restating the rule.
func rampedFrom(pwm int) []api.FanCurvePoint {
	// safety.FloorPWMAt evaluated at curve()'s temperatures (30,35,…,65), written out
	// rather than computed so the test states the outcome instead of the rule.
	ramp := []int{127, 127, 127, 133, 140, 152, 165, 190}
	out := curve(pwm)
	for i := range out {
		if out[i].PWM < ramp[i] {
			out[i].PWM = ramp[i]
		}
	}
	return out
}

func curve(pwm int) []api.FanCurvePoint {
	points := make([]api.FanCurvePoint, 8)
	for i := range points {
		points[i] = api.FanCurvePoint{Temp: 30 + i*5, PWM: pwm}
	}
	return points
}

// TestReconcileCustomFlagFollowsTheProfileMap covers what feeds obs.Custom:
// reconcileOnce derives it from ActiveCustomProfile, so a named profile must
// be defended exactly as "custom" is, and a stale or reserved name must not be.
// The apply path itself cannot be exercised here — the Z13 driver's path vars
// are unexported, so it would write the developer's real fan hardware.
func TestReconcileCustomFlagFollowsTheProfileMap(t *testing.T) {
	profiles := map[string]api.CustomProfile{
		"battery-uv": {Name: "battery-uv", FanCurve: &api.FanCurveState{Mode: 1, Points: curve(120)}},
		"balanced":   {Name: "balanced"}, // a hand-edited state file
	}
	tests := []struct {
		profile string
		want    bool
	}{
		{"battery-uv", true},
		{api.DefaultCustomProfile, true},
		{"balanced", false}, // reserved: the firmware profile always wins
		{"performance", false},
		{"deleted-profile", false},
		{"", false},
	}
	for _, tt := range tests {
		s := api.State{Profile: tt.profile, CustomProfiles: profiles}
		active, ok := s.ActiveCustomProfile()
		if ok != tt.want {
			t.Errorf("ActiveCustomProfile() with Profile=%q returned ok=%v, want %v", tt.profile, ok, tt.want)
		}
		if ok && tt.profile == "battery-uv" && active.FanCurve == nil {
			t.Error("the named profile's curve did not reach the watcher, so it would not be defended")
		}
	}
}

func TestReconcileTick(t *testing.T) {
	saved := curve(120)
	floorTDP := &api.TDPState{PL1SPL: 90, PL2SPPT: 90, FPPT: 90}

	tests := []struct {
		name      string
		obs       reconcileObs
		wantCurve bool
		// expect is the exact curve that must be restored. Leave it nil to mean
		// "obs.WantCurve, untouched" — the common case, and the one the floor rule
		// must not disturb.
		expect  []api.FanCurvePoint
		wantTDP bool
	}{
		{
			name: "stock profile is left alone even with hardware in auto",
			obs:  reconcileObs{Custom: false, WantCurve: saved, CurveMode: 2, PL1: 35},
		},
		{
			name: "curve still live: nothing to do",
			obs:  reconcileObs{Custom: true, WantCurve: saved, CurveMode: 1, PL1: 35},
		},
		{
			name: "unreadable mode: never act on an unknown",
			obs:  reconcileObs{Custom: true, WantCurve: saved, CurveMode: -1, PL1: 35},
		},
		{
			name: "full speed is more cooling than we would write",
			obs:  reconcileObs{Custom: true, WantCurve: saved, CurveMode: 0, PL1: 90},
		},
		{
			name:      "dropped to auto with a saved curve",
			obs:       reconcileObs{Custom: true, WantCurve: saved, CurveMode: 2, PL1: 35},
			wantCurve: true,
		},
		{
			name:      "unreadable PPT does not block restoring a saved curve",
			obs:       reconcileObs{Custom: true, WantCurve: saved, CurveMode: 2, PL1: -1},
			wantCurve: true,
		},
		{
			// Nothing to clamp, so the whole built-in floor curve is written.
			name:      "no saved curve but the high-TDP floor is required",
			obs:       reconcileObs{Custom: true, CurveMode: 2, PL1: testEnv.TDPMaxSafe + 1},
			wantCurve: true,
			expect:    testEnv.FloorCurve,
		},
		{
			// Caught on hardware: the saved curve is only vetted against the limit in
			// force when it is saved, and raising the TDP afterwards leaves sub-ramp
			// points in state. Each point comes up to the ramp — and only the ones
			// below it do; the temperatures stay as the user drew them, which is why
			// this expects the raised saved curve rather than the whole floor curve.
			name:      "saved curve below the ramp while the limit is high",
			obs:       reconcileObs{Custom: true, WantCurve: saved, CurveMode: 2, PL1: testEnv.TDPMaxSafe + 1},
			wantCurve: true,
			expect:    rampedFrom(120),
		},
		{
			// Flat at the scalar minimum clears it everywhere and still falls under
			// the ramp from the third point on, so the ramp raises it. Accepting this
			// curve verbatim is what let a 93W limit run 50% fans at 90°C.
			name:      "saved curve flat at the minimum is raised to the ramp",
			obs:       reconcileObs{Custom: true, WantCurve: curve(testEnv.FloorCurve[0].PWM), CurveMode: 2, PL1: testEnv.TDPMaxSafe + 1},
			wantCurve: true,
			expect:    rampedFrom(testEnv.FloorCurve[0].PWM),
		},
		{
			name: "no saved curve and the limit is safe",
			obs:  reconcileObs{Custom: true, CurveMode: 2, PL1: testEnv.TDPMaxSafe},
		},
		{
			name: "no saved curve and PPT unreadable",
			obs:  reconcileObs{Custom: true, CurveMode: 2, PL1: -1},
		},
		{
			name:    "PPT drifted from the saved custom value",
			obs:     reconcileObs{Custom: true, CurveMode: 1, PL1: 35, WantTDP: floorTDP},
			wantTDP: true,
		},
		{
			name: "PPT matches the saved value",
			obs:  reconcileObs{Custom: true, CurveMode: 1, PL1: 90, WantTDP: floorTDP},
		},
		{
			name: "unreadable PPT is not a TDP mismatch",
			obs:  reconcileObs{Custom: true, CurveMode: 1, PL1: -1, WantTDP: floorTDP},
		},
		{
			// The floor is a minimum, not an override. This case did not exist and
			// is the watcher-side half of the reported bug: a saved curve well above
			// the floor must be restored as drawn even under a high limit, which is
			// also what the engine's ApplyTDPSafely now does on the apply path.
			name:      "high limit restores a saved curve, raising only the ramp's top",
			obs:       reconcileObs{Custom: true, WantCurve: curve(204), CurveMode: 2, PL1: 90},
			wantCurve: true,
			expect:    rampedFrom(204),
		},
		{
			// And the PPT arm must not throw that curve away either — it used to
			// hand nil to ApplyTDPSafely, which then wrote the floor over a live
			// curve that already cleared it.
			name:      "high limit restores the curve and the drifted PPT together",
			obs:       reconcileObs{Custom: true, WantCurve: curve(204), CurveMode: 2, PL1: 60, WantTDP: floorTDP},
			wantCurve: true,
			wantTDP:   true,
		},
		{
			// The sleep hook released the fans on purpose so the EC can stop them
			// through s2idle. Restoring the curve here is the bug.
			name: "suspending: the deliberate release is not undone",
			obs:  reconcileObs{Custom: true, Suspending: true, WantCurve: saved, CurveMode: 2, PL1: 35},
		},
		{
			name: "suspending: a drifted PPT is left alone too",
			obs:  reconcileObs{Custom: true, Suspending: true, CurveMode: 1, PL1: 35, WantTDP: floorTDP},
		},
		{
			// The gap PR #26 left open: resume skipped its apply because the EC
			// was not answering, and this is the same WMI write two seconds later.
			// The sleep hook released the curve, so without the gate this row
			// restores it into a stalled EC.
			name: "EC wedged: a dropped curve is not written",
			obs:  reconcileObs{Custom: true, ECWedged: true, WantCurve: saved, CurveMode: 2, PL1: 35},
		},
		{
			name: "EC wedged: a drifted PPT is not written either",
			obs:  reconcileObs{Custom: true, ECWedged: true, CurveMode: 1, PL1: 35, WantTDP: floorTDP},
		},
		{
			// Not even the floor: raising it is a fan-curve write like any other.
			name: "EC wedged: a high limit with no floor is still left alone",
			obs:  reconcileObs{Custom: true, ECWedged: true, CurveMode: 2, PL1: 90},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, act := tick(reconcileState{}, tt.obs)

			if got := act.Curve != nil; got != tt.wantCurve {
				t.Errorf("restored a curve = %v, want %v", got, tt.wantCurve)
			}
			if got := act.TDP != nil; got != tt.wantTDP {
				t.Errorf("restored TDP = %v, want %v", got, tt.wantTDP)
			}
			if act.Curve != nil {
				// The whole curve, not just point 0. Comparing the first point alone
				// could not tell the floor curve from a saved curve that happens to
				// start at the floor, which is exactly the distinction the reported
				// bug turned on — and it could not see a clamp at all.
				want := tt.obs.WantCurve
				if tt.expect != nil {
					want = tt.expect
				}
				if len(act.Curve) != len(want) {
					t.Fatalf("restored %d points, want %d", len(act.Curve), len(want))
				}
				for i := range act.Curve {
					if act.Curve[i] != want[i] {
						t.Errorf("restored point %d = %+v, want %+v", i+1, act.Curve[i], want[i])
					}
				}
				if act.Reason == "" {
					t.Error("an action was returned with no reason to log")
				}
			}
		})
	}
}

// TestReconcileTickQuietsAfterRepeatedFailure covers the latch that keeps a
// restore which can never succeed — revoked permissions, an unbound driver —
// from writing a warning to the journal every two seconds forever.
func TestReconcileTickQuietsAfterRepeatedFailure(t *testing.T) {
	obs := reconcileObs{Custom: true, WantCurve: curve(120), CurveMode: 2, PL1: 35}

	// The loop increments failures itself; the tick must not clear them while
	// the hardware still disagrees.
	st := reconcileState{failures: reconcileQuietAfter, quiet: true}
	st, act := tick(st, obs)
	if act.none() {
		t.Fatal("tick stopped acting once quiet; it must keep restoring, only stop logging")
	}
	if !st.quiet {
		t.Error("quiet latch was cleared while the curve was still not live")
	}

	// A tick with nothing to do clears the latch, so the next real failure is
	// logged again.
	st, act = tick(st, reconcileObs{Custom: true, CurveMode: 1, PL1: 35})
	if !act.none() {
		t.Fatalf("tick acted on a live curve: %+v", act)
	}
	if st.quiet || st.failures != 0 {
		t.Errorf("state after a clean tick = %+v, want failures 0 and quiet false", st)
	}
}

// TestReconcileReasonDescribesWhatWasDone is the regression test for a log line
// that lied. The curve branch used to set act.Reason unconditionally, so a
// PPT-only reconcile on a curveless custom profile at a safe limit reported
// "high-TDP fan floor was released while the limit is still in force" — the TDP
// arm only fills in a reason when one is not already set, so the fan text won.
func TestReconcileReasonDescribesWhatWasDone(t *testing.T) {
	t.Parallel()

	_, act := tick(reconcileState{}, reconcileObs{
		Custom: true, WantCurve: nil, CurveMode: 2, PL1: 52,
		WantTDP: &api.TDPState{PL1SPL: 67},
	})
	if act.Curve != nil {
		t.Errorf("restored a curve for a profile that has none at a safe limit: %+v", act.Curve)
	}
	if act.TDP == nil {
		t.Fatal("the drifted PPT was not restored")
	}
	if strings.Contains(act.Reason, "fan") {
		t.Errorf("reason mentions fans for a PPT-only action: %q", act.Reason)
	}
}

// TestReconcileSuspendBudgetIsPerSuspend is the regression test for a stand-down
// budget that accumulated across suspends. reconcileState resets on a
// non-suspending tick, but a machine flapping sleep→wake→sleep faster than the 2 s
// poll never presents one — so the counter climbed until it expired *inside* a real
// pre-freeze window and the watcher undid the release. obs.SuspendGen fixes it.
func TestReconcileSuspendBudgetIsPerSuspend(t *testing.T) {
	t.Parallel()

	var st reconcileState
	// Well past the ceiling, each iteration a distinct suspend, and never an idle
	// tick in between — the flap loop that used to defeat the counter.
	for gen := 1; gen <= reconcileSuspendMaxTicks*3; gen++ {
		var act reconcileAction
		st, act = tick(st, reconcileObs{
			Custom: true, Suspending: true, SuspendGen: gen,
			WantCurve: curve(204), CurveMode: 2, PL1: 52,
		})
		if !act.none() {
			t.Fatalf("suspend %d: re-enabled the curve mid-suspend, undoing the release", gen)
		}
		if st.suspendedTicks != 1 {
			t.Fatalf("suspend %d: suspendedTicks = %d, want 1 — the budget carried over", gen, st.suspendedTicks)
		}
	}

	// The ceiling must still fire within a *single* suspend, which is the missed
	// resume signal it exists for.
	st = reconcileState{}
	for i := 1; i <= reconcileSuspendMaxTicks; i++ {
		var act reconcileAction
		st, act = tick(st, reconcileObs{
			Custom: true, Suspending: true, SuspendGen: 7,
			WantCurve: curve(204), CurveMode: 2, PL1: 52,
		})
		if i < reconcileSuspendMaxTicks && !act.none() {
			t.Fatalf("tick %d of one suspend acted before the ceiling", i)
		}
		if i == reconcileSuspendMaxTicks && act.none() {
			t.Fatal("the ceiling never fired within a single suspend, so a missed resume leaves the curve undefended")
		}
	}
}

// TestReconcileSuspendCeiling covers the backstop for a PrepareForSleep(false)
// that never arrives. Standing down while suspending is what keeps the sleep
// release from being undone; standing down *forever* would leave a custom curve
// undefended for the rest of the daemon's life, so the flag expires.
//
// The ceiling is counted in ticks rather than elapsed time because Go timers use
// CLOCK_MONOTONIC, which does not advance across suspend — these are awake ticks,
// and a real suspend consumes one or two of them.
func TestReconcileSuspendCeiling(t *testing.T) {
	obs := reconcileObs{Custom: true, Suspending: true, WantCurve: curve(120), CurveMode: 2, PL1: 35}

	var st reconcileState
	for i := 1; i < reconcileSuspendMaxTicks; i++ {
		var act reconcileAction
		st, act = tick(st, obs)
		if !act.none() {
			t.Fatalf("tick %d acted while suspending: %+v", i, act)
		}
		if st.suspendedTicks != i {
			t.Fatalf("suspendedTicks after tick %d = %d, want %d", i, st.suspendedTicks, i)
		}
	}

	st, act := tick(st, obs)
	if act.none() {
		t.Fatalf("the watcher never resumed defending the curve after %d suspending ticks",
			reconcileSuspendMaxTicks)
	}
	// reconcileOnce keys its "stale flag" log and the daemon-side clear on the
	// counter being back to zero, so the reset is part of the contract.
	if st.suspendedTicks != 0 {
		t.Errorf("suspendedTicks = %d after falling through, want 0", st.suspendedTicks)
	}
}

// TestReconcileSuspendClearsOnResume covers the ordinary path: the flag goes away
// on resume, and the counter goes with it so the next suspend gets a full window.
func TestReconcileSuspendClearsOnResume(t *testing.T) {
	st, _ := tick(reconcileState{},
		reconcileObs{Custom: true, Suspending: true, WantCurve: curve(120), CurveMode: 2, PL1: 35})
	if st.suspendedTicks != 1 {
		t.Fatalf("suspendedTicks = %d, want 1", st.suspendedTicks)
	}

	st, act := tick(st, reconcileObs{Custom: true, WantCurve: curve(120), CurveMode: 2, PL1: 35})
	if act.none() {
		t.Error("the curve was not defended again after the suspending flag cleared")
	}
	if st.suspendedTicks != 0 {
		t.Errorf("suspendedTicks = %d, want 0 once no longer suspending", st.suspendedTicks)
	}
}

func TestReconcileTickTracksProfileForLogging(t *testing.T) {
	st, _ := tick(reconcileState{lastHW: "performance"},
		reconcileObs{Custom: true, CurveMode: 1, ProfileHW: "balanced"})
	if st.lastHW != "balanced" {
		t.Errorf("lastHW = %q, want \"balanced\"", st.lastHW)
	}
}

// TestReconcileOnceIsRaceFree guards the aliasing hazard the watcher adds: it
// reads state.FanCurve.Points and state.TDP, which handlers mutate under d.mu.
// Run under -race.
//
// The daemon state deliberately holds a stock profile: reconcileTick returns no
// action for it whatever the hardware reports, so this exercises the snapshot
// and locking without any path to a sysfs write.
func TestReconcileOnceIsRaceFree(t *testing.T) {
	d := &Daemon{hw: &device.Device{}, state: sampleState()}
	d.state.Profile = "balanced"

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		var st reconcileState
		for range 200 {
			st = d.reconcileOnce(st)
		}
	}()
	go func() {
		defer wg.Done()
		for i := range 200 {
			d.mu.Lock()
			d.state.FanCurve.Points[0].PWM = i % 256
			d.state.TDP.PL1SPL = 20 + i%40
			d.mu.Unlock()
		}
	}()
	wg.Wait()

	// Guard the premise: if the profile were "custom", the ticks above would
	// have reached the apply path and written the machine's real fan hardware.
	if d.state.Profile != "balanced" {
		t.Fatalf("state.Profile = %q, want \"balanced\" — this test must never reach the apply path", d.state.Profile)
	}
}

// TestReconcileCurveForLeavesCurvelessProfilesAlone pins the third outcome of
// reconcileCurveFor: with no curve of the profile's own and a limit that needs no
// floor, nothing is written.
//
// The regression it guards is specific. reconcileOnce writes the TDP first and
// then recomputes the curve against the limit that write established, and it used
// to fall back to the tick's own act.Curve when the recomputation yielded nothing.
// act.Curve was computed against the *drifted* limit, so a curveless profile whose
// PPT had wandered above TDPMaxSafe had both arms fire, the TDP arm restored its own
// 52W, and the fallback then wrote the built-in high-TDP ramp — leaving both fans
// pinned to a 50% minimum on a profile that controls no fan curve at all. Nothing
// corrected it afterwards: pwm_enable read back as 1 ("the curve is live") and the
// TDP matched, so every later tick was a no-op.
func TestReconcileCurveForLeavesCurvelessProfilesAlone(t *testing.T) {
	t.Parallel()

	user := curve(220) // comfortably above the floor everywhere

	cases := []struct {
		name       string
		floorLimit int
		want       []api.FanCurvePoint
		expect     []api.FanCurvePoint
	}{
		{
			name:       "no curve and a safe limit writes nothing",
			floorLimit: 52,
			want:       nil,
			expect:     nil,
		},
		{
			name:       "no curve and a high limit writes the built-in floor",
			floorLimit: 90,
			want:       nil,
			expect:     testEnv.FloorCurve,
		},
		{
			name:       "a curve at a safe limit is written as drawn",
			floorLimit: 52,
			want:       user,
			expect:     user,
		},
		{
			name:       "a curve at a high limit is raised where the ramp demands it",
			floorLimit: 90,
			want:       curve(100),
			expect:     rampedFrom(100),
		},
		{
			name:       "a curve already above the ramp is untouched at a high limit",
			floorLimit: 90,
			want:       user,
			expect:     user,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := curveFor(tc.floorLimit, tc.want)
			if len(got) != len(tc.expect) {
				t.Fatalf("got %d points, want %d (got %v)", len(got), len(tc.expect), got)
			}
			for i := range got {
				if got[i] != tc.expect[i] {
					t.Fatalf("point %d = %v, want %v (got %v)", i, got[i], tc.expect[i], got)
				}
			}
		})
	}
}

// TestReconcileCurveForDoesNotMutateSavedCurve guards the same copying rule
// safety.FanCurveForTDP has: want aliases the profile's points in daemon state, so
// raising in place would rewrite the curve the user saved and leave nothing to
// restore when the limit comes back down.
func TestReconcileCurveForDoesNotMutateSavedCurve(t *testing.T) {
	t.Parallel()

	saved := curve(100)
	before := append([]api.FanCurvePoint(nil), saved...)

	curveFor(90, saved)

	for i := range saved {
		if saved[i] != before[i] {
			t.Fatalf("saved curve was mutated at point %d: %v, want %v", i, saved[i], before[i])
		}
	}
}

// TestUndervoltIsReappliedOnlyWhenTheResumeSignalWentMissing pins the one path
// that may re-send a Curve Optimizer offset.
//
// CO is write-only in the ryzen_smu interface — there is no readback — so the
// watcher cannot observe that hardware has lost it. A suspend clears it and
// restoreVolatileState puts it back; if that signal never arrives the offset stays
// at stock while daemon state reports it applied, and no observation can notice.
// The expired stand-down is the only evidence available, so it is the only trigger.
//
// The negative half matters as much as the positive: re-sending the offset on
// ordinary ticks would mean writing the CPU voltage curve every two seconds on no
// evidence at all.
func TestUndervoltIsReappliedOnlyWhenTheResumeSignalWentMissing(t *testing.T) {
	t.Parallel()

	co := -25
	base := reconcileObs{
		Custom:    true,
		WantCO:    &co,
		CurveMode: 1, // curve live, so no fan action of its own
		PL1:       52,
	}

	t.Run("not on an ordinary tick", func(t *testing.T) {
		t.Parallel()
		_, act := tick(reconcileState{}, base)
		if act.Undervolt != nil {
			t.Fatalf("Undervolt = %d on a tick with no suspend in progress", *act.Undervolt)
		}
	})

	t.Run("not while standing down", func(t *testing.T) {
		t.Parallel()
		obs := base
		obs.Suspending, obs.SuspendGen = true, 1
		var st reconcileState
		for i := 1; i < reconcileSuspendMaxTicks; i++ {
			var act reconcileAction
			st, act = tick(st, obs)
			if act.Undervolt != nil {
				t.Fatalf("tick %d: Undervolt re-applied inside the stand-down window", i)
			}
		}
	})

	t.Run("once the stand-down expires", func(t *testing.T) {
		t.Parallel()
		obs := base
		obs.Suspending, obs.SuspendGen = true, 1
		var st reconcileState
		var act reconcileAction
		for range reconcileSuspendMaxTicks {
			st, act = tick(st, obs)
		}
		if act.Undervolt == nil {
			t.Fatal("Undervolt was not re-applied after the stand-down expired")
		}
		if *act.Undervolt != co {
			t.Errorf("Undervolt = %d, want %d", *act.Undervolt, co)
		}
		if !strings.Contains(act.Reason, "resume") {
			t.Errorf("Reason = %q, want it to mention the missing resume", act.Reason)
		}
	})

	t.Run("nothing to re-apply when the profile sets no offset", func(t *testing.T) {
		t.Parallel()
		obs := base
		obs.WantCO = nil
		obs.Suspending, obs.SuspendGen = true, 1
		var st reconcileState
		var act reconcileAction
		for range reconcileSuspendMaxTicks {
			st, act = tick(st, obs)
		}
		if act.Undervolt != nil {
			t.Fatalf("Undervolt = %d for a profile with no offset", *act.Undervolt)
		}
	})

	t.Run("a real resume clears the budget without re-applying", func(t *testing.T) {
		t.Parallel()
		obs := base
		obs.Suspending, obs.SuspendGen = true, 1
		var st reconcileState
		for range reconcileSuspendMaxTicks - 1 {
			st, _ = tick(st, obs)
		}
		// PrepareForSleep(false) arrived: the flag drops before the budget expires.
		obs.Suspending = false
		_, act := tick(st, obs)
		if act.Undervolt != nil {
			t.Fatalf("Undervolt = %d after a resume that did arrive", *act.Undervolt)
		}
	})
}

// TestReconcileReappliesTDPAfterAProfileWrite covers the external half of issue
// #22. A platform_profile write by anyone resets the power limits to that
// profile's own, while the ppt_* cache keeps showing the custom value — so the
// drift check alone never fires. The watcher re-writes the TDP on the two traces
// such a write leaves: platform_profile changing, or the custom curve dropped.
func TestReconcileReappliesTDPAfterAProfileWrite(t *testing.T) {
	saved := curve(120)
	tdp := &api.TDPState{PL1SPL: 30, PL2SPPT: 30, FPPT: 30, APUSPPT: 30, PlatformSPPT: 30}

	tests := []struct {
		name      string
		lastHW    string
		obs       reconcileObs
		wantTDP   bool
		wantCurve bool
		// wantRoutine: the notification is the only evidence, which the daemon's
		// own fan releases also produce, so it must not be logged as a warning.
		wantRoutine bool
	}{
		{
			// PPD on an AC transition, on a curveless profile: the only trace.
			name:    "platform_profile changed under a custom TDP",
			lastHW:  "balanced",
			obs:     reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "performance"},
			wantTDP: true,
		},
		{
			// Same-value write with a curve live: the dropped curve is the trace,
			// and the cached PL1 still "matches".
			name:      "curve dropped while the cached PL1 matches",
			lastHW:    "balanced",
			obs:       reconcileObs{Custom: true, WantCurve: saved, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "balanced"},
			wantTDP:   true,
			wantCurve: true,
		},
		{
			// The remaining #22 case: PPD re-writes the *same* profile on a charger
			// transition, or another tool releases fans already on auto, on a
			// curveless custom profile. platform_profile reads the same and there
			// is no curve to find dropped; only the kernel's notification says the
			// limit was reset.
			name:        "same-value write reported by the kernel",
			lastHW:      "balanced",
			obs:         reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "balanced", PolicyWritten: true},
			wantTDP:     true,
			wantRoutine: true,
		},
		{
			// The notification alone is enough even on the first tick.
			name:        "reported write on the first tick",
			lastHW:      "",
			obs:         reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "balanced", PolicyWritten: true},
			wantTDP:     true,
			wantRoutine: true,
		},
		{
			// A profile change is evidence of its own, and stays a warning when the
			// notification arrives with it.
			name:    "reported write that also changed the profile",
			lastHW:  "balanced",
			obs:     reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "performance", PolicyWritten: true},
			wantTDP: true,
		},
		{
			// The daemon's own switch, then a custom TDP edit before the next
			// tick: the re-apply still happens, logged as routine.
			name:        "profile changed by the daemon itself",
			lastHW:      "performance",
			obs:         reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "balanced", PolicyWritten: true, OwnProfileWrite: "balanced"},
			wantTDP:     true,
			wantRoutine: true,
		},
		{
			// A daemon write to one value does not vouch for a change to another.
			name:    "profile changed to something the daemon did not write",
			lastHW:  "performance",
			obs:     reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "quiet", OwnProfileWrite: "balanced"},
			wantTDP: true,
		},
		{
			// So is a dropped curve.
			name:      "reported write that dropped the curve",
			lastHW:    "balanced",
			obs:       reconcileObs{Custom: true, WantCurve: saved, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "balanced", PolicyWritten: true},
			wantTDP:   true,
			wantCurve: true,
		},
		{
			name:   "reported write but the profile sets no TDP",
			lastHW: "balanced",
			obs:    reconcileObs{Custom: true, CurveMode: 2, PL1: 52, ProfileHW: "balanced", PolicyWritten: true},
		},
		{
			// Our own profile writes notify too; they land on firmware profiles.
			name:   "reported write on a firmware profile",
			lastHW: "balanced",
			obs:    reconcileObs{WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "balanced", PolicyWritten: true},
		},
		{
			// The daemon's first observation has nothing to compare against.
			name:   "first tick is not a change",
			lastHW: "",
			obs:    reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "performance"},
		},
		{
			name:   "profile changed but the profile sets no TDP",
			lastHW: "balanced",
			obs:    reconcileObs{Custom: true, CurveMode: 2, PL1: 52, ProfileHW: "performance"},
		},
		{
			name:   "nothing changed",
			lastHW: "balanced",
			obs:    reconcileObs{Custom: true, WantCurve: saved, WantTDP: tdp, CurveMode: 1, PL1: 30, ProfileHW: "balanced"},
		},
		{
			// A firmware profile is never defended, whatever happens underneath.
			name:   "not a custom profile",
			lastHW: "balanced",
			obs:    reconcileObs{WantTDP: tdp, CurveMode: 2, PL1: 30, ProfileHW: "performance"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st, act := tick(reconcileState{lastHW: tt.lastHW}, tt.obs)
			if got := act.TDP != nil; got != tt.wantTDP {
				t.Errorf("re-applied TDP = %v, want %v (reason %q)", got, tt.wantTDP, act.Reason)
			}
			if got := act.Curve != nil; got != tt.wantCurve {
				t.Errorf("restored curve = %v, want %v", got, tt.wantCurve)
			}
			if !act.none() && act.Reason == "" {
				t.Error("an action was returned with no reason to log")
			}
			if act.Routine != tt.wantRoutine {
				t.Errorf("routine = %v, want %v (reason %q)", act.Routine, tt.wantRoutine, act.Reason)
			}
			if st.lastHW != tt.obs.ProfileHW {
				t.Errorf("lastHW = %q, want %q latched for the next tick", st.lastHW, tt.obs.ProfileHW)
			}
		})
	}
}

// TestReconcileSourceChangeDriftIsRoutine: asus-armoury keeps separate AC and
// battery limits, so a charger edge makes the PL1 readback move to the other
// table's value. The watcher re-writes the profile's limit either way; what this
// pins is that the re-write is logged as routine only when a source change
// explains the drift, within reconcileSourceGraceTicks of it.
func TestReconcileSourceChangeDriftIsRoutine(t *testing.T) {
	tdp := &api.TDPState{PL1SPL: 30, PL2SPPT: 30, FPPT: 30, APUSPPT: 30, PlatformSPPT: 30}
	type step struct {
		source string // "ac", "battery", or "" for not read
		pl1    int
		curve  bool // the saved curve was found dropped
	}
	obsFor := func(s step) reconcileObs {
		o := reconcileObs{Custom: true, WantTDP: tdp, CurveMode: 1, PL1: s.pl1, ProfileHW: "balanced"}
		if s.curve {
			o.WantCurve, o.CurveMode = curve(120), 2
		}
		if s.source != "" {
			o.SourceKnown, o.OnAC = true, s.source == "ac"
		}
		return o
	}
	tests := []struct {
		name        string
		steps       []step // every step but the last must leave the hardware alone
		wantRoutine bool
		wantReason  string
	}{
		{
			name:        "drift on the tick the source changed",
			steps:       []step{{"ac", 30, false}, {"battery", 35, false}},
			wantRoutine: true,
			wantReason:  "power source changed",
		},
		{
			name:        "drift on the tick after the source changed",
			steps:       []step{{"ac", 30, false}, {"battery", 30, false}, {"battery", 35, false}},
			wantRoutine: true,
			wantReason:  "power source changed",
		},
		{
			name:       "drift two ticks after the source changed",
			steps:      []step{{"ac", 30, false}, {"battery", 30, false}, {"battery", 30, false}, {"battery", 35, false}},
			wantReason: "no longer matches",
		},
		{
			name:       "drift with no source change",
			steps:      []step{{"ac", 30, false}, {"ac", 35, false}},
			wantReason: "no longer matches",
		},
		{
			// A tick that did not read the source forgets it, so the next
			// reading has nothing to differ from.
			name:       "an unread source resets the latch",
			steps:      []step{{"ac", 30, false}, {"", 30, false}, {"battery", 35, false}},
			wantReason: "no longer matches",
		},
		{
			name:       "a dropped curve keeps its own reason",
			steps:      []step{{"ac", 30, false}, {"battery", 35, true}},
			wantReason: "fan curve was disabled",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := reconcileState{lastHW: "balanced"}
			var act reconcileAction
			for i, s := range tt.steps {
				st, act = tick(st, obsFor(s))
				if i < len(tt.steps)-1 && !act.none() {
					t.Fatalf("step %d acted (%q); the setup steps must leave the hardware alone", i, act.Reason)
				}
			}
			if act.TDP == nil {
				t.Fatalf("drift was not repaired (reason %q)", act.Reason)
			}
			if act.Routine != tt.wantRoutine {
				t.Errorf("routine = %v, want %v (reason %q)", act.Routine, tt.wantRoutine, act.Reason)
			}
			if !strings.Contains(act.Reason, tt.wantReason) {
				t.Errorf("reason = %q, want it to mention %q", act.Reason, tt.wantReason)
			}
		})
	}
}

// TestReconcileComparesTheEffectiveTDP: a profile saved under asus-nb-wmi's 5 W
// floor reads back clamped on asus-armoury. Comparing the stored value would see
// drift on every tick and re-write the limit every two seconds forever.
func TestReconcileComparesTheEffectiveTDP(t *testing.T) {
	env := testEnv
	env.Interface = "asus-armoury"
	env.TDPMin, env.TDPMaxForced = 28, 80
	env.PL2 = driver.PowerRange{Min: 32, Max: 92}
	env.PL3 = driver.PowerRange{Min: 45, Max: 93}
	env.NoSPPTMirrors = true

	stored := &api.TDPState{PL1SPL: 15, PL2SPPT: 15, FPPT: 15, APUSPPT: 15, PlatformSPPT: 15}
	obs := reconcileObs{Custom: true, WantTDP: stored, CurveMode: 2, PL1: 28, ProfileHW: "balanced"}
	if _, act := reconcileTick(reconcileState{lastHW: "balanced"}, obs, env); act.TDP != nil {
		t.Fatalf("a 15 W profile reading back armoury's 28 W was re-applied (%q): it would be every tick", act.Reason)
	}
	obs.PL1 = 60 // someone else's limit
	_, act := reconcileTick(reconcileState{lastHW: "balanced"}, obs, env)
	if act.TDP == nil || *act.TDP != (api.TDPState{PL1SPL: 28, PL2SPPT: 32, FPPT: 45}) {
		t.Errorf("re-applied TDP = %+v, want the profile as armoury holds it (28/32/45)", act.TDP)
	}
}

// TestWatchPolicyWritesIgnoresAPlainFile: the watcher waits for POLLPRI, which
// only sysfs_notify raises. A regular file never raises it, so the watcher must
// neither report a write nor spin, and must return once ctx ends. A missing
// attribute (throttle_thermal_policy on a kernel built without the deprecated
// asus-wmi attributes) must not stop it watching the other. (The real
// notification cannot be produced outside sysfs; it is verified on hardware.)
func TestWatchPolicyWritesIgnoresAPlainFile(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/platform_profile"
	if err := os.WriteFile(path, []byte("balanced\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d := &Daemon{hw: &device.Device{Profiles: notifyingProfiles{paths: []string{path, dir + "/throttle_thermal_policy"}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { d.watchPolicyWrites(ctx); close(done) }()

	if err := os.WriteFile(path, []byte("balanced\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("watchPolicyWrites did not return after ctx ended")
	}
	if d.policyWritten.Load() {
		t.Error("a plain file write was reported as a thermal policy write")
	}
}

// TestWatchPolicyWritesWithNothingToWatch: with no attribute present, or a
// profile driver that names none, the watcher returns at once instead of
// polling nothing until shutdown.
func TestWatchPolicyWritesWithNothingToWatch(t *testing.T) {
	dir := t.TempDir()
	for name, d := range map[string]*Daemon{
		"attributes missing": {hw: &device.Device{Profiles: notifyingProfiles{paths: []string{dir + "/a", dir + "/b"}}}},
		"driver names none":  {hw: &device.Device{}},
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { d.watchPolicyWrites(context.Background()); close(done) }()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("watchPolicyWrites kept running with nothing to watch")
			}
		})
	}
}

// notifyingProfiles is a profile driver that names policy attributes and does
// nothing else.
type notifyingProfiles struct{ paths []string }

func (notifyingProfiles) Names() []string              { return nil }
func (notifyingProfiles) Get() (string, error)         { return "balanced", nil }
func (notifyingProfiles) Set(string) error             { return nil }
func (notifyingProfiles) Default() string              { return "" }
func (notifyingProfiles) Label(n string) string        { return n }
func (p notifyingProfiles) PolicyWritePaths() []string { return p.paths }
