//go:build linux

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sutrakam/graphlume/internal/safefile"
)

const serviceUnitName = "graphlume-watch.service"

func serviceUnitPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "systemd", "user", serviceUnitName), nil
}

func systemctlUser(args ...string) ([]byte, error) {
	return runServiceTool("systemctl", append([]string{"--user"}, args...)...)
}

func serviceInstall(exe string, out io.Writer) error {
	unit, err := serviceUnitPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(unit), 0o750); err != nil {
		return err
	}
	if err := safefile.WriteAtomic(unit, []byte(systemdUnit(exe)), 0o644); err != nil {
		return err
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", serviceUnitName}} {
		if b, err := systemctlUser(args...); err != nil {
			return fmt.Errorf("systemctl --user %s: %w: %s", args[0], err, b)
		}
	}
	_, _ = fmt.Fprintf(out, "Installed %s; 'watch --all' now runs at login.\n", unit)
	return nil
}

// serviceInstalled is the login service's unit file, "" when there is none.
func serviceInstalled() string {
	unit, err := serviceUnitPath()
	if err != nil {
		return ""
	}
	if _, err := os.Lstat(unit); err != nil {
		return ""
	}
	return unit
}

func serviceUninstall(out io.Writer) error {
	unit, err := serviceUnitPath()
	if err != nil {
		return err
	}
	// A failed disable is usually "not loaded". One that still runs is not
	// reported as removed.
	if b, err := systemctlUser("disable", "--now", serviceUnitName); err != nil {
		if a, _ := systemctlUser("is-active", serviceUnitName); string(a) == "active\n" {
			return fmt.Errorf("systemctl --user disable: %w: %s", err, b)
		}
	}
	if err := os.Remove(unit); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, _ = systemctlUser("daemon-reload")
	_, _ = fmt.Fprintln(out, "Removed the GraphLume login service.")
	return nil
}

func serviceStatus(out io.Writer) error {
	unit, err := serviceUnitPath()
	if err != nil {
		return err
	}
	if _, err := os.Stat(unit); err != nil {
		_, _ = fmt.Fprintln(out, "Not installed. Run 'graphlume service install'.")
		return nil //nolint:nilerr // no unit file is the "not installed" status, not a failure
	}
	if b, _ := systemctlUser("is-active", serviceUnitName); string(b) == "active\n" {
		_, _ = fmt.Fprintf(out, "Installed and running (%s).\n", unit)
		return nil
	}
	_, _ = fmt.Fprintf(out, "Installed (%s) but not running. Run 'graphlume service install' again.\n", unit)
	return nil
}
