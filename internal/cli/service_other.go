//go:build !darwin && !linux && !windows

package cli

import (
	"errors"
	"io"
)

var errServiceUnsupported = errors.New("graphlume service supports macOS, Linux and Windows; run 'graphlume watch --all' under your own supervisor")

func serviceInstall(string, io.Writer) error { return errServiceUnsupported }
func serviceUninstall(io.Writer) error       { return errServiceUnsupported }
func serviceInstalled() string               { return "" }
func serviceStatus(io.Writer) error          { return errServiceUnsupported }
