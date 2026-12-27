package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/term"
)

// Terminal & ANSI UX helpers for Homebrew-grade CLI presentation.

// The colour codes are written with escMark and crMark in place of ESC and
// a carriage return, never the bytes themselves: termGuard, the writer every
// command's output goes through, turns those marks into ESC and CR after it
// has replaced every control character the text already held. Indexed text
// cannot hold the marks, so only these sequences reach the terminal as
// control sequences (see termsafe.go).
var (
	ansiReset       = escMark + "[0m"
	ansiBold        = escMark + "[1m"
	ansiDim         = escMark + "[2m"
	ansiCyan        = escMark + "[36m"
	ansiBrightCyan  = escMark + "[96m"
	ansiGreen       = escMark + "[32m"
	ansiBrightGreen = escMark + "[92m"
	ansiYellow      = escMark + "[33m"
	ansiRed         = escMark + "[31m"
	ansiGray        = escMark + "[90m"
	ansiWhite       = escMark + "[97m"
	// Return, then erase: a reader that splits on carriage returns (a log,
	// a pty) otherwise sees a bare erase sequence as a line of its own on
	// every redraw.
	ansiClear = crMark + escMark + "[2K"
)

// forceColor makes colorSupported true for any writer; a test sets it to see
// the coloured output.
var forceColor bool

// enableVT switches the terminal behind w to interpret ANSI escapes and
// reports whether it does. Only Windows needs work (vt_windows.go); elsewhere
// every terminal already interprets them. A test replaces it.
var enableVT = func(io.Writer) bool { return true }

// colorMode is the --color flag of the command running: auto, always or
// never. The flag binds to Global.Color, a field of each command tree, and
// the command's pre-run publishes it here, so building a command tree writes
// no package state and colorSupported may run on any goroutine.
var colorMode atomic.Pointer[string]

// setColorMode makes mode the --color value colorSupported reads.
func setColorMode(mode string) { colorMode.Store(&mode) }

// currentColorMode is the --color value of the command running, auto before
// one has run.
func currentColorMode() string {
	if m := colorMode.Load(); m != nil {
		return *m
	}
	return "auto"
}

// checkColorMode rejects a --color value other than auto, always or never.
func checkColorMode(mode string) error {
	switch mode {
	case "auto", "always", "never":
		return nil
	}
	return fmt.Errorf("%w: --color %q: use auto, always or never", errInvalidArgument, mode)
}

// envForcesColor reports whether FORCE_COLOR or CLICOLOR_FORCE asks for
// colour on a writer that is not a terminal. "0" and "false" ask for none.
func envForcesColor() bool {
	for _, k := range []string{"FORCE_COLOR", "CLICOLOR_FORCE"} {
		if v := os.Getenv(k); v != "" && v != "0" && v != "false" {
			return true
		}
	}
	return false
}

// colorSupported reports whether colour goes to w. Order: --color=never is
// off and --color=always is on (ahead of the environment); then NO_COLOR and
// TERM=dumb turn it off; then FORCE_COLOR and CLICOLOR_FORCE turn it on for
// any writer; otherwise it is on for a terminal. Where escapes cannot be
// enabled (a Windows console without virtual terminal processing) it is off.
func colorSupported(w io.Writer) bool {
	mode := currentColorMode()
	if mode == "never" {
		return false
	}
	if mode != "always" && (os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb") {
		return false
	}
	if !enableVT(w) {
		return false
	}
	if forceColor || mode == "always" || envForcesColor() {
		return true
	}
	if f, ok := w.(interface{ Fd() uintptr }); ok {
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

// Header prints a styled stage header.
func (u *UI) Header(title string) {
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s%s◆%s %s%s%s\n", ansiBold, ansiCyan, ansiReset, ansiBold, title, ansiReset)
	} else {
		_, _ = fmt.Fprintf(u.w, "==> %s\n", title)
	}
}

// Success prints a green checkmark item: ✔ Text
func (u *UI) Success(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s✔%s %s\n", ansiGreen, ansiReset, highlightCommands(msg, ""))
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
		_, _ = fmt.Fprintf(u.w, "%sℹ%s %s\n", ansiCyan, ansiReset, highlightCommands(msg, ""))
	} else {
		_, _ = fmt.Fprintf(u.w, "ℹ %s\n", msg)
	}
}

// Warn prints a yellow warning item: ⚠ Text on TTY (▲ Text in plain mode).
func (u *UI) Warn(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s⚠%s %s\n", ansiYellow, ansiReset, highlightCommands(msg, ""))
	} else {
		_, _ = fmt.Fprintf(u.w, "▲ %s\n", msg)
	}
}

// Error prints a red error item: ✘ Text
func (u *UI) Error(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s✘%s %s\n", ansiRed, ansiReset, highlightCommands(msg, ""))
	} else {
		_, _ = fmt.Fprintf(u.w, "✘ %s\n", msg)
	}
}

// The wordmark is the kit's lowercase "graphlume" in half blocks: "graph" in
// the kit's teal (it reads on dark and light themes alike), "lume" in the
// terminal's own text colour, as the kit sets it in ink. Each row is the
// "graph" half then the "lume" half; both halves have a fixed width.
var brandWordmarkRows = [...][2]string{
	{"                   █   ", " █                 "},
	{"▄▀▀█ █▀▀ ▄▀▀▄ █▀▀▄ █▀▀▄", " █  █  █ █▀▄▀▄ ▄▀▀▄"},
	{"█  █ █   ▄▀▀█ █  █ █  █", " █  █  █ █ █ █ █▀▀▀"},
	{"▀▄▄█ █   ▀▄▄█ █▀▀  █  █", " ▀▄ ▀▄▄█ █ █ █ ▀▄▄▄"},
	{"▄▄▄▀          █        ", "                   "},
}

var brandTeal = escMark + "[38;2;22;155;136m" // kit hub teal #169b88

const (
	brandTagline = "The local code knowledge graph for AI coding agents"
	// brandMinWidth is the narrowest terminal that fits the tagline line;
	// narrower ones get the one-line name instead of the wordmark.
	brandMinWidth = 2 + len(brandTagline) + 2
)

// brandVersion prefixes a numeric version with "v"; "dev" and the like stay as they are.
func brandVersion(version string) string {
	if version != "" && version[0] >= '0' && version[0] <= '9' {
		return "v" + version
	}
	return version
}

// BrandWordmark prints the GraphLume wordmark and tagline on interactive
// terminals, and nothing elsewhere (pipes, logs, NO_COLOR, TERM=dumb).
func (u *UI) BrandWordmark(version string) {
	if !u.color {
		return
	}
	v := brandVersion(version)
	if w := terminalWidth(u.w); w > 0 && w < brandMinWidth {
		_, _ = fmt.Fprintf(u.w, "\n  %s%sgraph%s%slume%s %s%s%s\n\n", ansiBold, brandTeal, ansiReset, ansiBold, ansiReset, ansiDim, v, ansiReset)
		return
	}
	_, _ = fmt.Fprintln(u.w)
	last := len(brandWordmarkRows) - 1
	for i, row := range brandWordmarkRows {
		lume := row[1]
		if i == last && v != "" {
			// The version sits right-aligned in the empty row under "lume".
			pad := len([]rune(lume)) - len([]rune(v))
			if pad < 1 {
				pad = 1
			}
			lume = strings.Repeat(" ", pad) + ansiDim + v + ansiReset
		}
		line := "  " + brandTeal + row[0] + ansiReset + lume
		_, _ = fmt.Fprintln(u.w, strings.TrimRight(line, " "))
	}
	_, _ = fmt.Fprintf(u.w, "  %s%s%s\n\n", ansiDim, brandTagline, ansiReset)
}

// BrandHeader prints the GraphLume ASCII wordmark followed by a compact stage/wizard banner.
func (u *UI) BrandHeader(title, subtitle string) {
	if u.color {
		u.BrandWordmark(Version)
		_, _ = fmt.Fprintf(u.w, "  %s▸%s %s%s%s", brandTeal, ansiReset, ansiBold, title, ansiReset)
		if subtitle != "" {
			_, _ = fmt.Fprintf(u.w, " %s· %s%s", ansiDim, subtitle, ansiReset)
		}
		_, _ = fmt.Fprintf(u.w, "\n  %s%s%s\n", ansiDim, strings.Repeat("─", len(brandTagline)), ansiReset)
		return
	}
	_, _ = fmt.Fprintf(u.w, "◆ GRAPHLUME · %s\n", title)
	if subtitle != "" {
		_, _ = fmt.Fprintf(u.w, "  %s\n", subtitle)
	}
}

// StepHeader prints a numbered stage header. It carries no bar: printed when
// the stage starts, a bar of stages done would read as that stage's own
// progress (half full while indexing, already full before resolve began).
// The live bar under the header is the progress.
func (u *UI) StepHeader(step, total int, title string) {
	if total <= 0 {
		u.Header(title)
		return
	}
	if u.color {
		_, _ = fmt.Fprintf(u.w, "%s%s▸ [%d/%d]%s %s%s%s\n",
			ansiBold, ansiCyan, step, total, ansiReset,
			ansiBold, title, ansiReset)
		return
	}
	_, _ = fmt.Fprintf(u.w, "==> [%d/%d] %s\n", step, total, title)
}

// TreeItem prints an indented tree branch line (├── or └──).
func (u *UI) TreeItem(last bool, format string, args ...any) {
	branch := "├──"
	if last {
		branch = "└──"
	}
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "  %s%s%s %s\n", ansiGray, branch, ansiReset, highlightCommands(msg, ""))
	} else {
		_, _ = fmt.Fprintf(u.w, "  %s %s\n", branch, msg)
	}
}

// Hint prints an indented actionable hint line: ↳ Text
func (u *UI) Hint(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if u.color {
		_, _ = fmt.Fprintf(u.w, "    %s↳%s %s%s%s\n", ansiCyan, ansiReset, ansiDim, highlightCommands(msg, ansiDim), ansiReset)
	} else {
		_, _ = fmt.Fprintf(u.w, "    ↳ %s\n", msg)
	}
}

// StateDot returns a colored status dot for "ready"/"done", "active"/"importing", or "absent".
func (u *UI) StateDot(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "ready", "done", "ok", "approved":
		if u.color {
			return ansiBrightGreen + "●" + ansiReset
		}
		return "●"
	case "active", "running", "importing", "pending":
		if u.color {
			return ansiBrightCyan + "◉" + ansiReset
		}
		return "◉"
	case "warn", "stale", "degraded":
		if u.color {
			return ansiYellow + "▲" + ansiReset
		}
		return "▲"
	case "error", "failed", "block":
		if u.color {
			return ansiRed + "✘" + ansiReset
		}
		return "✘"
	default:
		if u.color {
			return ansiGray + "○" + ansiReset
		}
		return "○"
	}
}

// CheckBox returns a colored checkbox glyph for passed/pending/failed items.
func (u *UI) CheckBox(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "ok", "done", "pass", "passed", "true":
		if u.color {
			return ansiGreen + "☑" + ansiReset
		}
		return "☑"
	case "fail", "failed", "error", "block":
		if u.color {
			return ansiRed + "☒" + ansiReset
		}
		return "☒"
	default:
		if u.color {
			return ansiGray + "☐" + ansiReset
		}
		return "☐"
	}
}

// Sparkline renders a compact Unicode sparkline (▁▂▃▄▅▆▇█) for non-negative values.
func (u *UI) Sparkline(vals []int64) string {
	if len(vals) == 0 {
		return ""
	}
	blocks := []rune{'▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}
	var maxV int64
	for _, v := range vals {
		if v > maxV {
			maxV = v
		}
	}
	var b strings.Builder
	for _, v := range vals {
		idx := 0
		if maxV > 0 && v > 0 {
			idx = int(v * int64(len(blocks)-1) / maxV)
			if idx >= len(blocks) {
				idx = len(blocks) - 1
			}
		}
		b.WriteRune(blocks[idx])
	}
	s := b.String()
	if u.color {
		return ansiBrightCyan + s + ansiReset
	}
	return s
}

// BoxCard renders a rounded box card (╭─ Title ─╮ / │ ... │ / ╰───╯) on TTYs.
func (u *UI) BoxCard(title string, lines []string) {
	if !u.color {
		if title != "" {
			_, _ = fmt.Fprintf(u.w, "%s\n", title)
		}
		for _, l := range lines {
			_, _ = fmt.Fprintf(u.w, "  %s\n", l)
		}
		return
	}
	maxW := len([]rune(title)) + 4
	for _, l := range lines {
		if n := visibleRuneLen(l); n > maxW {
			maxW = n
		}
	}
	if maxW < 40 {
		maxW = 40
	}
	topFill := maxW - len([]rune(title)) - 3
	if topFill < 1 {
		topFill = 1
	}
	_, _ = fmt.Fprintf(u.w, "  %s╭─%s %s%s%s %s%s╮%s\n",
		ansiGray, ansiReset, ansiBold, title, ansiReset,
		ansiGray, strings.Repeat("─", topFill), ansiReset)
	for _, l := range lines {
		pad := maxW - visibleRuneLen(l)
		if pad < 0 {
			pad = 0
		}
		_, _ = fmt.Fprintf(u.w, "  %s│%s %s%s %s│%s\n",
			ansiGray, ansiReset, l, strings.Repeat(" ", pad), ansiGray, ansiReset)
	}
	_, _ = fmt.Fprintf(u.w, "  %s╰%s╯%s\n", ansiGray, strings.Repeat("─", maxW+2), ansiReset)
}

func visibleRuneLen(s string) int { return visibleWidth(s) }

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

// FormatInt formats an integer with comma thousands separators (e.g. 1,932,955).
func FormatInt(n int64) string {
	in := fmt.Sprintf("%d", n)
	neg := false
	if n < 0 {
		neg = true
		in = in[1:]
	}
	var out []byte
	l := len(in)
	for i := 0; i < l; i++ {
		if i > 0 && (l-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, in[i])
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

// CommandChip formats a runnable CLI command in bold bright cyan on interactive terminals.
func (u *UI) CommandChip(cmd string) string {
	if u.color {
		return ansiBold + ansiBrightCyan + cmd + ansiReset
	}
	return cmd
}

// ActionHint prints an indented branch with a highlighted action command chip.
func (u *UI) ActionHint(actionLabel, cmd string) {
	if u.color {
		_, _ = fmt.Fprintf(u.w, "    %s↳%s %-20s %s\n", ansiCyan, ansiReset, u.Dim(actionLabel+":"), u.CommandChip(cmd))
	} else {
		_, _ = fmt.Fprintf(u.w, "    ↳ %-20s %s\n", actionLabel+":", cmd)
	}
}

// ConfidenceDot formats a colored bullet dot based on edge confidence tier.
func (u *UI) ConfidenceDot(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "exact":
		if u.color {
			return ansiBrightGreen + "●" + ansiReset
		}
		return "●"
	case "high":
		if u.color {
			return ansiCyan + "●" + ansiReset
		}
		return "●"
	case "medium":
		if u.color {
			return ansiYellow + "●" + ansiReset
		}
		return "●"
	case "low":
		if u.color {
			return ansiDim + "●" + ansiReset
		}
		return "●"
	default:
		return "○"
	}
}

// ActionNotice prints a structured warning or info callout block with branch items and an action command chip.
func (u *UI) ActionNotice(level, title, subtitle string, branches []string, actionLabel, cmd string) {
	badge := u.StateDot(level)
	switch level {
	case "warn", "warning":
		if u.color {
			badge = ansiYellow + "⚠" + ansiReset
		} else {
			badge = "▲"
		}
	case "info":
		if u.color {
			badge = ansiCyan + "ℹ" + ansiReset
		} else {
			badge = "ℹ"
		}
	}
	header := fmt.Sprintf("%s %s%s%s", badge, ansiBold, title, ansiReset)
	if subtitle != "" {
		header += fmt.Sprintf(" %s· %s%s", ansiDim, subtitle, ansiReset)
	}
	if !u.color {
		header = fmt.Sprintf("%s %s", badge, title)
		if subtitle != "" {
			header += fmt.Sprintf(" · %s", subtitle)
		}
	}
	_, _ = fmt.Fprintln(u.w, header)
	for _, b := range branches {
		u.TreeItem(false, "%s", b)
	}
	if cmd != "" {
		u.ActionHint(actionLabel, cmd)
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

// StartSpin animates an interactive spinner with status text until Update or Finish is called.
func (p *progressBar) StartSpin(msg string) {
	p.StartSpinCycle([]string{msg})
}

// StartSpinTTYOnly animates a spinner only on interactive terminals (silent when piped).
func (p *progressBar) StartSpinTTYOnly(msg string) {
	p.StartSpinCycleTTYOnly([]string{msg})
}

// StartSpinCycleTTYOnly cycles through technical status messages only on interactive terminals.
func (p *progressBar) StartSpinCycleTTYOnly(msgs []string) {
	if p.disabled || !p.isTerminal {
		return
	}
	p.StartSpinCycle(msgs)
}

// StartSpinCycle animates an interactive spinner while rotating through msgs every ~1.8s.
func (p *progressBar) StartSpinCycle(msgs []string) {
	if p.disabled || len(msgs) == 0 {
		return
	}
	p.mu.Lock()
	if p.spinStop != nil {
		p.mu.Unlock()
		return
	}
	if !p.isTerminal {
		p.mu.Unlock()
		_, _ = fmt.Fprintf(p.w, "  %s\n", msgs[0])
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
		ticks := 0
		msgIdx := 0
		began := time.Now()
		p.mu.Lock()
		_, _ = fmt.Fprintf(p.w, "%s  %s%s%s %s", ansiClear, ansiCyan, frames[0], ansiReset, msgs[0])
		p.mu.Unlock()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				i = (i + 1) % len(frames)
				ticks++
				if len(msgs) > 1 && ticks%20 == 0 {
					msgIdx = (msgIdx + 1) % len(msgs)
				}
				p.mu.Lock()
				_, _ = fmt.Fprintf(p.w, "%s  %s%s%s %s%s", ansiClear, ansiCyan, frames[i], ansiReset, msgs[msgIdx], spinElapsed(time.Since(began)))
				p.mu.Unlock()
			}
		}
	}()
}

// spinElapsed is the dim running time a spinner shows once a step has taken
// a few seconds: a frame that keeps turning with no clock looks the same at
// ten seconds as at ten minutes.
func spinElapsed(d time.Duration) string {
	if d < 3*time.Second {
		return ""
	}
	return " " + dimText("("+d.Round(time.Second).String()+")")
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
	// A bar drawn by Update is cleared too: left behind, "4% (90/2196
	// files)" would sit above the line that says the pass was stopped.
	if (wasSpinning || !p.lastUpdate.IsZero()) && p.isTerminal {
		_, _ = fmt.Fprint(p.w, ansiClear)
	}
	p.mu.Unlock()
}

// progressColor chooses the semantic progress-bar fill color:
//
//	0–33%:  bright white/gray (warming up)
//	34–79%: light blue / bright cyan (steady progress)
//	80–99%: bright green (final stretch)
//	100%:   green (complete)
func progressColor(pct int64) string {
	switch {
	case pct >= 100:
		return ansiGreen
	case pct >= 80:
		return ansiBrightGreen
	case pct >= 34:
		return ansiBrightCyan
	default:
		return ansiWhite
	}
}

// renderShareBar draws part of whole as a coloured fill over a rest shaded
// in restColor: a share, not progress, so it keeps the colours of the
// figures it stands for rather than the progress ramp.
func renderShareBar(part, whole int64, width int, fillColor, restColor string) string {
	bar := []rune(renderFractionalBar(1, part, whole, width))
	if part <= 0 || whole <= 0 {
		bar = []rune(strings.Repeat("░", width))
	}
	i := 0
	for i < len(bar) && bar[i] != '░' {
		i++
	}
	return fillColor + string(bar[:i]) + ansiReset + restColor + string(bar[i:]) + ansiReset
}

func renderFractionalBar(pct, done, total int64, width int) string {
	if total <= 0 || pct <= 0 {
		return strings.Repeat("░", width)
	}
	if done >= total || pct >= 100 {
		return strings.Repeat("█", width)
	}
	// 8 sub-character steps per cell: █ ▉ ▊ ▋ ▌ ▍ ▎ ▏
	partials := []rune{' ', '▏', '▎', '▍', '▌', '▋', '▊', '▉'}
	totalEighths := int(done * int64(width*8) / total)
	if totalEighths > width*8 {
		totalEighths = width * 8
	}
	full := totalEighths / 8
	rem := totalEighths % 8
	var b strings.Builder
	b.WriteString(strings.Repeat("█", full))
	used := full
	if rem > 0 && full < width {
		b.WriteRune(partials[rem])
		used++
	}
	if used < width {
		b.WriteString(strings.Repeat("░", width-used))
	}
	return b.String()
}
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
		bar := renderFractionalBar(pct, done, total, barWidth)
		fillColor := progressColor(pct)

		extra := ""
		if elapsed := now.Sub(p.startTime); elapsed >= 400*time.Millisecond && done > 0 {
			rate := float64(done) / elapsed.Seconds()
			if rate >= 1 && done < total {
				rem := time.Duration(float64(total-done)/rate) * time.Second
				extra = fmt.Sprintf("  %s·  %.0f/s  ·  ETA %s%s", ansiDim, rate, rem.Round(time.Second), ansiReset)
			} else if rate >= 1 {
				extra = fmt.Sprintf("  %s·  %.0f/s%s", ansiDim, rate, ansiReset)
			}
		}

		_, _ = fmt.Fprintf(p.w, "%s  %s%s%s %s%3d%%%s (%d/%d files)%s",
			ansiClear, fillColor, bar, ansiReset, ansiBold, pct, ansiReset, done, total, extra)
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
		ui.Info("No installed coding agents or IDEs were auto-detected.")
		// The flags install has: --only picks clients, and --create writes a
		// config for a client that was not detected, which is every client
		// here.
		ui.Hint("Configure a specific tool later: graphlume install --client <name> --create")
		ui.Hint("List supported tools:           graphlume install --list")
		ui.Hint("Create configs for all tools:   graphlume install --create")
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
	ui.Hint("List config files: graphlume install --list  ·  Add another IDE: graphlume install --client <name> --create")
}

// NextSteps prints what to do after setup: the commands worth knowing, grouped
// by purpose, and where to get help. indexed is false when nothing has been
// indexed yet: the commands below answer nothing until 'graphlume index' has
// run, so it is named first.
func (u *UI) NextSteps(project string, indexed bool) {
	type step struct{ cmd, what string }
	type group struct {
		title string
		steps []step
	}
	groups := []group{
		{"Explore", []step{
			{"graphlume ui", "Open the local web portal (http://127.0.0.1:7777)"},
			{"graphlume explore <symbol>", "Definition, callers, callees and routes of a symbol in one answer"},
			{"graphlume search <text>", "Full-text search across indexed files"},
		}},
		{"Before you change code", []step{
			{"graphlume impact", "What a range of commits puts at risk"},
			{"graphlume callers <symbol>", "Who calls a symbol: its blast radius"},
			{"graphlume tests <symbol>", "The tests that reach a symbol"},
		}},
		{"Keep it healthy", []step{
			{"graphlume status", "Index health, entity counts, compiler vs heuristic breakdown"},
			{"graphlume blindspots", "Unindexed files, timeouts and other code intelligence gaps"},
			{"graphlume hooks install", "Re-index on every commit, merge, checkout and rebase"},
			{"graphlume enrich status", "What the compiler indexers have proved, and any still running"},
		}},
		{"Help", []step{
			{"graphlume --help", "Every command, grouped by purpose"},
			{"graphlume <command> --help", "Usage and examples for one command"},
			{"graphlume doctor", "Diagnose the environment and verify the index"},
			{"graphlume bundle", "Export a sanitized diagnostic report for a bug report"},
			{"graphlume agent", "Print the MCP registration an AI agent needs"},
		}},
	}
	if !indexed {
		groups = append([]group{{"First", []step{
			{"graphlume index", "Build the index: the commands below need it"},
		}}}, groups...)
	}
	_, _ = fmt.Fprintln(u.w)
	u.Header("Next Steps & Common Commands")
	_, _ = fmt.Fprintf(u.w, "  Restart Cursor, Claude Code or VS Code, then ask: %s\n", u.Dim("\"What is the blast radius of changing <symbol>?\""))
	// Padded by what shows, not by bytes: a chip's colour codes are not
	// columns, and %-Ns on them left the descriptions ragged.
	for _, g := range groups {
		_, _ = fmt.Fprintf(u.w, "\n  %s\n", u.Bold(g.title))
		for _, st := range g.steps {
			_, _ = fmt.Fprintf(u.w, "    %s%s\n", alignText(u.CommandChip(st.cmd), 34), st.what)
		}
	}
	_, _ = fmt.Fprintf(u.w, "\n  Issues and questions: %s\n\n", u.Dim("https://github.com/sutrakam/graphlume/issues"))
}

// warnLine prints a warning on w. At a colour terminal it carries the same
// yellow ⚠ as UI.Warn; anywhere else it is the plain line, after plainPrefix
// ("warning: " or "graphlume: warning: "), that scripts and logs match on.
func warnLine(w io.Writer, plainPrefix, msg string) {
	if colorSupported(w) {
		_, _ = fmt.Fprintf(w, "%s⚠ warning:%s %s\n", ansiYellow, ansiReset, highlightCommands(msg, ""))
		return
	}
	_, _ = fmt.Fprintf(w, "%s%s\n", plainPrefix, msg)
}

// noteLine prints a note on w: a cyan ℹ at a colour terminal, the plain line
// after plainPrefix ("note: ", "Note: ") everywhere else, so scripts that
// match the plain wording keep matching.
func noteLine(w io.Writer, plainPrefix, msg string) {
	if colorSupported(w) {
		_, _ = fmt.Fprintf(w, "%sℹ%s %s\n", ansiCyan, ansiReset, highlightCommands(msg, ""))
		return
	}
	_, _ = fmt.Fprintf(w, "%s%s\n", plainPrefix, msg)
}

// notePrefix and warnPrefix start a note or warning written in parts: the
// coloured mark at a terminal, the plain prefix elsewhere.
func notePrefix(w io.Writer, plain string) string {
	if colorSupported(w) {
		return ansiCyan + "ℹ" + ansiReset + " "
	}
	return plain
}

func warnPrefix(w io.Writer, plain string) string {
	if colorSupported(w) {
		return ansiYellow + "⚠" + ansiReset + " "
	}
	return plain
}

// errorLine prints a command's error on w: a red ✘ at a colour terminal, the
// plain "error: …" line everywhere else.
func errorLine(w io.Writer, msg string) {
	if colorSupported(w) {
		_, _ = fmt.Fprintf(w, "%s%s✘ error:%s %s\n", ansiBold, ansiRed, ansiReset, highlightCommands(msg, ""))
		return
	}
	_, _ = fmt.Fprintf(w, "error: %s\n", msg)
}

// successMark is the ✔ a finished step starts with, green at a colour terminal.
func successMark(w io.Writer) string {
	if colorSupported(w) {
		return ansiGreen + "✔" + ansiReset
	}
	return "✔"
}

// warnLabel is the WARNING label of a report line, yellow at a colour terminal.
func warnLabel(w io.Writer) string {
	if colorSupported(w) {
		return ansiBold + ansiYellow + "WARNING" + ansiReset
	}
	return "WARNING"
}

// donePrefix is the green "✔ " a finished step starts with at a colour
// terminal, and nothing anywhere else, so piped output keeps its wording.
func donePrefix(w io.Writer) string {
	if colorSupported(w) {
		return ansiGreen + "✔" + ansiReset + " "
	}
	return ""
}

// nextStepLine prints a command the reader can run next. At a colour
// terminal it is a ↳ line with the command as a chip; anywhere else it keeps
// the plain "  Label:   command" column layout.
func nextStepLine(w io.Writer, label, cmd string) {
	if colorSupported(w) {
		_, _ = fmt.Fprintf(w, "  %s↳%s %s%s\n", ansiCyan, ansiReset,
			alignText(ansiDim+label+ansiReset, 20), ansiBold+ansiBrightCyan+cmd+ansiReset)
		return
	}
	_, _ = fmt.Fprintf(w, "  %-20s%s\n", label, cmd)
}

// infoMark leads a line that reports a state rather than a change: a cyan ℹ
// at a colour terminal, the plain "•" anywhere else.
func infoMark(w io.Writer) string {
	if colorSupported(w) {
		return ansiCyan + "ℹ" + ansiReset
	}
	return "•"
}

// warnTitle is a bracketed mode label such as [DRY RUN], yellow and bold at a
// colour terminal and unchanged anywhere else.
func warnTitle(w io.Writer, s string) string {
	if colorSupported(w) {
		return ansiBold + ansiYellow + s + ansiReset
	}
	return s
}
