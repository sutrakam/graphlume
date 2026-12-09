//go:build windows

package governor

// LowerPriority does nothing on Windows: the process keeps the priority it
// was started with.
func LowerPriority() {}
