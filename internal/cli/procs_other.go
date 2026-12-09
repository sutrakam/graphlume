//go:build !windows

package cli

func platformProcessSnapshot() ([]procEntry, error) { return nil, errNoProcessSnapshot }
