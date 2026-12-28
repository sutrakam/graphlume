package cli

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// serviceLabel names the login service on every platform: the launchd label,
// the systemd unit's base name and the Task Scheduler task.
const serviceLabel = "dev.graphlume.watch"

// runServiceTool runs the system's service manager (launchctl, systemctl,
// schtasks) and returns what it printed. They act on the user's real login
// session whatever HOME says, so a test binary never starts one: a test that
// needs an answer sets its own.
var runServiceTool = func(name string, args ...string) ([]byte, error) {
	if testing.Testing() {
		return nil, errors.New(name + " is not run from a test")
	}
	return exec.Command(name, args...).CombinedOutput() //nolint:gosec // G204: name and args are this package's constants, the user id and paths it made
}

// removeLoginService is the login service step of a machine cleanup. Nothing
// is run and "" is returned when no service is installed.
func removeLoginService(dryRun bool) (string, error) {
	where := serviceInstalled()
	if where == "" || dryRun {
		return where, nil
	}
	return where, serviceUninstall(io.Discard)
}

func newServiceCmd(g *Global) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service",
		Short: "Run 'watch --all' at login (launchd, systemd --user or Task Scheduler)",
		Long: `Installs, removes or reports a per-user login service that runs
'graphlume watch --all', so every repository 'init' registered stays current
without a terminal left open.

  macOS    a LaunchAgent in ~/Library/LaunchAgents
  Linux    a systemd --user unit in ~/.config/systemd/user
  Windows  a Task Scheduler task that starts at logon

The service runs this binary by its resolved path: reinstall after moving or
upgrading it to a new location. Nothing needs administrator rights.`,
	}
	install := &cobra.Command{
		Use:         "install",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Install and start the login service",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			exe, err := serviceExecutable()
			if err != nil {
				return err
			}
			return serviceInstall(exe, cmd.OutOrStdout())
		},
	}
	uninstall := &cobra.Command{
		Use:         "uninstall",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Stop and remove the login service",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serviceUninstall(cmd.OutOrStdout())
		},
	}
	status := &cobra.Command{
		Use:         "status",
		Annotations: map[string]string{textOnlyOutput: "true"},
		Short:       "Say whether the login service is installed and running",
		Args:        cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serviceStatus(cmd.OutOrStdout())
		},
	}
	cmd.AddCommand(install, uninstall, status)
	return cmd
}

// serviceExecutable is this binary's resolved path, which the service runs.
func serviceExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("resolve executable: %w", err)
	}
	return serviceExecutableFrom(exe), nil
}

// serviceExecutableFrom is what the service runs when started as exe: the
// file a link resolves to, and graphlume.exe for GraphLume's gl.exe copy.
func serviceExecutableFrom(exe string) string {
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return canonicalExecutable(exe)
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// servicePlist is the launchd LaunchAgent that runs 'watch --all' at login and
// restarts it when it exits.
func servicePlist(exe, logPath string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + serviceLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>watch</string>
		<string>--all</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>` + xmlEscape(logPath) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`
}

// systemdExecPath writes exe as the first word of an ExecStart= line, the
// systemd counterpart of the XML escaping the plist and the Task Scheduler
// definition get: % (a specifier) becomes %%, $ (a variable) becomes $$, and
// a path with whitespace, a quote or a backslash is double-quoted with \ and "
// escaped inside the quotes.
func systemdExecPath(exe string) string {
	exe = strings.NewReplacer("%", "%%", "$", "$$").Replace(exe)
	if !strings.ContainsAny(exe, " \t\"'\\") {
		return exe
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(exe) + `"`
}

// systemdUnit is the systemd --user unit that runs 'watch --all'.
func systemdUnit(exe string) string {
	exe = systemdExecPath(exe)
	return `[Unit]
Description=GraphLume watcher for every registered repository

[Service]
ExecStart=` + exe + ` watch --all
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`
}

// taskSchedulerXML is the Task Scheduler definition of a task that starts
// 'watch --all' when the user logs on and is never stopped for running long.
func taskSchedulerXML(exe string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>GraphLume watcher for every registered repository</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <StartWhenAvailable>true</StartWhenAvailable>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>` + xmlEscape(exe) + `</Command>
      <Arguments>watch --all</Arguments>
    </Exec>
  </Actions>
</Task>
`
}
