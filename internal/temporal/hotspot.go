package temporal

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// FileHotspot summarizes churn, reverts, and bugfixes for a file over WindowDays.
type FileHotspot struct {
	Path        string `json:"path"`
	Edits       int    `json:"edits"`
	Reverts     int    `json:"reverts"`
	Bugfixes    int    `json:"bugfixes"`
	Score       int    `json:"score"`
	LastSubject string `json:"last_subject,omitempty"`
	Advisory    string `json:"advisory,omitempty"`
}

// HotspotScore computes H(s) = edits + 3*reverts + 2*bugfixes.
func HotspotScore(edits, reverts, bugfixes int) int {
	return edits + 3*reverts + 2*bugfixes
}

var (
	revertRe = regexp.MustCompile(`(?i)\brevert\b`)
	bugfixRe = regexp.MustCompile(`(?i)\b(fix|bug|hotfix|patch|regression)\b`)
	emailRe  = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
)

func redactSubject(s string) string {
	s = emailRe.ReplaceAllString(s, "[redacted]")
	if len(s) > 120 {
		s = s[:120]
	}
	return strings.TrimSpace(s)
}

// AnalyzeGitHistory streams bounded git log history (default 30 days, max 5000 commits)
// and computes deterministic hotspot scores without exposing author emails.
func AnalyzeGitHistory(ctx context.Context, repoRoot string, windowDays, maxCommits int) ([]FileHotspot, error) {
	if windowDays <= 0 {
		windowDays = 30
	}
	if maxCommits <= 0 {
		maxCommits = 5000
	}
	since := time.Now().AddDate(0, 0, -windowDays).Format("2006-01-02")
	cmd := exec.CommandContext(ctx, "git", "-C", repoRoot, "log",
		"--since="+since,
		"-n", strconv.Itoa(maxCommits),
		"--name-only",
		"--pretty=format:COMMIT|%H|%s")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git log: %w", err)
	}
	return ParseGitLogOutput(string(out), windowDays), nil
}

// ParseGitLogOutput parses COMMIT|<sha>|<subject> followed by changed file paths.
func ParseGitLogOutput(raw string, windowDays int) []FileHotspot {
	byFile := make(map[string]*FileHotspot)
	var isRevert, isBugfix bool
	var curSubject string

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "COMMIT|") {
			parts := strings.SplitN(line, "|", 3)
			curSubject = ""
			if len(parts) == 3 {
				curSubject = redactSubject(parts[2])
			}
			isRevert = revertRe.MatchString(curSubject)
			isBugfix = bugfixRe.MatchString(curSubject)
			continue
		}
		p := filepath.ToSlash(line)
		hs := byFile[p]
		if hs == nil {
			hs = &FileHotspot{Path: p, LastSubject: curSubject}
			byFile[p] = hs
		}
		hs.Edits++
		if isRevert {
			hs.Reverts++
		}
		if isBugfix {
			hs.Bugfixes++
		}
	}

	out := make([]FileHotspot, 0, len(byFile))
	for _, hs := range byFile {
		hs.Score = HotspotScore(hs.Edits, hs.Reverts, hs.Bugfixes)
		if hs.Score >= 6 {
			hs.Advisory = fmt.Sprintf("Hotspot: %s (%d edits, %d reverts, %d bugfixes in %dd)",
				hs.Path, hs.Edits, hs.Reverts, hs.Bugfixes, windowDays)
		}
		out = append(out, *hs)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Path < out[j].Path
	})
	return out
}
