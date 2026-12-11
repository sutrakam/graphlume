//go:build darwin

package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/safefile"
)

func servicePaths() (plist, logPath string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist"),
		filepath.Join(home, ".graphlume", "service.log"), nil
}

func launchTarget() string { return "gui/" + strconv.Itoa(os.Getuid()) }

func serviceInstall(exe string, out io.Writer) error {
	plist, logPath, err := servicePaths()
	if err != nil {
		return err
	}
	for _, d := range []string{filepath.Dir(plist), filepath.Dir(logPath)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := safefile.WriteAtomic(plist, []byte(servicePlist(exe, logPath)), 0o644); err != nil {
		return err
	}
	// A reinstall replaces a loaded agent: bootout first, ignoring "not loaded".
	_ = exec.Command("launchctl", "bootout", launchTarget()+"/"+serviceLabel).Run()
	if b, err := exec.Command("launchctl", "bootstrap", launchTarget(), plist).CombinedOutput(); err != nil {
		return fmt.Errorf("launchctl bootstrap: %w: %s", err, b)
	}
	_, _ = fmt.Fprintf(out, "Installed %s; 'watch --all' now runs at login (log: %s).\n", plist, logPath)
	return nil
}

func serviceUninstall(out io.Writer) error {
	plist, _, err := servicePaths()
	if err != nil {
		return err
	}
	_ = exec.Command("launchctl", "bootout", launchTarget()+"/"+serviceLabel).Run()
	if err := os.Remove(plist); err != nil && !os.IsNotExist(err) {
		return err
	}
	_, _ = fmt.Fprintln(out, "Removed the GraphLume login service.")
	return nil
}

func serviceStatus(out io.Writer) error {
	plist, _, err := servicePaths()
	if err != nil {
		return err
	}
	if _, err := os.Stat(plist); err != nil {
		_, _ = fmt.Fprintln(out, "Not installed. Run 'graphlume service install'.")
		return nil //nolint:nilerr // no plist is the "not installed" status, not a failure
	}
	if err := exec.Command("launchctl", "print", launchTarget()+"/"+serviceLabel).Run(); err != nil {
		_, _ = fmt.Fprintf(out, "Installed (%s) but not loaded. Run 'graphlume service install' again.\n", plist)
		return nil //nolint:nilerr // a failed print is the "not loaded" status, not a failure
	}
	_, _ = fmt.Fprintf(out, "Installed and loaded (%s).\n", plist)
	return nil
}
