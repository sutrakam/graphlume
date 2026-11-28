package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"
)

// Terminal & ANSI UX helpers for Homebrew-grade CLI presentation.

const (
	ansiReset  = "\033[0m"
	ansiBold   = "\033[1m"
	ansiDim    = "\033[2m"
	ansiCyan   = "\033[36m"
	ansiGreen  = "\033[32m"
	ansiYellow = "\033[33m"
	ansiRed    = "\033[31m"
	// Return, then erase: a reader that splits on carriage returns (a log,
	// a pty) otherwise sees a bare erase sequence as a line of its own on
	// every redraw.
	ansiClear = "\r\033[2K"
)

// colorSupported reports whether w is an interactive terminal that accepts ANSI escapes.
func colorSupported(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	if f, ok := w.(*os.File); ok {
		return term.IsTerminal(int(f.Fd()))
	}
	return false
}

// UI provides styled terminal output.
type UI struct {
	w     io.Writer
	color bool
}

// NewUI creates a UI writer targeting w.
func NewUI(w io.Writer) *UI {
	return &UI{
		w:     w,
		color: colorSupported(w),
	}
}

// Header prints a Homebrew-style stage header: ==> Title
func (u *UI) Header(title string) {
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s==>%s %s%s%s\n", ansiCyan, ansiReset, ansiBold, title, ansiReset)
	} else {
		_, _ = fmt.Fprintf(u.w, "==> %s\n", title)
	}
}

// Success prints a green checkmark item: ✔ Text
func (u *UI) Success(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s✔%s %s\n", ansiGreen, ansiReset, msg)
	} else {
		_, _ = fmt.Fprintf(u.w, "✔ %s\n", msg)
	}
}

// Info prints a cyan info item: ℹ Text
// infoTo, successTo and warnTo print as Info, Success and Warn do, to w: the
// live status line (compiler_progress.go) prints through them while it holds
// the writer.
func (u *UI) infoTo(w io.Writer, format string, args ...any) {
	(&UI{w: w, color: u.color}).Info(format, args...)
}

func (u *UI) successTo(w io.Writer, format string, args ...any) {
	(&UI{w: w, color: u.color}).Success(format, args...)
}

func (u *UI) warnTo(w io.Writer, format string, args ...any) {
	(&UI{w: w, color: u.color}).Warn(format, args...)
}

func (u *UI) Info(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%sℹ%s %s\n", ansiCyan, ansiReset, msg)
	} else {
		_, _ = fmt.Fprintf(u.w, "ℹ %s\n", msg)
	}
}

// Warn prints a yellow warning item: ▲ Text
func (u *UI) Warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s▲%s %s\n", ansiYellow, ansiReset, msg)
	} else {
		_, _ = fmt.Fprintf(u.w, "▲ %s\n", msg)
	}
}

// Error prints a red error item: ✘ Text
func (u *UI) Error(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s✘%s %s\n", ansiRed, ansiReset, msg)
	} else {
		_, _ = fmt.Fprintf(u.w, "✘ %s\n", msg)
	}
}

// BrandWordmark prints the GraphLume CLI wordmark and tagline on interactive terminals.
func (u *UI) BrandWordmark(version string) {
	if !u.color {
		return
	}
	_, _ = fmt.Fprintf(u.w, "%s%s  ◆ GRAPHLUME%s  %s%s%s\n", ansiBold, ansiCyan, ansiReset, ansiDim, version, ansiReset)
	_, _ = fmt.Fprintf(u.w, "%s  Deterministic code-graph intelligence · Zero-CGO · Local-first%s\n\n", ansiDim, ansiReset)
}

// BrandHeader prints a compact branded section header for wizards and long-lived servers.
func (u *UI) BrandHeader(title, subtitle string) {
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s%s◆ GRAPHLUME%s · %s%s%s\n", ansiBold, ansiCyan, ansiReset, ansiBold, title, ansiReset)
		if subtitle != "" {
			_, _ = fmt.Fprintf(u.w, "  %s%s%s\n", ansiDim, subtitle, ansiReset)
		}
		return
	}
	_, _ = fmt.Fprintf(u.w, "◆ GRAPHLUME · %s\n", title)
	if subtitle != "" {
		_, _ = fmt.Fprintf(u.w, "  %s\n", subtitle)
	}
}

// StepHeader prints a numbered stage header: ==> [1/3] Title
func (u *UI) StepHeader(step, total int, title string) {
	u.Header(fmt.Sprintf("[%d/%d] %s", step, total, title))
}

// TreeItem prints an indented tree branch line (├─ or └─).
func (u *UI) TreeItem(last bool, format string, args ...any) {
	branch := "├─"
	if last {
		branch = "└─"
	}
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "  %s%s%s %s\n", ansiDim, branch, ansiReset, msg)
	} else {
		_, _ = fmt.Fprintf(u.w, "  %s %s\n", branch, msg)
	}
}

// SeverityBadge formats a severity or status badge with ANSI color on terminals.
func (u *UI) SeverityBadge(label string) string {
	upper := strings.ToUpper(strings.TrimSpace(label))
	if !u.color {
		return upper
	}
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "block", "failed", "error":
		return ansiRed + ansiBold + upper + ansiReset
	case "warn", "warning", "pending", "stale":
		return ansiYellow + ansiBold + upper + ansiReset
	case "approved", "done", "ready", "ok":
		return ansiGreen + upper + ansiReset
	default:
		return ansiCyan + upper + ansiReset
	}
}

// Prompt prints a styled interactive yes/no confirmation prompt with [Y/n] or [y/N].
func (u *UI) Prompt(question string, defaultYes bool) {
	hint := "[y/N]"
	if defaultYes {
		hint = "[Y/n]"
	}
	if u.color {
		_, _ = fmt.Fprintf(u.w, "  %s?%s %s%s%s %s%s%s ", ansiCyan, ansiReset, ansiBold, question, ansiReset, ansiDim, hint, ansiReset)
	} else {
		_, _ = fmt.Fprintf(u.w, "  ? %s %s ", question, hint)
	}
}

// Dim wraps text in dim color if color is enabled.
func (u *UI) Dim(text string) string {
	if u.color {
		return ansiDim + text + ansiReset
	}
	return text
}

// Bold wraps text in bold if color is enabled.
func (u *UI) Bold(text string) string {
	if u.color {
		return ansiBold + text + ansiReset
	}
	return text
}

// Section prints a bold section heading.
func (u *UI) Section(title string) {
	if u.color {
		_, _ = fmt.Fprintf(u.w, "\n%s%s%s\n", ansiBold, title, ansiReset)
	} else {
		_, _ = fmt.Fprintf(u.w, "\n%s\n", title)
	}
}

// Badge formats a confidence tier with semantic ANSI color on interactive terminals.
func (u *UI) Badge(confidence string) string {
	if !u.color {
		return confidence
	}
	switch strings.ToLower(strings.TrimSpace(confidence)) {
	case "exact":
		return ansiGreen + ansiBold + confidence + ansiReset
	case "high":
		return ansiCyan + confidence + ansiReset
	case "medium":
		return ansiYellow + confidence + ansiReset
	case "low":
		return ansiDim + confidence + ansiReset
	default:
		return confidence
	}
}

// KV prints an aligned key-value pair.
func (u *UI) KV(label, value string) {
	if u.color {
		_, _ = fmt.Fprintf(u.w, "  %s%-16s%s %s\n", ansiDim, label+":", ansiReset, value)
	} else {
		_, _ = fmt.Fprintf(u.w, "  %-16s %s\n", label+":", value)
	}
}

// progressBar renders an in-place dynamic progress indicator on interactive terminals.
type progressBar struct {
	w          io.Writer
	label      string
	disabled   bool
	isTerminal bool
	mu         sync.Mutex
	startTime  time.Time
	lastUpdate time.Time
	lastPct    int64
	spinStop   chan struct{}
	spinDone   chan struct{}
}

func newProgressBar(w io.Writer, label string, quiet bool) *progressBar {
	p := &progressBar{
		w:          w,
		label:      label,
		disabled:   quiet,
		isTerminal: colorSupported(w),
		startTime:  time.Now(),
		lastPct:    -1,
	}
	return p
}

// StartSpinTTYOnly animates a spinner only on interactive terminals (silent when piped).
func (p *progressBar) StartSpinTTYOnly(msg string) {
	if p.disabled || !p.isTerminal {
		return
	}
	p.StartSpin(msg)
}

// StartSpin animates an interactive spinner with status text until Update or Finish is called.
func (p *progressBar) StartSpin(msg string) {
	if p.disabled {
		return
	}
	p.mu.Lock()
	if p.spinStop != nil {
		p.mu.Unlock()
		return
	}
	if !p.isTerminal {
		p.mu.Unlock()
		_, _ = fmt.Fprintf(p.w, "  %s\n", msg)
		return
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	p.spinStop = stop
	p.spinDone = done
	p.mu.Unlock()

	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	go func() {
		defer close(done)
		t := time.NewTicker(90 * time.Millisecond)
		defer t.Stop()
		i := 0
		p.mu.Lock()
		_, _ = fmt.Fprintf(p.w, "%s  %s %s", ansiClear, frames[0], msg)
		p.mu.Unlock()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				i = (i + 1) % len(frames)
				p.mu.Lock()
				_, _ = fmt.Fprintf(p.w, "%s  %s %s", ansiClear, frames[i], msg)
				p.mu.Unlock()
			}
		}
	}()
}

func (p *progressBar) stopSpinLocked() {
	if p.spinStop == nil {
		return
	}
	close(p.spinStop)
	done := p.spinDone
	p.spinStop = nil
	p.spinDone = nil
	p.mu.Unlock()
	<-done
	p.mu.Lock()
}

// Stop halts any active spinner without printing a completion line.
func (p *progressBar) Stop() {
	if p.disabled {
		return
	}
	p.mu.Lock()
	wasSpinning := p.spinStop != nil
	p.stopSpinLocked()
	if wasSpinning && p.isTerminal {
		_, _ = fmt.Fprint(p.w, ansiClear)
	}
	p.mu.Unlock()
}

// Update renders progress for done/total files.
func (p *progressBar) Update(done, total int64) {
	if p.disabled {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopSpinLocked()

	now := time.Now()
	if total <= 0 {
		if p.isTerminal {
			if now.Sub(p.lastUpdate) < 80*time.Millisecond {
				return
			}
			p.lastUpdate = now
			_, _ = fmt.Fprintf(p.w, "%s  %s... (%d files)", ansiClear, p.label, done)
		}
		return
	}

	pct := done * 100 / total

	if p.isTerminal {
		// Throttle updates to at most once every 50ms unless finished
		if now.Sub(p.lastUpdate) < 50*time.Millisecond && done < total {
			return
		}
		p.lastUpdate = now

		barWidth := 24
		filled := int(float64(pct) / 100.0 * float64(barWidth))
		if filled > barWidth {
			filled = barWidth
		}
		bar := strings.Repeat("█", filled) + strings.Repeat("░", barWidth-filled)

		extra := ""
		if elapsed := now.Sub(p.startTime); elapsed >= 400*time.Millisecond && done > 0 {
			rate := float64(done) / elapsed.Seconds()
			if rate >= 1 && done < total {
				rem := time.Duration(float64(total-done)/rate) * time.Second
				extra = fmt.Sprintf("  ·  %.0f/s  ·  ETA %s", rate, rem.Round(time.Second))
			} else if rate >= 1 {
				extra = fmt.Sprintf("  ·  %.0f/s", rate)
			}
		}

		_, _ = fmt.Fprintf(p.w, "%s  %s[%s]%s %3d%% (%d/%d files)%s",
			ansiClear, ansiCyan, bar, ansiReset, pct, done, total, extra)
	} else {
		// Non-interactive (CI/file redirection): log milestones on 25% boundaries
		if pct/25 > p.lastPct/25 {
			p.lastPct = pct
			_, _ = fmt.Fprintf(p.w, "  %s: %d%% (%d/%d files)\n", p.label, pct, done, total)
		}
	}
}

// Finish clears the progress line and prints the final completion summary.
func (p *progressBar) Finish(finalMessage string) {
	if p.disabled {
		return
	}
	p.mu.Lock()
	p.stopSpinLocked()
	defer p.mu.Unlock()

	ui := NewUI(p.w)
	if p.isTerminal {
		_, _ = fmt.Fprint(p.w, ansiClear)
	}
	ui.Success("%s", finalMessage)
}

// printInstallSummary provides a compact, enterprise-grade summary of agent installations.
func printInstallSummary(w io.Writer, results []installResult) {
	ui := NewUI(w)
	var active []string
	configuredCount := 0

	// One agent can have several config files (a project one, an older
	// location): count agents, and say how many files that took.
	agents := map[string]bool{}
	for _, r := range results {
		if r.Action == "updated" || r.Action == "created" || r.Action == "unchanged" {
			configuredCount++
			name := r.Client
			if i := strings.Index(name, " ("); i > 0 {
				name = name[:i]
			}
			if !agents[name] {
				agents[name] = true
				if len(active) < 5 {
					active = append(active, name)
				}
			}
		}
	}

	if configuredCount == 0 {
		return
	}

	sample := strings.Join(active, ", ")
	if len(agents) > len(active) {
		sample += fmt.Sprintf(", +%d more", len(agents)-len(active))
	}
	files := ""
	if configuredCount != len(agents) {
		files = fmt.Sprintf(" in %d config files", configuredCount)
	}
	ui.Success("Registered GraphLume with %d coding %s%s (%s)", len(agents), plural(len(agents), "agent", "agents"), files, sample)
	_, _ = fmt.Fprintf(w, "  %s\n", ui.Dim("(graphlume install --list shows the file changed for each agent)"))
}

// NextSteps prints an enterprise-grade next steps guide.
func (u *UI) NextSteps(project string) {
	_, _ = fmt.Fprintln(u.w)
	u.Header("Next Steps & Common Commands")
	_, _ = fmt.Fprintf(u.w, "  1. %-24s %s\n", u.Bold("graphlume ui"), "Open interactive local web portal in your browser (http://127.0.0.1:7777)")
	_, _ = fmt.Fprintf(u.w, "  2. %-24s %s\n", u.Bold("AI Coding Agent"), "Restart Cursor/Claude/VS Code and ask: "+u.Dim("\"What is the blast radius of changing <symbol>?\""))
	_, _ = fmt.Fprintf(u.w, "  3. %-24s %s\n", u.Bold("graphlume status"), "Inspect index health, entity counts, and compiler vs heuristic breakdown")
	_, _ = fmt.Fprintf(u.w, "  4. %-24s %s\n", u.Bold("graphlume blindspots"), "Detect unindexed files, budget timeouts, and code intelligence blind spots")
	_, _ = fmt.Fprintf(u.w, "  5. %-24s %s\n", u.Bold("graphlume bundle"), "Export sanitized diagnostic report (to attach to GitHub issue or email)")
	_, _ = fmt.Fprintln(u.w)
}
