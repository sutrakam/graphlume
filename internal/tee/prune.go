package tee

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Logs are kept for MaxAge, no more than MaxLogs of them, and of those the
// latest that come to MaxBytes together; the last one is kept whatever its
// size, because the output just shown names it.
const (
	MaxAge   = 7 * 24 * time.Hour
	MaxLogs  = 50
	MaxBytes = 512 << 20
)

// logName is a log this package wrote. Nothing else in the directory is ever
// removed.
var logName = regexp.MustCompile(`^\d{8}-\d{6}-[0-9a-f]{8}(?:` + passedMark + `)?\.log$`)

// passedMark ends the name of the log of a command that succeeded, kept only
// because a part of its output was not shown.
const passedMark = "-ok"

// partialName is a spill file; one a day old was left by a process that died.
var partialName = regexp.MustCompile(`^\d+-[0-9a-z]+\.partial$`)

func (s *store) prune(now time.Time) {
	if s.err != nil {
		return
	}
	s.pruneDir(Dir, now)
	s.pruneDir(RawDir, now)
	s.pruneDir(AnswersDir, now)
}

// pruneDir applies the limits to one directory of logs.
func (s *store) pruneDir(dir string, now time.Time) {
	d, err := s.root.Open(filepath.FromSlash(dir))
	if err != nil {
		return
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return
	}
	type log struct {
		name string
		at   time.Time
		size int64
	}
	var logs []log
	remove := func(name string) { _ = s.root.Remove(filepath.FromSlash(dir + "/" + name)) }
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		switch {
		case strings.HasSuffix(e.Name(), partialSuffix) && partialName.MatchString(e.Name()):
			if now.Sub(fi.ModTime()) > 24*time.Hour {
				remove(e.Name())
			}
		case logName.MatchString(e.Name()), answerID.MatchString(strings.TrimSuffix(e.Name(), ".log")):
			logs = append(logs, log{e.Name(), fi.ModTime(), fi.Size()})
		}
	}
	// Newest first; within one instant by name, which begins with the time.
	sort.Slice(logs, func(i, j int) bool {
		if !logs[i].at.Equal(logs[j].at) {
			return logs[i].at.After(logs[j].at)
		}
		return logs[i].name > logs[j].name
	})
	total := int64(0)
	for i, l := range logs {
		total += l.size
		if i >= MaxLogs || now.Sub(l.at) > MaxAge || i > 0 && total > MaxBytes {
			remove(l.name)
		}
	}
}
