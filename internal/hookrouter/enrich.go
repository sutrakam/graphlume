package hookrouter

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/untrusted"
)

// Hook modes (pipeline.toml hook_mode). Neither denies a call for what the
// index knows: the only denies are the guards that keep a session from acting
// on what it has not seen (the Write interlock) or must not see (teeRead).
const (
	// ModeDeny, the default: a whole-file Read of a long indexed file runs
	// narrowed to its first lines, with its outline. The name is the one the
	// setting has had since a Grep was answered with a deny; it is kept so
	// that a pipeline.toml written then still loads.
	ModeDeny = "deny"
	// ModeEnrich: every call runs as asked, and the answer is added to what
	// the agent sees. A Read is not narrowed, and a Glob for an indexed name
	// is answered too.
	ModeEnrich = "enrich"
)

const (
	// EnrichDeadline bounds an enriched decision; past it the call goes
	// through unanswered.
	EnrichDeadline = 2 * time.Second
	// MaxEnrich bounds the context added to one call, in bytes.
	MaxEnrich = 4 << 10

	cutMark = "[answer cut at its size limit]\n"
)

func (r *Router) enriching() bool { return r.Config.HookMode == ModeEnrich }

func (r *Router) enrichTimeout() time.Duration {
	if r.EnrichTimeout > 0 {
		return r.EnrichTimeout
	}
	return EnrichDeadline
}

// added is text as context added to a call that runs.
func added(text string) *Output {
	return &Output{Specific{Event: Event, Context: text}}
}

// SearchCounter is the optional part of a SessionLedger that counts the
// session's searches since its last GraphLume call.
type SearchCounter interface {
	SearchesSinceGraph(ctx context.Context, session string) int
}

// SearchExplainer is the optional part of a SessionLedger that knows whether
// an answer to a search already told the session what such an answer is, and
// the session still has it.
type SearchExplainer interface {
	SearchExplained(ctx context.Context, session string) bool
}

// nudgeAt reports the searches after which the agent is reminded: the 3rd,
// 6th, 12th, 24th and so on.
func nudgeAt(n int) bool {
	if n < 3 || n%3 != 0 {
		return false
	}
	k := n / 3
	return k&(k-1) == 0
}

// finishEnrich bounds the context added to a call and, when it is a search
// the schedule picks, leads it with a reminder. A reminder never goes out
// alone: only on output that was being added anyway.
func (r *Router) finishEnrich(ctx context.Context, in Input, out *Output, search bool) *Output {
	text := out.Hook.Context
	if text == "" {
		return out
	}
	nudge := ""
	if search && in.SessionID != "" {
		if l := r.ledger(ctx); l != nil {
			if sc, ok := l.(SearchCounter); ok {
				if n := sc.SearchesSinceGraph(ctx, in.SessionID) + 1; nudgeAt(n) {
					nudge = fmt.Sprintf("GraphLume: %d searches so far this session without a graphlume call. "+
						"`context` (a task in plain English) and `symbol` answer from the index in one call.\n", n)
				}
			}
		}
	}
	out.Hook.Context = nudge + capContext(text, MaxEnrich-len(nudge))
	return out
}

// capContext cuts s at a line end to fit n bytes, marking the cut.
func capContext(s string, n int) string {
	if len(s) <= n {
		return s
	}
	room := n - len(cutMark)
	cut := strings.LastIndexByte(s[:max(room, 0)], '\n') + 1
	return s[:cut] + cutMark
}

// enrichOutline is the outline of a Read that is going ahead: its heading
// says so, and the definitions follow under their evidence marker.
func enrichOutline(f *hookindex.File) string {
	body, shown := outlineBody(f, maxReason-400)
	if shown < len(f.Symbols) {
		body += fmt.Sprintf("[%d more definitions, from line %d]\n", len(f.Symbols)-shown, f.Symbols[shown].Start)
	}
	return fmt.Sprintf("GraphLume: %s has %d lines; its definitions and their lines, for reading on with offset and limit next time.\n",
		oneLine(f.Path, 300), f.Lines) + evidence + body
}

var globStem = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{2,127}`)

// glob answers a file search whose last path part starts with one indexed
// name (**/ChargeCard*.go) with that name's definitions. It is only ever an
// addition: the search runs.
func (r *Router) glob(ctx context.Context, in Input, pattern string) *Output {
	if !r.enriching() || !r.Config.GrepGuard {
		return nil
	}
	base := globStem.FindString(filepath.Base(pattern))
	if base == "" {
		return nil
	}
	ix := r.index(ctx)
	if ix == nil {
		return nil
	}
	syms, total, err := ix.Lookup(ctx, base, maxDefinitions, maxCallers)
	if err != nil || len(syms) == 0 {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "GraphLume: %s is an indexed definition; the file search runs as asked, and this is where the name is defined.\n", base)
	b.WriteString(evidence)
	for _, s := range syms {
		b.WriteString(untrusted.Text(fmt.Sprintf("%s:%d  %s %s (to line %d)\n", oneLine(s.Path, 300), s.Start, oneLine(s.Kind, 40), oneLine(s.Name, 160), s.End)))
	}
	if n := total - len(syms); n > 0 {
		fmt.Fprintf(&b, "and %d more definitions of this name\n", n)
	}
	return added(b.String())
}

// Access is how a Bash command touches the repository.
const (
	AccessRead  = "read"
	AccessWrite = "write"
)

// readOnlyPrograms never change files or state when run as written.
var readOnlyPrograms = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "ag": true, "fd": true, "ls": true, "cat": true,
	"head": true, "tail": true, "wc": true, "pwd": true, "which": true, "stat": true, "file": true, "tree": true, "diff": true, "sort": true,
	"uniq": true, "cut": true, "bat": true, "echo": true, "printf": true, "jq": true, "du": true, "df": true, "cd": true, "date": true}

// readOnlyGit are the git subcommands that only look.
var readOnlyGit = map[string]bool{"status": true, "log": true, "diff": true, "show": true, "grep": true, "blame": true, "ls-files": true,
	"rev-parse": true, "describe": true, "shortlog": true, "ls-tree": true, "cat-file": true}

var segmentSplit = regexp.MustCompile(`&&|\|\||[|;\n]`)

// BashAccess classifies a command as AccessRead only when every part of it is
// a program that only looks, with no redirection, substitution or in-place
// flag; anything it cannot tell is AccessWrite.
func BashAccess(cmd string) string {
	if strings.TrimSpace(cmd) == "" || len(cmd) > maxCommand || strings.ContainsAny(cmd, ">`") || strings.Contains(cmd, "$(") ||
		strings.Contains(cmd, "<(") || strings.Contains(strings.ReplaceAll(cmd, "&&", ""), "&") {
		return AccessWrite
	}
	for _, seg := range segmentSplit.Split(cmd, -1) {
		f := strings.Fields(seg)
		if len(f) == 0 {
			continue
		}
		name := filepath.Base(f[0])
		switch {
		case name == "git":
			if len(f) < 2 || !readOnlyGit[f[1]] {
				return AccessWrite
			}
		case name == "find":
			for _, a := range f[1:] {
				if a == "-delete" || a == "-exec" || a == "-execdir" || a == "-ok" || a == "-fprint" {
					return AccessWrite
				}
			}
		case !readOnlyPrograms[name]:
			return AccessWrite
		}
	}
	return AccessRead
}

// BashSearch reports a read-only command that looks for text or files.
func BashSearch(cmd string) bool {
	if BashAccess(cmd) != AccessRead {
		return false
	}
	f := strings.Fields(cmd)
	if len(f) == 0 {
		return false
	}
	switch filepath.Base(f[0]) {
	case "grep", "egrep", "fgrep", "rg", "ag", "fd", "find":
		return true
	case "git":
		return len(f) > 1 && f[1] == "grep"
	}
	return false
}

// ReadCoverageNote is what a PostToolUse hook adds to a Read of a file the
// index parsed only in part, or nil.
func ReadCoverageNote(in PostInput, parseStatus string) *PostOutput {
	if in.ToolName != "Read" || parseStatus != "partial" {
		return nil
	}
	p, _ := in.ToolInput["file_path"].(string)
	return &PostOutput{Hook: PostSpecific{Event: PostEvent, Context: fmt.Sprintf(
		"GraphLume: %s was only partly parsed, so the index may lack some of its definitions and calls. "+
			"Trust what you read here over an empty or short GraphLume answer for this file.", oneLine(p, 300))}}
}

// PostOutput is what a PostToolUse hook answers; nothing is written when it
// has nothing to add.
type PostOutput struct {
	Hook PostSpecific `json:"hookSpecificOutput"`
}

// PostSpecific is the PostToolUse part of a PostOutput.
type PostSpecific struct {
	Event   string `json:"hookEventName"`
	Context string `json:"additionalContext,omitempty"`
	// Output replaces a built-in tool's result, in the shape the tool gave it.
	Output json.RawMessage `json:"updatedToolOutput,omitempty"`
}

// Encode is o as one line of JSON.
func (o *PostOutput) Encode() ([]byte, error) { return encodeLine(o) }

// MovesHead reports a Bash command with a git commit, merge or rebase in it:
// what can leave the index behind the commit HEAD names. A name later in an
// argument ("echo git commit") does not count.
func MovesHead(cmd string) bool {
	if len(cmd) > maxCommand {
		return false
	}
	for _, seg := range segmentSplit.Split(cmd, -1) {
		f := strings.Fields(seg)
		for len(f) > 0 && assignment(f[0]) {
			f = f[1:]
		}
		if len(f) == 0 || filepath.Base(f[0]) != "git" {
			continue
		}
		f = f[1:]
		for len(f) > 0 && strings.HasPrefix(f[0], "-") {
			if (f[0] == "-C" || f[0] == "-c") && len(f) > 1 {
				f = f[1:] // its value
			}
			f = f[1:]
		}
		if len(f) > 0 && (f[0] == "commit" || f[0] == "merge" || f[0] == "rebase") {
			return true
		}
	}
	return false
}
