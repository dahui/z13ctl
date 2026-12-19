package plughost

// convert.go — the protocol's mirrors into the driver contract's types.
// mirror_test.go fails when a driver type gains a field these do not carry.

import (
	apiplugin "github.com/voltaire-app/voltaire/api/v2/plugin"
	"github.com/voltaire-app/voltaire/v2/internal/driver"
)

func lightingCaps(c apiplugin.LightingCaps) driver.LightingCaps {
	out := driver.LightingCaps{
		Speeds: c.Speeds, BrightnessMax: c.BrightnessMax, BrightnessNames: c.BrightnessNames,
	}
	for _, z := range c.Zones {
		out.Zones = append(out.Zones, driver.LightingZone{Name: z.Name, Label: z.Label})
	}
	for _, m := range c.Modes {
		out.Modes = append(out.Modes, driver.LightingMode{
			Name: m.Name, Label: m.Label, Color: m.Color, Color2: m.Color2, Speed: m.Speed,
		})
	}
	return out
}

func batteryStatus(s apiplugin.BatteryStatus) driver.BatteryStatus {
	return driver.BatteryStatus{
		Capacity: s.Capacity, HealthPercent: s.HealthPercent, OnAC: s.OnAC, ACKnown: s.ACKnown,
		PowerNowW: s.PowerNowW, Charger: driver.Charger(s.Charger), State: driver.BatteryState(s.State),
		EnergyWh: s.EnergyWh, EnergyFullWh: s.EnergyFullWh,
	}
}

func sample(s apiplugin.Sample) driver.Sample {
	return driver.Sample{
		TempC: s.TempC, RPM: s.RPM,
		PackagePowerW: s.PackagePowerW, PackageEnergyUJ: s.PackageEnergyUJ, PackageEnergyMaxUJ: s.PackageEnergyMaxUJ,
		BatteryPowerW: s.BatteryPowerW, BatteryPowerKnown: s.BatteryPowerKnown,
		BatteryLevelPct: s.BatteryLevelPct, BatteryLevelKnown: s.BatteryLevelKnown,
		GPUTempC: s.GPUTempC, GPUClockMHz: s.GPUClockMHz, MemClockMHz: s.MemClockMHz,
		GPUBusyPct: s.GPUBusyPct, GPUBusyKnown: s.GPUBusyKnown, GPUPowerW: s.GPUPowerW, GPUPowerKnown: s.GPUPowerKnown,
		VRAMUsedMB: s.VRAMUsedMB, VRAMTotalMB: s.VRAMTotalMB,
		CPUBusyJiffies: s.CPUBusyJiffies, CPUTotalJiffies: s.CPUTotalJiffies,
		CPUUtilPct: s.CPUUtilPct, CPUUtilKnown: s.CPUUtilKnown, CPUClockMHz: s.CPUClockMHz,
		MemUsedMB: s.MemUsedMB, MemTotalMB: s.MemTotalMB,
		NetRxBytes: s.NetRxBytes, NetTxBytes: s.NetTxBytes, NetRxMBps: s.NetRxMBps, NetTxMBps: s.NetTxMBps,
		NetRateKnown: s.NetRateKnown,
		NPUPowerW:    s.NPUPowerW, NPUBusyPct: s.NPUBusyPct, NPUKnown: s.NPUKnown, NPUClockMHz: s.NPUClockMHz,
	}
}

// declaredOnly zeroes what s carries from a source info does not declare:
// declared means read, so a client never charts a number the device file's
// description says is not there.
func declaredOnly(s driver.Sample, info driver.TelemetryInfo) driver.Sample {
	if info.PowerDraw == "" {
		s.PackagePowerW, s.PackageEnergyUJ, s.PackageEnergyMaxUJ = 0, 0, 0
	}
	if info.GPU == "" {
		s.GPUTempC, s.GPUClockMHz, s.MemClockMHz = 0, 0, 0
		s.GPUBusyPct, s.GPUBusyKnown, s.GPUPowerW, s.GPUPowerKnown = 0, false, 0, false
		s.VRAMUsedMB, s.VRAMTotalMB = 0, 0
	}
	if info.CPUStats == "" {
		s.CPUBusyJiffies, s.CPUTotalJiffies, s.CPUUtilPct, s.CPUUtilKnown = 0, 0, 0, false
		s.CPUClockMHz, s.MemUsedMB, s.MemTotalMB = 0, 0, 0
	}
	if info.NPU == "" {
		s.NPUPowerW, s.NPUBusyPct, s.NPUKnown, s.NPUClockMHz = 0, 0, false, 0
	}
	if info.Net == "" {
		s.NetRxBytes, s.NetTxBytes, s.NetRxMBps, s.NetTxMBps, s.NetRateKnown = 0, 0, 0, 0, false
	}
	if info.Fans == "" {
		s.RPM = nil
	}
	return s
}
