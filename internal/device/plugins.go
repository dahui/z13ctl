package device

// plugins.go — the seam through which a device file's "plugin:<id>" methods
// reach a plugin. This package starts no process: the daemon's plugin host
// implements PluginProvider, and every other caller passes nil.

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

// PluginMethodPrefix starts a capability block's method when a plugin serves
// it: method = "plugin:<id>".
const PluginMethodPrefix = "plugin:"

// pluginIDRe is a plugin id: a directory name, a method suffix and a
// feature id prefix, so no dot, slash or upper case. internal/plugin's
// manifests are held to it.
var pluginIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ValidPluginID reports whether id is a well-formed plugin id.
func ValidPluginID(id string) bool { return pluginIDRe.MatchString(id) }

// PluginOf returns the plugin a method names ("plugin:<id>"), and whether it
// names one.
func PluginOf(method string) (id string, ok bool) {
	return strings.CutPrefix(method, PluginMethodPrefix)
}

// PluginProvider builds the drivers for the capability blocks a device file
// gives to a plugin, one method per class a plugin may serve (every class but
// undervolt and CPU boost). id is the plugin's id, the method less its
// prefix. A plugin that is not running answers *UnavailableError, so the
// capability is absent with a reason rather than the device failing.
//
// Only the daemon has one. The CLI's in-process assembly and setup pass nil,
// so they never start a plugin, and every plugin-backed capability is
// unavailable there with PluginReason.
type PluginProvider interface {
	Fans(id string, c FansConfig) (driver.FanController, error)
	Power(id string, c PowerConfig) (driver.PowerLimiter, error)
	Profiles(id string, c ProfilesConfig) (driver.ProfileController, error)
	Lighting(id string, c LightingConfig) (driver.Lighting, error)
	Toggles(id string, c TogglesConfig) (driver.Toggles, error)
	Battery(id string, c BatteryConfig) (driver.Battery, error)
	Rumble(id string, c RumbleConfig) (driver.Rumble, error)
	Telemetry(id string, c TelemetryConfig) (driver.Telemetry, error)
	Buttons(id string, c ButtonConfig) (driver.Buttons, error)
	// Features is a feature plugin's toggles ([toggles] plugins), served
	// beside the core toggles with ids "<id>.<name>".
	Features(id string) (driver.Toggles, error)
}

// PluginReason is why a plugin-backed capability is unavailable where no
// plugin can run: everywhere but the daemon.
func PluginReason(id string) string {
	return fmt.Sprintf("the %s plugin provides this, and only the voltaire daemon runs plugins; start the daemon", id)
}

// served adapts one PluginProvider method to build's viaPlugin. With no
// provider every call answers PluginReason as an *UnavailableError.
func served[C, T any](p PluginProvider, m func(PluginProvider, string, C) (T, error)) func(string, C) (T, error) {
	return func(id string, c C) (T, error) {
		if p == nil {
			var zero T
			return zero, &UnavailableError{Reason: PluginReason(id)}
		}
		return m(p, id, c)
	}
}
