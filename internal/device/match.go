package device

// match.go — machine identity (DMI and the CPU's vendor) and matching. Paths
// are vars so tests can point them at a fake tree, the same seam
// internal/cli's paths.go provides.

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"
)

// Identity paths. Vars, not consts, purely so tests can redirect them.
var (
	dmiVendorPath  = "/sys/class/dmi/id/sys_vendor"
	dmiProductPath = "/sys/class/dmi/id/product_name"
	cpuInfoPath    = "/proc/cpuinfo"
)

// identity is what matching reads about this machine.
type identity struct {
	vendor, product string // DMI, whitespace-trimmed
	cpuVendor       string // cpuinfo vendor_id; "" where it cannot be read
}

func (id identity) String() string {
	return fmt.Sprintf("vendor %q, product %q, CPU %q", id.vendor, id.product, id.cpuVendor)
}

// readIdentity reads this machine's DMI identity and CPU vendor. A DMI read
// error is returned; an unreadable cpuinfo leaves the CPU vendor empty, which
// no fallback file matches.
func readIdentity() (identity, error) {
	v, p, err := readDMI()
	if err != nil {
		return identity{}, err
	}
	return identity{vendor: v, product: p, cpuVendor: readCPUVendor()}, nil
}

// readDMI returns the machine's vendor and product identity, whitespace-
// trimmed (the kernel serves them newline-terminated).
func readDMI() (vendor, product string, err error) {
	v, err := os.ReadFile(dmiVendorPath)
	if err != nil {
		return "", "", err
	}
	p, err := os.ReadFile(dmiProductPath)
	if err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(v)), strings.TrimSpace(string(p)), nil
}

// readCPUVendor returns the first CPU's vendor_id ("AuthenticAMD",
// "GenuineIntel"), or "" when cpuinfo cannot be read or names none.
func readCPUVendor() string {
	data, err := os.ReadFile(cpuInfoPath)
	if err != nil {
		return ""
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if ok && strings.TrimSpace(key) == "vendor_id" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

// matches reports whether any of the config's patterns claims this machine:
// a DMI pattern in an ordinary file, the CPU vendor in a fallback file.
func (c Config) matches(id identity) bool {
	for _, m := range c.Device.Match {
		if c.Device.Fallback {
			if m.CPUVendor != "" && m.CPUVendor == id.cpuVendor {
				return true
			}
			continue
		}
		if m.Vendor != id.vendor {
			continue
		}
		if m.Product != "" && m.Product == id.product {
			return true
		}
		if m.ProductPrefix != "" && strings.HasPrefix(id.product, m.ProductPrefix) {
			return true
		}
	}
	return false
}
