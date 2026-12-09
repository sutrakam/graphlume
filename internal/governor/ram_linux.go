//go:build linux

package governor

import "syscall"

// physicalRAM is the machine's total memory, from sysinfo(2); 0 if unknown.
func physicalRAM() uint64 {
	var si syscall.Sysinfo_t
	if err := syscall.Sysinfo(&si); err != nil {
		return 0
	}
	return uint64(si.Totalram) * uint64(si.Unit) //nolint:unconvert // field widths differ between architectures
}

// cgroupRoot is where the cgroup files are read from: the real file system.
const cgroupRoot = "/"
