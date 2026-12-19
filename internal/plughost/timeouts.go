package plughost

// timeouts.go — how long the daemon waits for each op. A plugin that misses
// a deadline is stopped and restarted, so a sequence the daemon runs under
// hwMu pays for at most one: every later call fails at once while the
// instance is down.

import (
	"time"

	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
)

// Deadlines by kind of op.
const (
	helloTimeout     = 5 * time.Second
	readTimeout      = time.Second
	sampleTimeout    = 750 * time.Millisecond // under the 1 Hz sampler's period
	lightingTimeout  = time.Second            // runs under d.mu
	writeTimeout     = 3 * time.Second
	releaseTimeout   = 2 * time.Second // the pre-sleep path waits on it
	shutdownGrace    = 2 * time.Second // after shutdown and EOF, before SIGTERM
	terminateGrace   = time.Second     // after SIGTERM, before SIGKILL
	defaultOpTimeout = readTimeout
)

// opTimeout is the deadline for op.
func opTimeout(op string) time.Duration {
	switch op {
	case apiplugin.OpHello:
		return helloTimeout
	case apiplugin.OpTelemetrySample:
		return sampleTimeout
	case apiplugin.OpFansRelease:
		return releaseTimeout
	case apiplugin.OpLightingApply, apiplugin.OpLightingOff, apiplugin.OpLightingBrightness,
		apiplugin.OpLightingPresent, apiplugin.OpLightingReopen:
		return lightingTimeout
	case apiplugin.OpFansApply, apiplugin.OpPowerApply, apiplugin.OpProfilesSet,
		apiplugin.OpTogglesSet, apiplugin.OpTogglesRelease, apiplugin.OpBatterySetLimit, apiplugin.OpRumbleSet:
		return writeTimeout
	}
	return defaultOpTimeout
}
