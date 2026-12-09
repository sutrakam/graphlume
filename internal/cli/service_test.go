package cli

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestServicePlistContent(t *testing.T) {
	got := servicePlist("/opt/my tools/graphlume&co", "/Users/me/.graphlume/service.log")
	for _, want := range []string{
		"<key>Label</key>\n\t<string>" + serviceLabel + "</string>",
		"<string>/opt/my tools/graphlume&amp;co</string>",
		"<string>watch</string>",
		"<string>--all</string>",
		"<key>RunAtLoad</key>\n\t<true/>",
		"<key>KeepAlive</key>",
		"<string>/Users/me/.graphlume/service.log</string>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plist lacks %q:\n%s", want, got)
		}
	}
	if err := xml.Unmarshal([]byte(got), new(struct{})); err != nil {
		t.Errorf("plist is not well-formed XML: %v", err)
	}
}

func TestSystemdUnitContent(t *testing.T) {
	got := systemdUnit("/home/me/bin/graphlume")
	for _, want := range []string{
		"[Unit]", "[Service]", "[Install]",
		"ExecStart=/home/me/bin/graphlume watch --all\n",
		"Restart=on-failure",
		"WantedBy=default.target",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("unit lacks %q:\n%s", want, got)
		}
	}
	spaced := systemdUnit("/home/me/my bin/graphlume")
	if !strings.Contains(spaced, `ExecStart="/home/me/my bin/graphlume" watch --all`) {
		t.Errorf("a path with a space must be quoted:\n%s", spaced)
	}
	// systemd reads % as a specifier and $ as a variable, and \ and " inside
	// quotes as escapes: each is escaped so the unit runs the path it names.
	odd := systemdUnit(`/home/me/100%/a"b\c$d/graphlume`)
	if !strings.Contains(odd, `ExecStart="/home/me/100%%/a\"b\\c$$d/graphlume" watch --all`) {
		t.Errorf("a path with %%, \", \\ or $ must be escaped for systemd:\n%s", odd)
	}
	if got := systemdUnit("/opt/100%/graphlume"); !strings.Contains(got, "ExecStart=/opt/100%%/graphlume watch --all\n") {
		t.Errorf("%% must be doubled even without quotes:\n%s", got)
	}
}

func TestTaskSchedulerXML(t *testing.T) {
	got := taskSchedulerXML(`C:\Program Files\graphlume&co\graphlume.exe`)
	for _, want := range []string{
		"<LogonTrigger>",
		`<Command>C:\Program Files\graphlume&amp;co\graphlume.exe</Command>`,
		"<Arguments>watch --all</Arguments>",
		"<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>",
		"<LogonType>InteractiveToken</LogonType>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("task XML lacks %q:\n%s", want, got)
		}
	}
	if err := xml.Unmarshal([]byte(got), new(struct{})); err != nil {
		t.Errorf("task XML is not well-formed: %v", err)
	}
}
