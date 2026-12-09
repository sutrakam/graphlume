//go:build !linux && !darwin && !windows

package governor

// physicalRAM is unknown on this system: 0, which leaves the budget unbounded.
func physicalRAM() uint64 { return 0 }

// cgroupRoot is empty: no cgroups are read here.
const cgroupRoot = ""
