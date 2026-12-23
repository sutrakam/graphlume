//go:build darwin

package governor

import "golang.org/x/sys/unix"

// physicalRAM is the machine's total memory, from the hw.memsize sysctl; 0 if
// unknown.
func physicalRAM() uint64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return n
}

// cgroupRoot is empty: macOS has no cgroups.
const cgroupRoot = ""
