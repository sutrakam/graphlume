//go:build !darwin && !linux && !windows

package power

func readSystem() Status { return Status{Percent: -1} }
