//go:build windows

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func serviceInstall(exe string, out io.Writer) error {
	dir, err := os.MkdirTemp("", "graphlume-task-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	def := filepath.Join(dir, "task.xml")
	if err := os.WriteFile(def, []byte(taskSchedulerXML(exe)), 0o600); err != nil {
		return err
	}
	if b, err := runServiceTool("schtasks", "/Create", "/F", "/TN", serviceLabel, "/XML", def); err != nil {
		return fmt.Errorf("schtasks /Create: %w: %s", err, b)
	}
	// Start it now too, so the first login is not the first run.
	_, _ = runServiceTool("schtasks", "/Run", "/TN", serviceLabel)
	_, _ = fmt.Fprintln(out, "Installed the GraphLume logon task; 'watch --all' now runs at logon.")
	return nil
}

// serviceInstalled names the logon task, "" when there is none.
func serviceInstalled() string {
	if _, err := runServiceTool("schtasks", "/Query", "/TN", serviceLabel); err != nil {
		return ""
	}
	return "Task Scheduler task " + serviceLabel
}

func serviceUninstall(out io.Writer) error {
	_, _ = runServiceTool("schtasks", "/End", "/TN", serviceLabel)
	if b, err := runServiceTool("schtasks", "/Delete", "/F", "/TN", serviceLabel); err != nil {
		return fmt.Errorf("schtasks /Delete: %w: %s", err, b)
	}
	_, _ = fmt.Fprintln(out, "Removed the GraphLume login service.")
	return nil
}

func serviceStatus(out io.Writer) error {
	if _, err := runServiceTool("schtasks", "/Query", "/TN", serviceLabel); err != nil {
		_, _ = fmt.Fprintln(out, "Not installed. Run 'graphlume service install'.")
		return nil
	}
	_, _ = fmt.Fprintln(out, "Installed as a logon task.")
	return nil
}
