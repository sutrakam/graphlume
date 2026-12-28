//go:build darwin

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/sutrakam/graphlume/internal/safefile"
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
		if err := os.MkdirAll(d, 0o750); err != nil {
			return err
		}
	}
	if err := safefile.WriteAtomic(plist, []byte(servicePlist(exe, logPath)), 0o644); err != nil {
		return err
	}
	// A reinstall replaces a loaded agent: bootout first, ignoring "not loaded".
	_, _ = runServiceTool("launchctl", "bootout", launchTarget()+"/"+serviceLabel)
	if b, err := runServiceTool("launchctl", "bootstrap", launchTarget(), plist); err != nil {
		return fmt.Errorf("launchctl bootstrap: %w: %s", err, b)
	}
	_, _ = fmt.Fprintf(out, "Installed %s; 'watch --all' now runs at login (log: %s).\n", plist, logPath)
	return nil
}

// serviceInstalled is the login service's definition file, "" when there is
// none.
func serviceInstalled() string {
	plist, _, err := servicePaths()
	if err != nil {
		return ""
	}
	if _, err := os.Lstat(plist); err != nil {
		return ""
	}
	return plist
}

func serviceUninstall(out io.Writer) error {
	plist, _, err := servicePaths()
	if err != nil {
		return err
	}
	// A failed bootout is usually "not loaded". One that is still loaded would
	// go on restarting 'watch --all', so it is not reported as removed.
	if b, err := runServiceTool("launchctl", "bootout", launchTarget()+"/"+serviceLabel); err != nil {
		if _, perr := runServiceTool("launchctl", "print", launchTarget()+"/"+serviceLabel); perr == nil {
			return fmt.Errorf("launchctl bootout: %w: %s", err, b)
		}
	}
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
	if _, err := runServiceTool("launchctl", "print", launchTarget()+"/"+serviceLabel); err != nil {
		_, _ = fmt.Fprintf(out, "Installed (%s) but not loaded. Run 'graphlume service install' again.\n", plist)
		return nil //nolint:nilerr // a failed print is the "not loaded" status, not a failure
	}
	_, _ = fmt.Fprintf(out, "Installed and loaded (%s).\n", plist)
	return nil
}
