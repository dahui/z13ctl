package linux

// cpu.go — CPU-side telemetry from procfs and cpufreq: the cumulative jiffie
// counters utilisation is derived from, the average core clock, and system
// memory usage.
//
// The jiffie counters cross the driver boundary as counters, never as a
// percentage: utilisation is a delta between two readings, which needs the
// previous one, and a driver holds no state — the same rule the RAPL energy
// counter established (see driver.Sample). The daemon's sampler does the
// division.

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ReadCPUJiffies returns the aggregate busy and total jiffie counters from
// /proc/stat's "cpu" line. Both are cumulative since boot.
func ReadCPUJiffies() (busy, total uint64, err error) {
	data, err := os.ReadFile(procStatPath)
	if err != nil {
		return 0, 0, err
	}
	line, _, _ := strings.Cut(string(data), "\n")
	return parseCPUStatLine(line)
}

// parseCPUStatLine parses the aggregate line:
//
//	cpu  user nice system idle iowait irq softirq steal guest guest_nice
//
// idle+iowait count as idle; everything else is busy.
func parseCPUStatLine(line string) (busy, total uint64, err error) {
	fields := strings.Fields(line)
	// idle and iowait are the 4th and 5th value columns; anything shorter is
	// not the aggregate line this parses.
	if len(fields) < 6 || fields[0] != "cpu" {
		return 0, 0, fmt.Errorf("malformed /proc/stat aggregate line")
	}
	var jiffies []uint64
	for _, s := range fields[1:] {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("parsing jiffie %q: %w", s, err)
		}
		jiffies = append(jiffies, v)
	}
	idle := jiffies[3] + jiffies[4]
	for _, v := range jiffies {
		total += v
	}
	return total - idle, total, nil
}

// ReadCPUClockMHz returns the average scaling_cur_freq across all cores, in
// MHz. Cores without a readable cpufreq node are skipped; none readable is an
// error.
func ReadCPUClockMHz() (int, error) {
	entries, err := os.ReadDir(sysCPUDir)
	if err != nil {
		return 0, err
	}
	var sum, count uint64
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "cpu") {
			continue
		}
		// cpufreq, cpuidle and friends share the prefix; a core is cpuN.
		if _, err := strconv.Atoi(strings.TrimPrefix(name, "cpu")); err != nil {
			continue
		}
		khz, err := readIntFile(sysCPUDir + "/" + name + "/cpufreq/scaling_cur_freq")
		if err != nil {
			continue
		}
		sum += uint64(khz) / 1000
		count++
	}
	if count == 0 {
		return 0, fmt.Errorf("no readable cpufreq nodes")
	}
	return int(sum / count), nil
}

// ReadCPUMaxClockMHz returns the highest cpuinfo_max_freq across cores, in
// MHz — the boost ceiling, a static attribute the kernel reports per policy.
func ReadCPUMaxClockMHz() (int, error) {
	entries, err := os.ReadDir(sysCPUDir)
	if err != nil {
		return 0, err
	}
	best := 0
	for _, e := range entries {
		name := e.Name()
		if _, err := strconv.Atoi(strings.TrimPrefix(name, "cpu")); err != nil || !strings.HasPrefix(name, "cpu") {
			continue
		}
		if khz, err := readIntFile(sysCPUDir + "/" + name + "/cpufreq/cpuinfo_max_freq"); err == nil && khz/1000 > best {
			best = khz / 1000
		}
	}
	if best == 0 {
		return 0, fmt.Errorf("no readable cpuinfo_max_freq")
	}
	return best, nil
}

// ReadMemoryMB returns system memory usage in MB, used = MemTotal −
// MemAvailable — the kernel's own estimate of what is genuinely in use, the
// figure free(1) prints as "used".
func ReadMemoryMB() (used, total int, err error) {
	data, err := os.ReadFile(memInfoPath)
	if err != nil {
		return 0, 0, err
	}
	return parseMemInfoMB(string(data))
}

func parseMemInfoMB(data string) (used, total int, err error) {
	var memTotalKB, memAvailKB int
	for _, line := range strings.Split(data, "\n") {
		switch {
		case strings.HasPrefix(line, "MemTotal:"):
			memTotalKB = firstInt(line)
		case strings.HasPrefix(line, "MemAvailable:"):
			memAvailKB = firstInt(line)
		}
		if memTotalKB > 0 && memAvailKB > 0 {
			break
		}
	}
	if memTotalKB <= 0 || memAvailKB <= 0 {
		return 0, 0, fmt.Errorf("meminfo missing MemTotal/MemAvailable")
	}
	return (memTotalKB - memAvailKB) / 1024, memTotalKB / 1024, nil
}

// firstInt returns the first integer in a meminfo-style "Key:  12345 kB" line.
func firstInt(line string) int {
	for _, f := range strings.Fields(line) {
		if v, err := strconv.Atoi(f); err == nil {
			return v
		}
	}
	return 0
}

// CPUBoostAvailable reports whether this kernel exposes the cpufreq boost
// switch at all. A stat, not a read: it is asked to decide whether to declare
// the capability, and a driver that cannot answer must not be the reason a
// control is hidden.
func CPUBoostAvailable() bool {
	_, err := os.Stat(sysCPUBoostPath)
	return err == nil
}

// ReadCPUBoost reports whether opportunistic boost clocks are enabled.
//
// Where amd-pstate gives each policy its own boost file those are the
// answer: power-profiles-daemon writes them on every profile change (0 on
// power-saver, 1 otherwise, measured with PPD 0.30), so the global switch no
// longer says what the cores do. Policies that disagree are an error, which
// the caller renders as unknown. Without per-policy files the global switch
// is the whole answer. Anything but 0 or 1 is an error rather than a guess.
func ReadCPUBoost() (bool, error) {
	files := boostPolicyFiles()
	if len(files) == 0 {
		v, err := readIntFile(sysCPUBoostPath)
		if err != nil {
			return false, err
		}
		return v != 0, nil
	}
	on, off := 0, 0
	for _, f := range files {
		v, err := readIntFile(f)
		if err != nil {
			return false, err
		}
		if v != 0 {
			on++
		} else {
			off++
		}
	}
	if on > 0 && off > 0 {
		return false, fmt.Errorf("cpu boost is on for %d policies and off for %d", on, off)
	}
	return on > 0, nil
}

// boostPolicyFiles lists the per-policy boost files, none where the scaling
// driver has only the global switch.
func boostPolicyFiles() []string {
	files, _ := filepath.Glob(filepath.Dir(sysCPUBoostPath) + "/policy*/boost")
	return files
}

// setCPUBoost enables or disables boost clocks.
//
// Per policy where the files exist, never through the global switch: with
// the global switch at 0 the kernel rejects every per-policy write, and
// power-profiles-daemon's amd-pstate driver writes per-policy boost on every
// profile change, so a global 0 makes it refuse every profile from then on
// (measured on the Z13 with PPD 0.30: "Failed to activate CPU driver
// 'amd_pstate': Error writing policy11/boost: Invalid argument", the
// profile left unchanged). A global 0 an earlier voltaire left behind is
// set back to 1 first. Until setup has granted the per-policy files (they
// are root's, 0644) the global switch is used as before.
//
// It reads the value back, because a silently-ignored write is the failure
// mode this project has been bitten by before (SetBothFanCurves verifies for
// exactly that reason): the amd-pstate driver refuses the write in some modes,
// and the write itself succeeds either way. A caller that is told "on" must be
// able to believe it.
func setCPUBoost(on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	if files := boostPolicyFiles(); len(files) > 0 && policyBoostWritable(files) {
		if global, err := readIntFile(sysCPUBoostPath); err == nil && global == 0 {
			if err := os.WriteFile(sysCPUBoostPath, []byte("1"), 0o644); err != nil {
				return fmt.Errorf("write cpu boost (global, so the policies accept a write): %w", err)
			}
		}
		if err := writePolicies(files, v); err != nil {
			return err
		}
	} else if err := os.WriteFile(sysCPUBoostPath, []byte(v), 0o644); err != nil {
		return fmt.Errorf("write cpu boost: %w", err)
	}
	got, err := ReadCPUBoost()
	if err != nil {
		// The write landed and the readback did not. Reporting failure here
		// would be worse than saying nothing: the setting is probably applied,
		// and the caller's fallback is to show it as unknown anyway.
		return nil
	}
	if got != on {
		return fmt.Errorf("cpu boost did not take: asked %v, reads %v "+
			"(the scaling driver may not support toggling it in this mode)", on, got)
	}
	return nil
}

// PlanCPUBoost describes, without writing anything, the writes setCPUBoost
// would make for on: the same branches in the same order, for --dry-run.
func PlanCPUBoost(on bool) []string {
	v := "0"
	if on {
		v = "1"
	}
	files := boostPolicyFiles()
	if len(files) == 0 || !policyBoostWritable(files) {
		why := "this machine has no per-policy boost files"
		if len(files) > 0 {
			why = "the per-policy files are not writable yet (sudo voltaire setup grants them)"
		}
		return []string{fmt.Sprintf("write %s to %s (%s)", v, sysCPUBoostPath, why)}
	}
	var plan []string
	if global, err := readIntFile(sysCPUBoostPath); err == nil && global == 0 {
		plan = append(plan, "write 1 to "+sysCPUBoostPath+" first (at 0 the kernel refuses every per-policy write)")
	}
	return append(plan, fmt.Sprintf("write %s to %s/policy*/boost (%d policies)", v, filepath.Dir(sysCPUBoostPath), len(files)))
}

// policyBoostWritable reports whether this process may write the per-policy
// boost files (setup grants them; an older grant covered only the global
// switch).
func policyBoostWritable(files []string) bool {
	f, err := os.OpenFile(files[0], os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// writePolicies writes v to every file, putting the ones already written
// back if one fails, so the policies never end up disagreeing.
func writePolicies(files []string, v string) error {
	prev := make([][]byte, len(files))
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("read %s: %w", f, err)
		}
		prev[i] = b
	}
	for i, f := range files {
		if err := os.WriteFile(f, []byte(v), 0o644); err != nil {
			for k := range i {
				_ = os.WriteFile(files[k], prev[k], 0o644)
			}
			return fmt.Errorf("write cpu boost (%s): %w", f, err)
		}
	}
	return nil
}

// CPUBoostPath is the cpufreq boost switch's path, for dry-run output and for
// setup's permission grant. Exported rather than duplicated at the call sites
// so there is one string: a grant that names a different path from the one the
// driver writes is a permission that silently does nothing.
func CPUBoostPath() string { return sysCPUBoostPath }

// CPUBoostPolicyGlob is the per-policy boost files, relative to
// CPUBoostPath's directory, for setup's grant.
const CPUBoostPolicyGlob = "policy*/boost"
