package cli

import (
	"fmt"
	"html"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/download"
	devmcp "github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// THE USAGE CARD.
//
// `graphlume stats --card` is the audit summary cut down to what fits in a
// screenshot, plus the one figure only the network ledger has: how many
// requests GraphLume itself sent. Every number on it is one GraphLume
// observed. It is not a saving and never says it is one: the one agent
// benchmark found no token advantage (usage.go), so a card that subtracted
// the answers from the files they named would be a claim nothing supports.
// It says nothing either about what the agent sends to its model, which
// GraphLume cannot see.
//
// The card holds no time but the log's own, no local path, and its rows in
// the summary's fixed order, so one log and one ledger give the same bytes
// every time.

// cardLedgerName is how the card names the ledger: by its place under the
// home directory, never by an absolute path that would put a user name in a
// screenshot.
const cardLedgerName = "~/.graphlume/" + download.LedgerFile

// cardMaxTools bounds the per-tool rows; the rest are summed in one line.
const cardMaxTools = 10

// cardWidth is the width the card's text is wrapped and ruled at.
const cardWidth = 64

// statsCard is what the card shows, and its --json form.
type statsCard struct {
	// Log is the audit log's file name, without its directory.
	Log string `json:"log"`
	// Window says which calls and requests are counted.
	Window string `json:"window"`
	First  string `json:"first,omitempty"`
	Last   string `json:"last,omitempty"`

	Calls        int64   `json:"calls"`
	Failures     int64   `json:"failures"`
	FailureRate  float64 `json:"failure_rate"`
	Sessions     int64   `json:"sessions"`
	ClientGroups int64   `json:"client_groups,omitempty"`

	ResultBytes           int64  `json:"result_bytes"`
	EstimatedResultTokens int64  `json:"estimated_result_tokens"`
	TokenEstimate         string `json:"token_estimate"`

	Loops          int64 `json:"loops"`
	FailureStreaks int64 `json:"failure_streaks"`

	CitedFiles *cardCitedFiles `json:"cited_files,omitempty"`
	Tools      []cardTool      `json:"tools"`
	Network    cardNetwork     `json:"network"`
}

// cardCitedFiles is the size of the files the answers named. Its meaning
// travels with it, for the same reason as devmcp.CitedFiles.
type cardCitedFiles struct {
	Files   int64  `json:"files"`
	Bytes   int64  `json:"bytes"`
	Meaning string `json:"meaning"`
}

type cardTool struct {
	Name     string `json:"name"`
	Calls    int64  `json:"calls"`
	Failures int64  `json:"failures"`
}

// cardNetwork is the requests GraphLume sent in the window.
type cardNetwork struct {
	Requests int64                   `json:"requests"`
	Hosts    []download.HostRequests `json:"hosts"`
	// Recorded is whether the ledger exists; Known is false only when there
	// is no home directory to keep one in, and Requests then means nothing.
	Recorded bool   `json:"recorded"`
	Known    bool   `json:"known"`
	Ledger   string `json:"ledger"`
	Meaning  string `json:"meaning"`
}

const (
	cardCitedMeaning = "size when indexed of the indexed files the answers named, each counted once per session " +
		"and again in every 'graphlume tool call'; an upper bound on reading those files whole, not a measure of anything avoided"
	cardNetworkMeaning = "HTTP requests GraphLume itself sent, redirects and retries included, as its download path " +
		"recorded them before sending; a program it starts that fetches for itself (gh, or a package manager " +
		"installing an indexer) counts once per run, not per request, and nothing the agent sends is counted"
)

// buildStatsCard reduces a summary and a ledger count to the card.
func buildStatsCard(logName, window string, sum devmcp.AuditSummary, net download.Requests, netKnown bool) statsCard {
	c := statsCard{
		Log: logName, Window: window, First: sum.First, Last: sum.Last,
		Calls: sum.Calls, Failures: sum.Failures, FailureRate: sum.FailureRate,
		Sessions: sum.SessionCount, ClientGroups: sum.ClientGroups,
		ResultBytes: sum.ResultBytes, EstimatedResultTokens: sum.EstimatedResultTokens,
		TokenEstimate: sum.TokenEstimate,
		Loops:         sum.LoopCount, FailureStreaks: sum.FailureStreakCount,
		Tools: make([]cardTool, 0, len(sum.Tools)),
		Network: cardNetwork{
			Requests: net.Total, Hosts: net.Hosts, Recorded: net.Recorded, Known: netKnown,
			Ledger: cardLedgerName, Meaning: cardNetworkMeaning,
		},
	}
	if c.Network.Hosts == nil {
		c.Network.Hosts = []download.HostRequests{}
	}
	if sum.CitedFiles != nil {
		c.CitedFiles = &cardCitedFiles{Files: sum.CitedFiles.Files, Bytes: sum.CitedFiles.Bytes, Meaning: cardCitedMeaning}
	}
	for _, t := range sum.Tools {
		c.Tools = append(c.Tools, cardTool{Name: t.Name, Calls: t.Calls, Failures: t.ToolErrors + t.ProtocolErrors})
	}
	return c
}

// cardWindow names the window the flags chose.
func cardWindow(days int, since, until time.Time) string {
	switch {
	case days > 0:
		return fmt.Sprintf("the last %d day(s)", days)
	case !since.IsZero() && !until.IsZero():
		return "from " + since.Format(time.RFC3339) + " to before " + until.Format(time.RFC3339)
	case !since.IsZero():
		return "from " + since.Format(time.RFC3339)
	case !until.IsZero():
		return "before " + until.Format(time.RFC3339)
	}
	return "the whole log"
}

// cardLogName is the log's file name alone.
func cardLogName(path string) string {
	if path == "standard input" {
		return path
	}
	return filepath.Base(path)
}

func (c statsCard) networkValue() string {
	if !c.Network.Known {
		return "not known: no home directory for the ledger"
	}
	return humanCount(c.Network.Requests) + " made by GraphLume itself"
}

func (c statsCard) citedValue() string {
	if c.CitedFiles == nil {
		return "not in this log"
	}
	return humanCount(c.CitedFiles.Files) + ", " + humanCount(c.CitedFiles.Bytes) + " bytes when indexed (an upper bound)"
}

// renderStatsCard writes the card as text.
func renderStatsCard(out io.Writer, c statsCard) {
	rule := strings.Repeat("-", cardWidth)
	fmt.Fprintf(out, "GraphLume usage card: %s\n", c.Log)
	if c.Calls > 0 {
		fmt.Fprintf(out, "Window: %s (calls from %s to %s)\n", c.Window, c.First, c.Last)
	} else {
		fmt.Fprintf(out, "Window: %s\n", c.Window)
	}
	fmt.Fprintln(out, rule)
	row := func(label, value string) { fmt.Fprintf(out, "%-21s %s\n", label, value) }
	if c.Calls == 0 {
		fmt.Fprintln(out, "No tool calls recorded in this window.")
	} else {
		sessions := humanCount(c.Sessions) + " session(s)"
		if c.ClientGroups > 0 {
			sessions += fmt.Sprintf(", %s of them per client", humanCount(c.ClientGroups))
		}
		row("Tool calls", humanCount(c.Calls)+" in "+sessions)
		row("Failed", humanCount(c.Failures)+" ("+percent(c.FailureRate)+")")
		row("Answer bytes", humanCount(c.ResultBytes))
		row("Est. answer tokens", humanCount(c.EstimatedResultTokens)+" (an estimate: bytes / 4, rounded up)")
		row("Loops caught", humanCount(c.Loops)+" (the same call 3 times in 5 minutes)")
		row("Failure streaks", humanCount(c.FailureStreaks)+" (3 failed or empty answers in a row)")
		row("Files answers named", c.citedValue())
	}
	row("Network requests", c.networkValue())
	for _, h := range c.Network.Hosts {
		row("", fmt.Sprintf("%s %s", h.Host, humanCount(h.Requests)))
	}

	if len(c.Tools) > 0 {
		fmt.Fprintln(out, rule)
		width := len("CALLS PER TOOL")
		for i, t := range c.Tools {
			if i < cardMaxTools && len(t.Name) > width {
				width = len(t.Name)
			}
		}
		fmt.Fprintf(out, "%-*s  %7s  %7s\n", width, "CALLS PER TOOL", "CALLS", "FAILED")
		var restTools, restCalls, restFailed int64
		for i, t := range c.Tools {
			if i >= cardMaxTools {
				restTools++
				restCalls += t.Calls
				restFailed += t.Failures
				continue
			}
			fmt.Fprintf(out, "%-*s  %7s  %7s\n", width, t.Name, humanCount(t.Calls), humanCount(t.Failures))
		}
		if restTools > 0 {
			fmt.Fprintf(out, "%-*s  %7s  %7s\n", width, fmt.Sprintf("(%d more)", restTools), humanCount(restCalls), humanCount(restFailed))
		}
	}

	fmt.Fprintln(out, rule)
	fmt.Fprintln(out, wrapText("Usage GraphLume observed. No saving is claimed: no measurement supports one. "+
		"Token figures are estimates. Files named is the size of the indexed files the answers pointed at, "+
		"an upper bound on reading them whole; each 'graphlume tool call' counts them again. "+
		"Network requests are counted where GraphLume sends them ("+cardLedgerName+"); gh and the package "+
		"managers it runs count once per run, and nothing here describes what the agent sends.", cardWidth))
}

// renderStatsCardSVG writes the card as one self-contained SVG: no fonts,
// images, links or scripts, and only escaped text from the log.
func renderStatsCardSVG(c statsCard) []byte {
	type line struct{ label, value string }
	var rows []line
	if c.Calls == 0 {
		rows = append(rows, line{"Tool calls", "none recorded"})
	} else {
		rows = append(rows,
			line{"Calls from", c.First + " to " + c.Last},
			line{"Tool calls", humanCount(c.Calls) + " in " + humanCount(c.Sessions) + " session(s)"},
			line{"Failed", humanCount(c.Failures) + " (" + percent(c.FailureRate) + ")"},
			line{"Answer bytes", humanCount(c.ResultBytes)},
			line{"Est. answer tokens", humanCount(c.EstimatedResultTokens) + " (estimate: bytes / 4)"},
			line{"Loops caught", humanCount(c.Loops)},
			line{"Failure streaks", humanCount(c.FailureStreaks)},
			line{"Files answers named", c.citedValue()},
		)
	}
	rows = append(rows, line{"Network requests", c.networkValue()})

	footer := []string{
		"Usage GraphLume observed; no saving is claimed.",
		"Token figures are an estimate; files named are an upper bound.",
	}
	const (
		width    = 640
		top      = 64
		step     = 24
		labelX   = 20
		valueX   = 210
		footStep = 18
	)
	height := top + step*len(rows) + footStep*len(footer) + 12
	var b strings.Builder
	esc := html.EscapeString
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" role="img" aria-label="GraphLume usage card">`+"\n",
		width, height, width, height)
	fmt.Fprintf(&b, "<title>GraphLume usage card: %s</title>\n", esc(c.Log))
	fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%d" height="%d" rx="8" fill="#ffffff" stroke="#d0d7de"/>`+"\n", width-1, height-1)
	b.WriteString(`<g font-family="ui-monospace, SFMono-Regular, Menlo, Consolas, monospace" font-size="13" fill="#1f2328">` + "\n")
	fmt.Fprintf(&b, `<text x="%d" y="28" font-size="16" font-weight="bold">GraphLume usage</text>`+"\n", labelX)
	fmt.Fprintf(&b, `<text x="%d" y="48" fill="#59636e">%s</text>`+"\n", labelX, esc(c.Window))
	for i, r := range rows {
		y := top + step*i + 8
		fmt.Fprintf(&b, `<text x="%d" y="%d" fill="#59636e">%s</text><text x="%d" y="%d">%s</text>`+"\n",
			labelX, y, esc(r.label), valueX, y, esc(r.value))
	}
	for i, f := range footer {
		y := top + step*len(rows) + footStep*i + 8
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="11" fill="#59636e">%s</text>`+"\n", labelX, y, esc(f))
	}
	b.WriteString("</g>\n</svg>\n")
	return []byte(b.String())
}
