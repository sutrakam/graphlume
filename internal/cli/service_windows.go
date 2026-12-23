//go:build windows

package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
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
	if b, err := exec.Command("schtasks", "/Create", "/F", "/TN", serviceLabel, "/XML", def).CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /Create: %w: %s", err, b)
	}
	// Start it now too, so the first login is not the first run.
	_ = exec.Command("schtasks", "/Run", "/TN", serviceLabel).Run()
	_, _ = fmt.Fprintln(out, "Installed the GraphLume logon task; 'watch --all' now runs at logon.")
	return nil
}

func serviceUninstall(out io.Writer) error {
	_ = exec.Command("schtasks", "/End", "/TN", serviceLabel).Run()
	if b, err := exec.Command("schtasks", "/Delete", "/F", "/TN", serviceLabel).CombinedOutput(); err != nil {
		return fmt.Errorf("schtasks /Delete: %w: %s", err, b)
	}
	_, _ = fmt.Fprintln(out, "Removed the GraphLume login service.")
	return nil
}

func serviceStatus(out io.Writer) error {
	if err := exec.Command("schtasks", "/Query", "/TN", serviceLabel).Run(); err != nil {
		_, _ = fmt.Fprintln(out, "Not installed. Run 'graphlume service install'.")
		return nil
	}
	_, _ = fmt.Fprintln(out, "Installed as a logon task.")
	return nil
}
