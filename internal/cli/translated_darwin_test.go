package cli

import "syscall"

// runningTranslated reports whether this process runs translated from
// another architecture (Rosetta).
func runningTranslated() bool {
	v, err := syscall.SysctlUint32("sysctl.proc_translated")
	return err == nil && v == 1
}
