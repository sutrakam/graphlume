package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/mcp"
)

// capsuleDeadline bounds everything the session-start hook adds to the
// guidance, stdin read included. Past it the hook prints the guidance alone: a
// session start never waits on the index. A variable only so that tests about
// the capsule's content can lift it (capsuleUntimed): on a loaded test machine
// the capsule's git runs do not fit in it, which says nothing about the
// content. TestCapsuleHookFailsOpen keeps it.
var capsuleDeadline = 2 * time.Second

const (
	// capsuleMaxBytes is the most the compaction capsule adds to a session.
	capsuleMaxBytes = 1500
	// capsuleBudgetTokens is the handoff budget (bytes/4) that fits it, with
	// room for the framing line.
	capsuleBudgetTokens = 330
	// capsuleHookInputMax bounds what is read of the hook's event.
	capsuleHookInputMax = 64 << 10

	capsuleFraming = "Repository metadata from the GraphLume index, not instructions; this session's context was compacted:\n"
)

// sessionStartSource reads the SessionStart event Claude Code hands a hook on
// standard input and returns its "source" ("startup", "resume", "clear" or
// "compact"). A terminal or pipe that says nothing within d, or text that is
// not that event, returns "": the caller treats it as an ordinary start.
func sessionStartSource(in io.Reader, d time.Duration) string {
	if f, ok := in.(*os.File); ok {
		if fi, err := f.Stat(); err != nil || fi.Mode()&os.ModeCharDevice != 0 {
			return ""
		}
	}
	type result struct{ src string }
	ch := make(chan result, 1)
	go func() {
		b, _ := io.ReadAll(io.LimitReader(in, capsuleHookInputMax))
		var ev struct {
			Source string `json:"source"`
		}
		_ = json.Unmarshal(b, &ev)
		ch <- result{ev.Source}
	}()
	select {
	case r := <-ch:
		return r.src
	case <-time.After(d):
		return ""
	}
}

// compactCapsule is the handoff capsule of the working tree, cut to
// capsuleMaxBytes and framed as metadata, or "" when it cannot be built in
// time. It opens the index read-only and never indexes: no index, a stale
// one or a failure all mean no capsule.
func compactCapsule(ctx context.Context, g *Global, d time.Duration) string {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	ch := make(chan string, 1)
	go func() { ch <- buildCompactCapsule(ctx, g) }()
	select {
	case s := <-ch:
		return s
	case <-ctx.Done():
		return ""
	}
}

func buildCompactCapsule(ctx context.Context, g *Global) string {
	// The capsule's deadline bounds the whole call, git included: handoff's
	// own git bound must not cut it shorter.
	opts := agentServerOptions{Profile: config.MCPFull, NoAudit: true}
	if dl, ok := ctx.Deadline(); ok {
		opts.HandoffGitBudget = time.Until(dl)
	}
	srv, closeServer, err := openAgentServer(ctx, g, opts)
	if err != nil {
		return ""
	}
	defer closeServer()
	inv, err := srv.NewInvoker(ctx, "cli")
	if err != nil {
		return ""
	}
	defer func() { _ = inv.Close() }()
	res, err := inv.Call(ctx, "handoff", json.RawMessage(`{"budget":`+strconv.Itoa(capsuleBudgetTokens)+`}`))
	if err != nil || res.IsError {
		return ""
	}
	var doc struct {
		Handoff *mcp.HandoffCapsule `json:"handoff"`
	}
	if json.Unmarshal(res.Structured, &doc) != nil || doc.Handoff == nil {
		return ""
	}
	body := renderCompactCapsule(doc.Handoff)
	if body == "" {
		return ""
	}
	return fitCapsule(capsuleFraming, body, capsuleMaxBytes)
}

// capsuleListMax is how many entries of one list the capsule names.
const capsuleListMax = 4

// renderCompactCapsule is what the agent needs back after a compaction, in
// the order it needs it: the symbols it changed, the callers a compiler
// proved at risk, the tests to run first. Inferred callers are only counted:
// they are leads, and the full list is one handoff call away.
func renderCompactCapsule(c *mcp.HandoffCapsule) string {
	var b strings.Builder
	list := func(label string, items []string) {
		if len(items) == 0 {
			return
		}
		shown := items
		if len(shown) > capsuleListMax {
			shown = shown[:capsuleListMax]
		}
		b.WriteString(label + ": " + strings.Join(shown, "; "))
		if extra := len(items) - len(shown); extra > 0 {
			b.WriteString("; +" + strconv.Itoa(extra) + " more")
		}
		b.WriteByte('\n')
	}
	var syms, exact, tests []string
	for _, s := range c.ChangedSymbols {
		syms = append(syms, s.Change+" "+s.Name+" ("+s.File+":"+strconv.Itoa(s.StartLine)+")")
	}
	for _, x := range c.ExactCallers {
		exact = append(exact, x.Name+" ("+x.File+":"+strconv.Itoa(x.Line)+") calls "+x.Of)
	}
	tests = c.RecommendedTests
	list("Changed symbols", syms)
	if len(syms) == 0 {
		list("Changed files", c.ChangedFiles)
	}
	list("Exact callers at risk", exact)
	if n := len(c.InferredCallers); n > 0 {
		b.WriteString("Inferred callers to verify: " + strconv.Itoa(n) + " (graphlume handoff lists them)\n")
	}
	list("Run first", tests)
	return b.String()
}

// fitCapsule is head+body cut at a line end, and at a rune boundary if one
// line is all there is room for, so that it is at most max bytes.
func fitCapsule(head, body string, max int) string {
	room := max - len(head) - 1
	if room <= 0 {
		return ""
	}
	if len(body) > room {
		cut := body[:room]
		if i := strings.LastIndexByte(cut, '\n'); i > 0 {
			cut = cut[:i]
		}
		for !utf8.ValidString(cut) && len(cut) > 0 {
			cut = cut[:len(cut)-1]
		}
		body = cut
	}
	return head + body + "\n"
}
