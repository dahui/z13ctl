package daemon

// telemetry_test.go — the sampler's decision table and the telemetry-history
// handler.
//
// The sampler is the one watcher that writes no hardware, so unlike the
// reconcile and power-source tables these cases can drive sampleOnce itself:
// the worst it can do on the developer's machine is read hwmon. The handler
// cases stay on the ring, which is where the behaviour worth pinning is.

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/voltaire-app/voltaire/api/v2"
	"github.com/voltaire-app/voltaire/v2/internal/device"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
	"github.com/voltaire-app/voltaire/v2/internal/telemetryplot"
	"github.com/voltaire-app/voltaire/v2/internal/telemetryring"
)

func TestTelemetryTick(t *testing.T) {
	cases := []struct {
		name string
		obs  telemetryObs
		want bool
	}{
		{"normal running", telemetryObs{HasSource: true, RingCap: 300}, true},
		{"no telemetry driver", telemetryObs{RingCap: 300}, false},
		{"device keeps no history", telemetryObs{HasSource: true}, false},
		// The gate this test exists for. It is not the powersource lesson —
		// this watcher writes nothing — but a sample taken after the pre-sleep
		// release records the released machine, so the graph would show a
		// thermal cliff seconds before a suspend that explains nothing.
		{"suspending", telemetryObs{Suspending: true, HasSource: true, RingCap: 300}, false},
		{"suspending with nothing to sample anyway", telemetryObs{Suspending: true}, false},
		// Unlike the suspend gate, this one is a safety property: Sample reads fan
		// RPM over asus-wmi once a second, and a read into a stalled EC holds the
		// ACPI global mutex as surely as a write does.
		{"EC wedged", telemetryObs{ECWedged: true, HasSource: true, RingCap: 300}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			act := telemetryTick(tc.obs)
			if act.Sample != tc.want {
				t.Errorf("telemetryTick(%+v).Sample = %v, want %v (reason %q)",
					tc.obs, act.Sample, tc.want, act.Reason)
			}
			if !act.Sample && act.Reason == "" {
				t.Error("a tick that declines to sample must say why")
			}
		})
	}
}

func TestSamplerStandsDownWhileSuspending(t *testing.T) {
	// End to end through sampleOnce rather than the tick alone, because the
	// gate is only worth anything if the watcher consults it — powerSourceOnce
	// was the watcher that had the flag available and did not. The stub
	// source, not testDev: testDev's telemetry exists only where the machine
	// running the test has the sensors, so on a CI runner the ring stayed
	// empty and the test failed for a reason that had nothing to do with it.
	d := &Daemon{hw: &device.Device{Telemetry: stubTelemetry{temp: 50}}, telemetry: telemetryring.New(10)}

	d.mu.Lock()
	d.suspending = true
	d.mu.Unlock()
	d.sampleOnce()
	if got := d.history().Len(); got != 0 {
		t.Fatalf("sampled %d times while suspending, want 0", got)
	}

	d.mu.Lock()
	d.suspending = false
	d.mu.Unlock()
	d.sampleOnce()
	if got := d.history().Len(); got != 1 {
		t.Errorf("after the resume the ring holds %d samples, want 1", got)
	}
}

func TestHistoryIsNeverNil(t *testing.T) {
	// Every test in this package builds a Daemon as a struct literal, so the
	// ring is nil far more often than not; a nil *Ring would panic inside a
	// socket handler.
	d := &Daemon{hw: testDev}
	if d.history() == nil {
		t.Fatal("history() = nil")
	}
	d.history().Add(time.Now(), driver.Sample{TempC: 50})
	if got := d.history().Len(); got != 0 {
		t.Errorf("the substitute ring retained %d samples, want 0", got)
	}
}

func TestTelemetryHistoryHandler(t *testing.T) {
	ring := telemetryring.New(10)
	// Samples land on half-seconds so that no sample sits *on* a window
	// boundary. The handler reads the real clock — it must — so it is always a
	// few microseconds later than this `now`, and a sample seeded exactly at
	// the cutoff falls in or out depending on scheduling. The inclusive
	// boundary itself is pinned in telemetryring's own tests, against a fixed
	// instant, which is the only place it can be tested without a flake.
	now := time.Now()
	for i := range 6 {
		ring.Add(now.Add(time.Duration(i-5)*time.Second-500*time.Millisecond), driver.Sample{
			TempC: 40 + i,
			RPM:   []int{1000 + i, 2000 + i},
		})
	}
	d := &Daemon{hw: testDev, telemetry: ring}

	t.Run("window selects the newest samples", func(t *testing.T) {
		// -2.5s, -1.5s and -0.5s fall inside a 3s window; -3.5s and older do not.
		resp := d.handleTelemetryHistory(request{Cmd: "telemetry-history", Seconds: 3})
		if !resp.OK {
			t.Fatalf("handler failed: %s", resp.Error)
		}
		if len(resp.History) != 3 {
			t.Fatalf("got %d samples, want 3", len(resp.History))
		}
		if resp.History[0].TempC != 43 || resp.History[2].TempC != 45 {
			t.Errorf("history = %+v, want 43..45 oldest first", resp.History)
		}
		if resp.History[0].At >= resp.History[2].At {
			t.Error("timestamps are not increasing; samples must be oldest first")
		}
	})

	t.Run("no seconds means the whole retained history", func(t *testing.T) {
		// Deliberately different from telemetryring.Since, which refuses a
		// non-positive window: the ring cannot tell "everything" from a failed
		// parse, the protocol can, and every other read command here answers
		// with all it has when given no argument.
		resp := d.handleTelemetryHistory(request{Cmd: "telemetry-history"})
		if !resp.OK || len(resp.History) != 6 {
			t.Errorf("got %d samples, want all 6", len(resp.History))
		}
	})

	t.Run("empty history is a list, not null", func(t *testing.T) {
		empty := &Daemon{hw: testDev, telemetry: telemetryring.New(10)}
		resp := empty.handleTelemetryHistory(request{Cmd: "telemetry-history", Seconds: 60})
		if !resp.OK {
			t.Fatalf("handler failed: %s", resp.Error)
		}
		if resp.History == nil {
			t.Error("History = nil; a daemon with no samples yet has an empty list, not an absent field")
		}
	})

	t.Run("no telemetry capability is an error", func(t *testing.T) {
		bare := &Daemon{hw: &device.Device{}}
		resp := bare.handleTelemetryHistory(request{Cmd: "telemetry-history", Seconds: 60})
		if resp.OK {
			t.Error("a device with no telemetry source answered ok")
		}
	})
}

func TestTelemetryHistoryDispatches(t *testing.T) {
	// dispatch routing, so a handler that exists but is unreachable is caught.
	d := &Daemon{hw: testDev, telemetry: telemetryring.New(4)}
	if resp := d.dispatch(request{Cmd: "telemetry-history", Seconds: 5}); !resp.OK {
		t.Errorf("dispatch(telemetry-history) = %+v, want ok", resp)
	}
}

func TestNewTelemetryRingSizesFromDeviceData(t *testing.T) {
	// One number, one place: the ring's capacity and the window the document
	// advertises both come from the device's declared history_seconds.
	want := testDev.Telemetry.Info().HistorySeconds
	if got := newTelemetryRing(testDev).Cap(); got != want {
		t.Errorf("ring capacity = %d, want %d (1 Hz over the declared window)", got, want)
	}
	if got := newTelemetryRing(nil).Cap(); got != 0 {
		t.Errorf("a nil device got a ring of %d, want 0", got)
	}
}

// packagePowerW's table. RAPL publishes a cumulative energy counter, so every
// power figure is a difference — and the failure modes are all about the cases
// where a difference is meaningless: no baseline, a clock that moved backwards,
// a gap across a suspend, and the two ways a counter can go down.
func TestPackagePowerFromTheEnergyCounter(t *testing.T) {
	t.Parallel()

	base := time.Unix(1_700_000_000, 0)
	const maxUJ = 262_143_328_850

	cases := []struct {
		name  string
		prev  energyReading
		cur   energyReading
		want  float64
		wantK bool
	}{
		{
			name:  "one second at 20 W",
			prev:  energyReading{at: base, uj: 1_000_000, maxUJ: maxUJ},
			cur:   energyReading{at: base.Add(time.Second), uj: 21_000_000, maxUJ: maxUJ},
			want:  20,
			wantK: true,
		},
		{
			name:  "half a second doubles the rate",
			prev:  energyReading{at: base, uj: 0, maxUJ: maxUJ},
			cur:   energyReading{at: base.Add(500 * time.Millisecond), uj: 10_000_000, maxUJ: maxUJ},
			want:  20,
			wantK: true,
		},
		{
			// The counter wrapped: 262 kJ is ~73 minutes at 60 W, so this is
			// rare but real, and reading it as a reset would lose a sample
			// every hour or so.
			name:  "wrap is arithmetic, not a reset",
			prev:  energyReading{at: base, uj: maxUJ - 5_000_000, maxUJ: maxUJ},
			cur:   energyReading{at: base.Add(time.Second), uj: 5_000_000, maxUJ: maxUJ},
			want:  10,
			wantK: true,
		},
		{
			// Indistinguishable from a wrap by the values alone, which is why
			// the sanity ceiling exists: read as a wrap this is ~262 kW.
			name: "a reset is refused, not reported as 262 kW",
			prev: energyReading{at: base, uj: 200_000_000_000, maxUJ: maxUJ},
			cur:  energyReading{at: base.Add(time.Second), uj: 5, maxUJ: maxUJ},
		},
		{
			name: "backwards with no declared range is unknowable",
			prev: energyReading{at: base, uj: 9_000_000},
			cur:  energyReading{at: base.Add(time.Second), uj: 1_000_000},
		},
		{
			name: "no baseline yet",
			cur:  energyReading{at: base, uj: 1_000_000, maxUJ: maxUJ},
		},
		{
			// The ring timestamps with wall clock deliberately (it must survive
			// a suspend), and wall clock can step backwards.
			name: "clock stepped backwards",
			prev: energyReading{at: base.Add(time.Second), uj: 1_000_000, maxUJ: maxUJ},
			cur:  energyReading{at: base, uj: 21_000_000, maxUJ: maxUJ},
		},
		{
			name: "same instant",
			prev: energyReading{at: base, uj: 1_000_000, maxUJ: maxUJ},
			cur:  energyReading{at: base, uj: 21_000_000, maxUJ: maxUJ},
		},
		{
			// Across a suspend the average says nothing about any moment in it,
			// and firmware may have reset the counter as well.
			name: "gap longer than maxEnergyGap",
			prev: energyReading{at: base, uj: 1_000_000, maxUJ: maxUJ},
			cur:  energyReading{at: base.Add(time.Hour), uj: 500_000_000, maxUJ: maxUJ},
		},
		{
			name: "an unreadable counter is not a reading",
			prev: energyReading{at: base, uj: 1_000_000, maxUJ: maxUJ},
			cur:  energyReading{at: base.Add(time.Second), uj: 0, maxUJ: maxUJ},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := packagePowerW(tc.prev, tc.cur)
			if ok != tc.wantK {
				t.Fatalf("ok = %v, want %v (got %v W)", ok, tc.wantK, got)
			}
			if ok && got != tc.want {
				t.Errorf("= %v W, want %v W", got, tc.want)
			}
			if !ok && got != 0 {
				t.Errorf("= %v W with ok=false; a refused conversion must report nothing, "+
					"and 0 W is a claim the package drew nothing", got)
			}
		})
	}
}

// TestRefusedConversionIsNotZeroWatts states the rule the table's !ok cases
// depend on, because it is the one a future caller is most likely to get wrong:
// zero is a measurement, and a running machine never draws it. The sampler must
// leave PackagePowerW unset rather than record the refusal as a reading.
func TestRefusedConversionIsNotZeroWatts(t *testing.T) {
	t.Parallel()

	// A first sample has no baseline, which is the commonest refusal.
	watts, ok := packagePowerW(energyReading{}, energyReading{
		at: time.Unix(1_700_000_000, 0), uj: 1_000_000, maxUJ: 262_143_328_850,
	})
	if ok {
		t.Fatalf("a first sample yielded %v W; there is nothing to difference it against", watts)
	}
}

// TestEnergyGapMatchesThePlotsGapThreshold ties the two constants together.
// A conversion that produced a figure across an interval the dashboard already
// draws as a break would put a line segment where the chart says there is no
// data.
func TestEnergyGapMatchesThePlotsGapThreshold(t *testing.T) {
	t.Parallel()
	if maxEnergyGap != telemetryplot.DefaultMaxGap {
		t.Errorf("maxEnergyGap = %v but telemetryplot.DefaultMaxGap = %v; "+
			"a power figure would span an interval the chart breaks the line across",
			maxEnergyGap, telemetryplot.DefaultMaxGap)
	}
}

// TestApplyLiveTelemetryCarriesEveryMeasuredQuantity is the regression guard for
// the gap this closed: Sample() reported temperature, both fans, the energy
// counter and battery flow, and get-state published the temperature and one fan.
// The dashboard charted four series while the readouts beside it showed two.
func TestApplyLiveTelemetryCarriesEveryMeasuredQuantity(t *testing.T) {
	t.Parallel()

	d := &Daemon{hw: &device.Device{}, telemetry: telemetryring.New(8)}
	now := time.Now()
	// The sampler's most recent figure, which is where a counter device's
	// package power has to come from.
	d.telemetry.Add(now, driver.Sample{PackagePowerW: 42.5})

	var st api.State
	d.applyLiveTelemetry(&st, driver.Sample{
		TempC:             61,
		RPM:               []int{2400, 2600},
		PackageEnergyUJ:   1_000_000,
		BatteryPowerW:     -18.5,
		BatteryPowerKnown: true,
	})

	if st.Temperature != 61 {
		t.Errorf("Temperature = %d, want 61", st.Temperature)
	}
	if len(st.RPM) != 2 || st.RPM[0] != 2400 || st.RPM[1] != 2600 {
		t.Errorf("RPM = %v, want [2400 2600]; both fans cool the same die and a "+
			"reader quoting one of them describes neither", st.RPM)
	}
	if st.FanRPM != 2400 {
		t.Errorf("FanRPM = %d, want 2400 — it is RPM[0] and every pre-2.0 client reads it", st.FanRPM)
	}
	if st.PackagePowerW != 42.5 {
		t.Errorf("PackagePowerW = %v, want the sampler's 42.5", st.PackagePowerW)
	}
	if st.BatteryPowerW == nil || *st.BatteryPowerW != -18.5 {
		t.Errorf("BatteryPowerW = %v, want -18.5 (charging)", st.BatteryPowerW)
	}
}

// TestLiveBatteryZeroIsAReading is the pointer's whole reason for existing, one
// layer down from telemetryplot's version of the same case: a full pack on mains
// moves no energy, and that must not read as "this machine has no battery".
func TestLiveBatteryZeroIsAReading(t *testing.T) {
	t.Parallel()

	d := &Daemon{hw: &device.Device{}, telemetry: telemetryring.New(8)}

	var known api.State
	d.applyLiveTelemetry(&known, driver.Sample{BatteryPowerW: 0, BatteryPowerKnown: true})
	if known.BatteryPowerW == nil {
		t.Error("a measured 0 W was dropped; zero is a reading here, not an absence")
	} else if *known.BatteryPowerW != 0 {
		t.Errorf("BatteryPowerW = %v, want 0", *known.BatteryPowerW)
	}

	var absent api.State
	d.applyLiveTelemetry(&absent, driver.Sample{})
	if absent.BatteryPowerW != nil {
		t.Errorf("BatteryPowerW = %v on a device reporting none, want nil", *absent.BatteryPowerW)
	}
}

// TestLivePackagePowerPrefersAnInstantaneousReading: a device whose hardware
// reports watts directly (OXP's pm-table) needs no history at all, and must not
// be served a stale figure from a ring it never filled.
func TestLivePackagePowerPrefersAnInstantaneousReading(t *testing.T) {
	t.Parallel()

	d := &Daemon{hw: &device.Device{}, telemetry: telemetryring.New(8)}
	d.telemetry.Add(time.Now(), driver.Sample{PackagePowerW: 9})

	var st api.State
	d.applyLiveTelemetry(&st, driver.Sample{PackagePowerW: 31})
	if st.PackagePowerW != 31 {
		t.Errorf("PackagePowerW = %v, want the sample's own 31", st.PackagePowerW)
	}
}

// TestLivePackagePowerIsAbsentWhenStale covers the two ways there is no
// trustworthy current figure. Serving either as "now" is worse than serving
// nothing: a number labelled current that describes a moment before a suspend
// is a wrong reading, where an absent one is an honest gap.
func TestLivePackagePowerIsAbsentWhenStale(t *testing.T) {
	t.Parallel()

	counter := driver.Sample{PackageEnergyUJ: 1_000_000}

	t.Run("nothing sampled yet", func(t *testing.T) {
		t.Parallel()
		d := &Daemon{hw: &device.Device{}, telemetry: telemetryring.New(8)}
		var st api.State
		d.applyLiveTelemetry(&st, counter)
		if st.PackagePowerW != 0 {
			t.Errorf("PackagePowerW = %v with an empty ring, want absent", st.PackagePowerW)
		}
	})

	t.Run("older than liveTelemetryMaxAge", func(t *testing.T) {
		t.Parallel()
		d := &Daemon{hw: &device.Device{}, telemetry: telemetryring.New(8)}
		d.telemetry.Add(time.Now().Add(-time.Hour), driver.Sample{PackagePowerW: 42.5})
		var st api.State
		d.applyLiveTelemetry(&st, counter)
		if st.PackagePowerW != 0 {
			t.Errorf("PackagePowerW = %v from an hour-old sample, want absent", st.PackagePowerW)
		}
	})
}

// TestFreshEnoughBound covers the staleness window itself.
//
// It does **not** cover the monotonic-versus-wall-clock hazard freshEnough's
// doc comment is mostly about, and no test can: the two readings diverge only
// across a real suspend or a clock step, and nothing in-process separates them
// — time.Now().Add(-10*time.Hour) moves both together. That was verified by
// deleting the safeguard and watching an earlier version of this test pass
// anyway. The protection there is structural (Unix seconds have no monotonic
// path), not this table, and saying so here is the point: a future reader must
// not take a green run as evidence the hazard is covered.
func TestFreshEnoughBound(t *testing.T) {
	t.Parallel()

	// Wall-clock-only times, which is the form freshEnough compares in.
	now := time.Unix(1_700_000_000, 0)

	cases := []struct {
		name string
		at   time.Time
		want bool
	}{
		{"the current tick", now, true},
		{"one tick ago", now.Add(-telemetrySampleInterval), true},
		{"exactly at the bound", now.Add(-liveTelemetryMaxAge), true},
		{"one second past the bound", now.Add(-liveTelemetryMaxAge - time.Second), false},
		{"from before a suspend", now.Add(-10 * time.Hour), false},
		// A clock step forward puts a sample in the future. That says nothing
		// about how old the reading is, so it is refused rather than guessed at.
		{"timestamped in the future", now.Add(time.Hour), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := freshEnough(now, tc.at, liveTelemetryMaxAge); got != tc.want {
				t.Errorf("freshEnough = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCPUUtilPct pins the jiffie-delta conversion: percentage of busy over
// total delta, no first-reading figure, no wrap arithmetic on a counter that
// went backwards, and a hard 100 ceiling.
func TestCPUUtilPct(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		prev, cur jiffieReading
		want      int
		ok        bool
	}{
		{"half busy", jiffieReading{busy: 100, total: 1000}, jiffieReading{busy: 150, total: 1100}, 50, true},
		{"idle", jiffieReading{busy: 100, total: 1000}, jiffieReading{busy: 100, total: 1100}, 0, true},
		{"first reading", jiffieReading{}, jiffieReading{busy: 100, total: 1000}, 0, false},
		{"no time passed", jiffieReading{busy: 100, total: 1000}, jiffieReading{busy: 100, total: 1000}, 0, false},
		{"total went backwards", jiffieReading{busy: 100, total: 1000}, jiffieReading{busy: 10, total: 100}, 0, false},
		{"busy went backwards", jiffieReading{busy: 100, total: 1000}, jiffieReading{busy: 50, total: 1100}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := cpuUtilPct(tc.prev, tc.cur)
			if got != tc.want || ok != tc.ok {
				t.Errorf("cpuUtilPct(%+v, %+v) = %d, %v; want %d, %v",
					tc.prev, tc.cur, got, ok, tc.want, tc.ok)
			}
		})
	}
}

// TestNetRateMBps covers the byte-counter conversion's decision table:
// packagePowerW's refusals (no baseline, bad or over-long interval) plus a
// counter that went backwards, which here means an interface left the sum
// rather than a wrap.
func TestNetRateMBps(t *testing.T) {
	t.Parallel()
	base := time.Unix(1_700_000_000, 0)
	at := base.Add

	cases := []struct {
		name           string
		prev, cur      netReading
		wantRx, wantTx float64
		ok             bool
	}{
		{
			name:   "one second of traffic",
			prev:   netReading{at: base, rx: 1_000_000, tx: 500_000},
			cur:    netReading{at: at(time.Second), rx: 43_300_000, tx: 1_700_000},
			wantRx: 42.3, wantTx: 1.2, ok: true,
		},
		{
			name: "an idle second is a real 0.0",
			prev: netReading{at: base, rx: 1000, tx: 1000},
			cur:  netReading{at: at(time.Second), rx: 1000, tx: 1000},
			ok:   true,
		},
		{
			name: "no previous reading",
			cur:  netReading{at: at(time.Second), rx: 1000, tx: 1000},
		},
		{
			name: "a backwards wall clock",
			prev: netReading{at: at(time.Second), rx: 1000, tx: 1000},
			cur:  netReading{at: base, rx: 2000, tx: 2000},
		},
		{
			name: "a gap beyond the ceiling",
			prev: netReading{at: base, rx: 1000, tx: 1000},
			cur:  netReading{at: at(time.Minute), rx: 2000, tx: 2000},
		},
		{
			name: "a counter that went backwards (an interface left the sum)",
			prev: netReading{at: base, rx: 9_000_000, tx: 9_000_000},
			cur:  netReading{at: at(time.Second), rx: 1000, tx: 1000},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rx, tx, ok := netRateMBps(tc.prev, tc.cur)
			if rx != tc.wantRx || tx != tc.wantTx || ok != tc.ok {
				t.Errorf("netRateMBps() = %v, %v, %v; want %v, %v, %v",
					rx, tx, ok, tc.wantRx, tc.wantTx, tc.ok)
			}
		})
	}
}

// TestAPITelemetrySampleBoxesFreshPointers guards the projection: Known flags
// become pointers, absent quantities stay nil, and the RPM slice is a copy —
// the live-edge caller hands a sample the driver still owns.
func TestAPITelemetrySampleBoxesFreshPointers(t *testing.T) {
	t.Parallel()
	rpm := []int{2400, 2600}
	s := driver.Sample{
		TempC: 52, RPM: rpm,
		GPUTempC: 46, GPUBusyPct: 0, GPUBusyKnown: true,
		GPUPowerW: 3.2, GPUPowerKnown: true,
		CPUUtilPct: 12, CPUUtilKnown: true,
		NPUPowerW: 0, NPUBusyPct: 0, NPUKnown: true,
		CPUClockMHz: 3200, MemUsedMB: 12000, MemTotalMB: 64000,
		BatteryLevelPct: 81, BatteryLevelKnown: true,
		NetRxMBps: 42.3, NetTxMBps: 0, NetRateKnown: true,
	}
	got := apiTelemetrySample(99, s)

	if got.BatteryLevelPct == nil || *got.BatteryLevelPct != 81 {
		t.Errorf("BatteryLevelPct = %v, want 81 — the battery chart's series", got.BatteryLevelPct)
	}
	if got.NetRxMBps == nil || *got.NetRxMBps != 42.3 {
		t.Errorf("NetRxMBps = %v, want 42.3", got.NetRxMBps)
	}
	if got.NetTxMBps == nil || *got.NetTxMBps != 0 {
		t.Error("a known 0.0 MB/s upload (an idle link) must survive as a pointer to 0")
	}

	if got.GPUUtilPct == nil || *got.GPUUtilPct != 0 {
		t.Error("a known 0% GPU utilisation must survive as a pointer to 0, not vanish")
	}
	if got.NPUPowerW == nil || *got.NPUPowerW != 0 {
		t.Error("a known 0 W NPU (runtime-suspended) must survive as a pointer to 0")
	}
	if got.BatteryPowerW != nil {
		t.Error("an unknown battery flow must stay nil")
	}
	if got.CPUUtilPct == nil || *got.CPUUtilPct != 12 {
		t.Errorf("CPUUtilPct = %v, want 12", got.CPUUtilPct)
	}
	got.RPM[0] = 1
	if rpm[0] != 2400 {
		t.Error("the wire sample aliases the driver's RPM slice")
	}
}

// TestSamplerStandsDownWhileTheECIsWedged drives sampleOnce rather than the tick
// alone, for the reason the suspending test beside it gives: the gate is worth
// nothing unless the watcher reads the latch into its observation.
func TestSamplerStandsDownWhileTheECIsWedged(t *testing.T) {
	d := &Daemon{hw: &device.Device{Telemetry: stubTelemetry{temp: 50}}, telemetry: telemetryring.New(10)}

	d.setECWedged(true)
	d.sampleOnce()
	if got := d.history().Len(); got != 0 {
		t.Fatalf("sampled %d times with the EC wedged, want 0", got)
	}

	d.setECWedged(false)
	d.sampleOnce()
	if got := d.history().Len(); got != 1 {
		t.Errorf("after the EC answered the ring holds %d samples, want 1", got)
	}
}

// stubTelemetry and stubFans are the two drivers a sample is assembled from,
// with no hardware behind them.
type stubTelemetry struct{ temp int }

func (stubTelemetry) Info() driver.TelemetryInfo { return driver.TelemetryInfo{} }
func (s stubTelemetry) Sample() (driver.Sample, error) {
	return driver.Sample{TempC: s.temp}, nil
}

type stubFans struct {
	rpm []int
	err error
}

func (stubFans) Shape() driver.FanShape                  { return driver.FanShape{} }
func (f stubFans) ReadRPM() ([]int, error)               { return f.rpm, f.err }
func (stubFans) ReadMode() (driver.FanMode, error)       { return driver.FanModeAuto, nil }
func (stubFans) ApplyCurve([]api.FanCurvePoint) error    { return nil }
func (stubFans) Release() error                          { return nil }
func (stubFans) LiveCurve() ([]api.FanCurvePoint, error) { return nil, nil }

// TestSampleTakesRPMFromTheFanController pins where fan speed comes from now
// that the telemetry driver no longer reads it: the daemon merges the fan
// controller's reading into every sample, for the history ring and for
// get-state alike. A failed fan read costs only the RPM, never the sample.
func TestSampleTakesRPMFromTheFanController(t *testing.T) {
	d := &Daemon{
		hw:        &device.Device{Telemetry: stubTelemetry{temp: 61}, Fans: stubFans{rpm: []int{2400, 2600}}},
		telemetry: telemetryring.New(4),
	}
	d.sampleOnce()
	e, ok := d.history().Latest()
	if !ok {
		t.Fatal("sampleOnce recorded nothing")
	}
	if e.Sample.TempC != 61 || !slices.Equal(e.Sample.RPM, []int{2400, 2600}) {
		t.Errorf("recorded sample = temp %d rpm %v, want 61 and the fan controller's [2400 2600]",
			e.Sample.TempC, e.Sample.RPM)
	}

	d.hw.Fans = stubFans{err: errors.New("hwmon gone")}
	s, err := d.liveSample()
	if err != nil {
		t.Fatalf("a failed fan read failed the sample: %v", err)
	}
	if s.TempC != 61 || s.RPM != nil {
		t.Errorf("with the fan read failing: temp %d rpm %v, want 61 and no RPM", s.TempC, s.RPM)
	}

	d.hw.Fans = nil
	if s, err := d.liveSample(); err != nil || s.RPM != nil {
		t.Errorf("with no fan controller: rpm %v err %v, want none and no error", s.RPM, err)
	}
}
