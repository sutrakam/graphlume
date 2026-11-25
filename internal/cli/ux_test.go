package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUIFormatting(t *testing.T) {
	var buf bytes.Buffer
	ui := &UI{w: &buf, color: false}

	ui.Header("Testing Header")
	ui.Success("Item succeeded: %s", "file.go")
	ui.Info("Notice: %s", "check something")
	ui.Warn("Warning: %s", "look out")

	out := buf.String()
	if !strings.Contains(out, "==> Testing Header") {
		t.Errorf("expected header, got:\n%s", out)
	}
	if !strings.Contains(out, "✔ Item succeeded: file.go") {
		t.Errorf("expected success mark, got:\n%s", out)
	}
	if !strings.Contains(out, "ℹ Notice: check something") {
		t.Errorf("expected info mark, got:\n%s", out)
	}
	if !strings.Contains(out, "▲ Warning: look out") {
		t.Errorf("expected warn mark, got:\n%s", out)
	}
}

func TestProgressBarNonTerminal(t *testing.T) {
	var buf bytes.Buffer
	pb := newProgressBar(&buf, "Indexing", false)
	pb.isTerminal = false

	pb.Update(25, 100)
	pb.Update(50, 100)
	pb.Update(75, 100)
	pb.Update(100, 100)
	pb.Finish("Done indexing 100 files")

	out := buf.String()
	if !strings.Contains(out, "Indexing: 25% (25/100 files)") {
		t.Errorf("expected 25%% milestone, got:\n%s", out)
	}
	if !strings.Contains(out, "Done indexing 100 files") {
		t.Errorf("expected finish message, got:\n%s", out)
	}
}

func TestPrintInstallSummary(t *testing.T) {
	var buf bytes.Buffer
	results := []installResult{
		{Client: "Claude Code", Action: "updated"},
		{Client: "Cursor", Action: "updated"},
		{Client: "VS Code", Action: "unchanged"},
		{Client: "Windsurf", Action: "created"},
		{Client: "Claude Code (this project)", Action: "created"},
	}

	printInstallSummary(&buf, results)
	out := buf.String()
	// Two files for Claude Code are one agent, not two.
	if !strings.Contains(out, "Registered GraphLume with 4 coding agents in 5 config files") {
		t.Errorf("expected 4 agents in 5 files, got:\n%s", out)
	}
	if strings.Count(out, "Claude Code") != 1 {
		t.Errorf("an agent is named twice:\n%s", out)
	}
	if !strings.Contains(out, "Claude Code") {
		t.Errorf("expected sample client names, got:\n%s", out)
	}
}

func TestDoctorBundleGeneration(t *testing.T) {
	dir := t.TempDir()
	bundleFile := filepath.Join(dir, "bundle.json")

	g := &Global{Project: dir}
	cmd := newBundleCmd(g)
	cmd.SetArgs([]string{"--out", bundleFile})

	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("bundle command failed: %v\noutput:\n%s", err, out.String())
	}

	if _, err := os.Stat(bundleFile); err != nil {
		t.Fatalf("expected bundle file to exist at %s: %v", bundleFile, err)
	}

	data, err := os.ReadFile(bundleFile)
	if err != nil {
		t.Fatalf("read bundle file: %v", err)
	}

	content := string(data)
	if !strings.Contains(content, "graphlume_version") || !strings.Contains(content, "doctor_checks") {
		t.Errorf("bundle content missing expected keys:\n%s", content)
	}
	if !strings.Contains(content, "github_issues_url") {
		t.Errorf("bundle content missing github URL:\n%s", content)
	}
}

func TestUIHelpersAndBadges(t *testing.T) {
	var buf bytes.Buffer
	plain := &UI{w: &buf, color: false}
	plain.Section("Summary")
	plain.KV("Confidence", plain.Badge("exact"))
	if !strings.Contains(buf.String(), "Summary") || !strings.Contains(buf.String(), "Confidence:") || !strings.Contains(buf.String(), "exact") {
		t.Errorf("unexpected plain UI output:\n%s", buf.String())
	}

	colored := &UI{w: &buf, color: true}
	if !strings.Contains(colored.Badge("exact"), ansiGreen) || !strings.Contains(colored.Badge("high"), ansiCyan) {
		t.Errorf("colored badges missing ANSI sequences")
	}
}

func TestIncrementalIndexWarnsOnIgnoredFlags(t *testing.T) {
	root := isolate(t)
	writeFiles(t, root, map[string]string{
		"main.go": "package main\nfunc main() {}\n",
	})
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	if out, err := run(t, root, "index"); err != nil {
		t.Fatalf("index: %v\n%s", err, out)
	}

	cmd := NewRoot()
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--project", root, "index", "--workers", "2"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("incremental index: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "--workers and --accuracy apply only to full rebuilds (--full)") {
		t.Errorf("expected warning on stderr when --workers passed without --full, got:\n%s", stderr.String())
	}
}
