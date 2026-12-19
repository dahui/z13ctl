package intel

// paths.go — every sysfs root this package touches, as a var so tests can
// point it at a fake tree.

// PstateDir is the intel_pstate driver's global attributes. Exported for
// voltaire setup, which grants NoTurboAttr there.
const PstateDir = "/sys/devices/system/cpu/intel_pstate"

// NoTurboAttr is the turbo switch: 1 when turbo is off.
const NoTurboAttr = "no_turbo"

// sysPstateDir is PstateDir as a var, so tests point it at a fake tree.
var sysPstateDir = PstateDir
