package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestUIFormatting(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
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
	parallelTest(t)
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

// Every flag the install summary's hints name is a flag install has. The
// hints named --client and --all, which install refuses as unknown.
func TestInstallSummaryHintsNameRealFlags(t *testing.T) {
	parallelTest(t)
	install := newInstallCmd(&Global{})
	flag := regexp.MustCompile(`--[a-z][a-z-]*`)
	for _, results := range [][]installResult{nil, {{Client: "Cursor", Action: "created"}}} {
		var buf bytes.Buffer
		printInstallSummary(&buf, results)
		for _, f := range flag.FindAllString(buf.String(), -1) {
			if install.Flags().Lookup(strings.TrimPrefix(f, "--")) == nil {
				t.Errorf("the install summary hints %s, which install does not have:\n%s", f, buf.String())
			}
		}
	}
}

func TestDoctorBundleGeneration(t *testing.T) {
	parallelTest(t)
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
	parallelTest(t)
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
	parallelTest(t)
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

func TestUXPrimitivesAndPositionalUIPort(t *testing.T) {
	parallelTest(t)
	var buf bytes.Buffer
	u := &UI{w: &buf, color: true}
	u.BrandWordmark("1.1.0")
	u.BrandHeader("Setup Wizard", "demo")
	u.StepHeader(1, 3, "Indexing")
	u.Error("blocked")
	u.TreeItem(false, "first")
	u.TreeItem(true, "last")
	u.Hint("run graphlume index")
	u.BoxCard("Summary", []string{u.StateDot("ready") + " Ready", u.CheckBox("ok") + " Checks", u.Sparkline([]int64{1, 4, 2, 8})})

	out := buf.String()
	for _, want := range []string{brandTagline, "v1.1.0", "Setup Wizard", "[1/3]", "Indexing", "blocked", "├──", "└──", "↳", "╭─", "╰", "●", "☑", "▁▄▂█"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in UX output:\n%s", want, out)
		}
	}
	if progressColor(10) != ansiWhite || progressColor(50) != ansiBrightCyan || progressColor(85) != ansiBrightGreen || progressColor(100) != ansiGreen {
		t.Errorf("progressColor ramp mismatch")
	}
	if bar := renderFractionalBar(50, 50, 100, 10); len([]rune(bar)) != 10 {
		t.Errorf("renderFractionalBar rune width = %d, want 10 (%q)", len([]rune(bar)), bar)
	}
	if !strings.Contains(u.SeverityBadge("block"), ansiRed) || !strings.Contains(u.SeverityBadge("warn"), ansiYellow) {
		t.Errorf("SeverityBadge missing expected ANSI colors")
	}

	// Non-TTY BrandWordmark and StartSpinTTYOnly must emit nothing.
	var nonTTY bytes.Buffer
	plain := &UI{w: &nonTTY, color: false}
	plain.BrandWordmark("1.1.0")
	pb := newProgressBar(&nonTTY, "status", false)
	pb.isTerminal = false
	pb.StartSpinTTYOnly("Reading...")
	pb.Stop()
	if nonTTY.Len() != 0 {
		t.Errorf("expected empty non-TTY output, got %q", nonTTY.String())
	}

	// `graphlume ui 8888 --print-url` accepts positional port.
	root := isolate(t)
	if out, err := run(t, root, "init"); err != nil {
		t.Fatalf("init: %v\n%s", err, out)
	}
	uiOut, err := run(t, root, "ui", "8888", "--print-url")
	if err != nil {
		t.Fatalf("ui 8888 --print-url: %v\n%s", err, uiOut)
	}
	if !strings.Contains(uiOut, "http://127.0.0.1:8888") {
		t.Errorf("expected http://127.0.0.1:8888, got:\n%s", uiOut)
	}
}

func TestBrandWordmarkShape(t *testing.T) {
	parallelTest(t)
	for i, row := range brandWordmarkRows {
		if g, l := len([]rune(row[0])), len([]rune(row[1])); g != 23 || l != 19 {
			t.Errorf("row %d: halves are %d and %d runes, want 23 and 19", i, g, l)
		}
	}
	var buf bytes.Buffer
	(&UI{w: &buf, color: true}).BrandWordmark("1.1.0")
	out := buf.String()
	if strings.Contains(out, ansiWhite) || strings.Contains(out, "\033[38;2;51;65;85m") {
		t.Errorf("wordmark must not hard-code white or navy (unreadable on light/dark themes):\n%q", out)
	}
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[len(brandWordmarkRows)], "v1.1.0") {
		t.Errorf("version should sit on the last wordmark row, got:\n%s", out)
	}
	if brandVersion("dev") != "dev" || brandVersion("1.1.0") != "v1.1.0" || brandVersion("") != "" {
		t.Errorf("brandVersion prefixes only numeric versions")
	}
}

func TestColorOffWhenVTUnavailable(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm")
	oldVT, oldForce := enableVT, forceColor
	t.Cleanup(func() { enableVT, forceColor = oldVT, oldForce })
	forceColor = true

	enableVT = func(io.Writer) bool { return true }
	if !colorSupported(&bytes.Buffer{}) {
		t.Fatal("colour should be on when virtual terminal processing is available")
	}
	enableVT = func(io.Writer) bool { return false }
	if colorSupported(&bytes.Buffer{}) {
		t.Fatal("colour must be off when virtual terminal processing cannot be enabled")
	}
}

func TestColorFlagAndEnv(t *testing.T) {
	oldVT, oldForce, oldMode := enableVT, forceColor, currentColorMode()
	t.Cleanup(func() { enableVT, forceColor = oldVT, oldForce; setColorMode(oldMode) })
	enableVT = func(io.Writer) bool { return true }
	forceColor = false
	var buf bytes.Buffer // not a terminal

	cases := []struct {
		name string
		mode string
		env  map[string]string
		want bool
	}{
		{"auto on a pipe is plain", "auto", nil, false},
		{"FORCE_COLOR forces colour", "auto", map[string]string{"FORCE_COLOR": "1"}, true},
		{"FORCE_COLOR=0 keeps it off", "auto", map[string]string{"FORCE_COLOR": "0"}, false},
		{"CLICOLOR_FORCE forces colour", "auto", map[string]string{"CLICOLOR_FORCE": "1"}, true},
		{"CLICOLOR_FORCE=0 keeps it off", "auto", map[string]string{"CLICOLOR_FORCE": "0"}, false},
		{"NO_COLOR beats FORCE_COLOR", "auto", map[string]string{"NO_COLOR": "1", "FORCE_COLOR": "1"}, false},
		{"TERM=dumb beats FORCE_COLOR", "auto", map[string]string{"TERM": "dumb", "FORCE_COLOR": "1"}, false},
		{"always on a pipe", "always", nil, true},
		{"always beats NO_COLOR", "always", map[string]string{"NO_COLOR": "1"}, true},
		{"never beats FORCE_COLOR", "never", map[string]string{"FORCE_COLOR": "1"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"NO_COLOR", "FORCE_COLOR", "CLICOLOR_FORCE", "TERM"} {
				t.Setenv(k, "")
			}
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			setColorMode(c.mode)
			if got := colorSupported(&buf); got != c.want {
				t.Errorf("colorSupported = %v, want %v", got, c.want)
			}
		})
	}

	t.Run("always still needs a terminal that takes escapes", func(t *testing.T) {
		setColorMode("always")
		enableVT = func(io.Writer) bool { return false }
		if colorSupported(&buf) {
			t.Error("colour on where escapes cannot be enabled")
		}
	})

	t.Run("flag is validated", func(t *testing.T) {
		root := isolate(t)
		if out, err := run(t, root, "--color=sometimes", "version"); err == nil || !strings.Contains(err.Error()+out, "auto, always or never") {
			t.Errorf("want an error naming the choices, got err=%v out=%q", err, out)
		}
		if out, err := run(t, root, "--color=never", "version"); err != nil {
			t.Errorf("--color=never: %v\n%s", err, out)
		}
	})
}
