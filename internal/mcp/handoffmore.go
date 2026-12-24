package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/sandbox"
	"github.com/sutrakam/graphlume/internal/tee"
)

// What else the next session starts from: the last command that failed, and
// what was written down about the code that changed. Both are named and
// counted, never quoted: a log and a note are other people's words.

const (
	// handoffLogAge is how recent a failing log must be to be handed off.
	handoffLogAge = 24 * time.Hour
	// handoffMaxNotes bounds the notes named.
	handoffMaxNotes = 8
	// handoffRecentNotes is how many of the newest notes are named beside
	// those about the changed files.
	handoffRecentNotes = 3
)

// HandoffOutput is a command's kept output that reports a failure.
type HandoffOutput struct {
	SandboxID string `json:"sandbox_id"`
	At        string `json:"at"`
	// FailureLines is how many of its lines name a failure.
	FailureLines int `json:"failure_lines"`
}

// HandoffNote is a note the next session should read.
type HandoffNote struct {
	ID      int64  `json:"id"`
	Type    string `json:"type"`
	Subject string `json:"subject"`
	State   string `json:"state"`
}

// handoffFailure finds the newest command output kept in the last day that
// reports a failure. A later command that passed is not looked for: its output
// is not kept.
func (s *Server) handoffFailure(now time.Time) *HandoffOutput {
	if !s.keepsOutputs() {
		return nil
	}
	root := s.deps.Config.RepoRoot
	kept, err := tee.ListKept(root)
	if err != nil {
		return nil
	}
	for _, k := range kept {
		if tee.IsAnswer(k.ID) {
			continue
		}
		if now.Sub(k.At) > handoffLogAge {
			return nil
		}
		text, err := tee.ReadKept(root, k.ID)
		if err != nil {
			return nil
		}
		if n := sandbox.Failures(text); n > 0 {
			return &HandoffOutput{SandboxID: k.ID, At: k.At.UTC().Format(time.RFC3339), FailureLines: n}
		}
		return nil
	}
	return nil
}

// handoffNotes lists the notes about the changed files, then the newest ones.
func (s *Server) handoffNotes(ctx context.Context, runID int64, touched []string) []HandoffNote {
	var out []HandoffNote
	seen := map[int64]bool{}
	add := func(notes []registry.AgentNote, most int) {
		for _, n := range notes {
			if most == 0 || len(out) == handoffMaxNotes {
				return
			}
			if seen[n.ID] || !inPathScope(s.deps.PathScope, notePath(n)) {
				continue
			}
			seen[n.ID] = true
			most--
			out = append(out, HandoffNote{ID: n.ID, Type: n.Kind, Subject: noteSubject(n), State: n.State})
		}
	}
	for _, p := range touched {
		if notes, err := s.deps.Registry.AgentNotesInFile(ctx, runID, p); err == nil {
			add(notes, handoffMaxNotes)
		}
	}
	if notes, _, err := s.deps.Registry.SearchAgentNotes(ctx, runID, registry.NoteSearch{Limit: handoffMaxNotes + handoffRecentNotes}); err == nil {
		add(notes, handoffRecentNotes)
	}
	return out
}

// moreSections are the capsule's sections for both. Without anything to say
// they are left out: most sessions have neither, and a heading costs tokens.
func (c *HandoffCapsule) moreSections() []handoffSection {
	var out []handoffSection
	if f := c.LastFailure; f != nil {
		out = append(out, handoffSection{key: "last_failure", title: "Last failing output", lines: []string{fmt.Sprintf(
			"kept %s, %s naming a failure; read it with sandbox_query, sandbox_id %s", f.At, pluralCount(f.FailureLines, "line"), f.SandboxID)}})
	}
	if len(c.AgentNotes) > 0 {
		sec := handoffSection{key: "agent_notes", title: "Notes to read (memory_search, name: the number)"}
		for _, n := range c.AgentNotes {
			sec.lines = append(sec.lines, strings.TrimSpace(fmt.Sprintf("#%d %s about %s (%s)", n.ID, n.Type, n.Subject, n.State)))
		}
		out = append(out, sec)
	}
	return out
}
