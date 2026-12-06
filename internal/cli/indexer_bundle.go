package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// The setup used to ask one question per language and per dependency. When
// two or more of the offers are things GraphLume installs itself (pinned,
// checksum-verified, kept in its own directory), they are asked as one, shown
// as a short table, and carried out under one progress display.
// Anything that changes the system (a package manager, a repository build, a
// container image) is still asked on its own.

// bundleable reports whether an offer can join the single question.
func (s *guidedSetup) bundleable(it indexer.SetupItem) bool {
	if it.Question == "" || s.declined[it.Key] || s.refusal(it) != "" {
		return false
	}
	switch it.Kind {
	case indexer.SetupIndexer:
		return it.Install != nil
	case indexer.SetupManagedNode:
		return true
	case indexer.SetupFetch:
		return len(it.Commands) > 0
	}
	return false
}

// bundleLabel is what a row of the table calls the offer.
func bundleLabel(it indexer.SetupItem) string {
	switch it.Kind {
	case indexer.SetupIndexer:
		return string(it.Install.Indexer) + " " + it.Install.Pin.Version
	case indexer.SetupManagedNode:
		return "Node.js " + indexer.ManagedNodeVersion + " (for the indexers)"
	case indexer.SetupFetch:
		return "Go toolchain and module dependencies"
	}
	return it.Question
}

// bundle offers everything GraphLume can set up itself as one decision and
// returns the keys it dealt with, so the walk does not ask about them again.
func (s *guidedSetup) bundle(items []indexer.SetupItem) map[string]bool {
	handled := map[string]bool{}
	if !s.interactive && !s.yes {
		return handled
	}
	var picked []indexer.SetupItem
	in := map[string]bool{}
	for _, it := range items {
		if !s.bundleable(it) {
			continue
		}
		if it.After != "" && !s.present[it.After] && !in[it.After] {
			continue
		}
		in[it.Key] = true
		picked = append(picked, it)
	}
	if len(picked) < 2 {
		return handled
	}
	for _, it := range picked {
		handled[it.Key] = true
	}

	ui := NewUI(s.out)
	s.printf("\n")
	ui.Header("Compiler proof for this repository")
	s.printf("  GraphLume can set these up itself. Each is a pinned release, checked against a recorded SHA-256,\n")
	s.printf("  kept in GraphLume's own folder; nothing is added to your PATH or installed system-wide.\n\n")
	width := 0
	for _, it := range picked {
		if n := len(bundleLabel(it)); n > width {
			width = n
		}
	}
	for _, it := range picked {
		size := it.Size
		if size == "" {
			size = "small"
		}
		s.printf("    %-10s %-*s  %s\n", it.Language, width, bundleLabel(it), ui.Dim(size))
	}
	s.printf("\n")

	if !s.yes {
		ok, answered := s.ask(fmt.Sprintf("Set up all %d now?", len(picked)), true)
		if !ok {
			if answered {
				for _, it := range picked {
					s.declined[it.Key] = true
					if s.configPath != "" {
						_ = config.RememberDeclined(s.configPath, it.Key)
					}
				}
			}
			s.printf("  Skipped. Those languages stay graded; graphlume indexers install sets them up later.\n")
			return handled
		}
	}

	s.runBundle(ui, picked)
	return handled
}

// runBundle carries the picked offers out one by one under a numbered
// progress line each, then says what happened.
func (s *guidedSetup) runBundle(ui *UI, picked []indexer.SetupItem) {
	type failure struct {
		it  indexer.SetupItem
		err error
	}
	var failed []failure
	began := time.Now()
	total := len(picked)
	s.printf("\n")
	for i, it := range picked {
		label := fmt.Sprintf("[%d/%d] %s", i+1, total, bundleLabel(it))
		if it.After != "" && !s.present[it.After] {
			ui.Warn("%s skipped: what it needs was not set up", label)
			failed = append(failed, failure{it, fmt.Errorf("needs %s first", it.After)})
			continue
		}
		stop := whileRunning(ui, "Installing "+label)
		t0 := time.Now()
		out := s.out
		s.out = io.Discard // the table above says it; only the result line shows
		err := s.carryOut(it)
		s.out = out
		stop()
		took := roundForPeople(time.Since(t0)).Round(time.Second)
		if err != nil {
			ui.Warn("%s failed: %v", label, err)
			failed = append(failed, failure{it, err})
			continue
		}
		s.present[it.Key] = true
		s.installed++
		ui.Success("%s %s", label, ui.Dim("("+took.String()+")"))
	}
	s.printf("\n")
	done := total - len(failed)
	if len(failed) == 0 {
		ui.Success("Compiler proof is set up: %d of %d, in %s", done, total, roundForPeople(time.Since(began)).Round(time.Second))
		return
	}
	ui.Warn("%d of %d set up; %d did not finish:", done, total, len(failed))
	for _, f := range failed {
		s.printf("    %s: %v\n", bundleLabel(f.it), f.err)
		if f.it.Manual != "" {
			s.printf("      %s\n", ui.Dim("by hand: "+strings.TrimSpace(f.it.Manual)))
		}
	}
}
