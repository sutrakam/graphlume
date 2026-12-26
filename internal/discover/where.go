package discover

import (
	"hash/fnv"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Source is one way text reached the agent.
type Source struct {
	Kind   string `json:"kind"`
	Calls  int64  `json:"calls"`
	Tokens int64  `json:"result_tokens"`
}

// The kinds of Source. A call is one of them, the first that fits.
const (
	fromPrintedCode = "source files printed by a shell command"
	fromChain       = "shell commands in a chain, a pipe or a script"
	fromCommand     = "single shell commands"
	fromRead        = "Read"
	fromGrep        = "Grep"
)

// Text counts as repeated when a run of at least repeatLines lines, and
// repeatBytes bytes, came to the same agent in one of its last repeatWithin
// results: enough to be the same text and not a few common lines.
const (
	repeatLines  = 20
	repeatBytes  = 1 << 10
	repeatWithin = 200
	repeatKept   = 1 << 20 // lines remembered of one transcript
)

// printsCode is a program that prints a file as it is, given a source file.
var printsCode = relazy.New(`(?:^|[;&|(\n])\s*(?:cat|sed\s+-n|head|tail|nl|bat)\s[^|;&\n]*\.(?:go|tsx?|jsx?|mjs|py|java|kt|rs|rb|php|cs|vue|svelte|swift|scala|sql|c|h|cc|cpp|hpp|m|dart|ex|lua)\b`)

// lineNumber is what Read puts before each line.
var lineNumber = relazy.New(`^\s*\d+[\t→]`)

// shownLines is what one agent's transcript has shown so far, by line.
type shownLines struct {
	at     map[uint64]int
	result int
}

// where counts one result: how it came, and how much of it the agent had.
func (s *scan) where(c call, out string) {
	kind := c.tool
	switch c.tool {
	case "Bash":
		switch {
		case printsCode.MatchString(c.target):
			kind = fromPrintedCode
		case c.chained:
			kind = fromChain
		default:
			kind = fromCommand
		}
	case "Read":
		kind = fromRead
	case "Grep":
		kind = fromGrep
	}
	src := s.sources[kind]
	if src == nil {
		if s.sources == nil {
			s.sources = map[string]*Source{}
		}
		src = &Source{Kind: kind}
		s.sources[kind] = src
	}
	src.Calls++
	src.Tokens += int64(len(out))
	s.rep.Repeated += s.shown.add(out, c.tool == "Read")
}

// add is the bytes of out in runs the agent already had, and remembers out.
func (l *shownLines) add(out string, numbered bool) (repeated int64) {
	if l.at == nil || len(l.at) > repeatKept {
		l.at = map[uint64]int{}
	}
	l.result++
	run, size := 0, int64(0)
	end := func() {
		if run >= repeatLines && size >= repeatBytes {
			repeated += size
		}
		run, size = 0, 0
	}
	var keys []uint64
	for line := range strings.Lines(out) {
		text := strings.TrimRight(line, " \t\r\n")
		if numbered {
			text = text[len(lineNumber.FindString(text)):]
		}
		// A line too short to tell one text from another goes with the run.
		if len(text) < 4 {
			if run > 0 {
				run, size = run+1, size+int64(len(line))
			}
			continue
		}
		h := fnv.New64a()
		_, _ = h.Write([]byte(text))
		k := h.Sum64()
		keys = append(keys, k)
		if at, ok := l.at[k]; ok && l.result-at <= repeatWithin {
			run, size = run+1, size+int64(len(line))
			continue
		}
		end()
	}
	end()
	for _, k := range keys {
		l.at[k] = l.result
	}
	return repeated
}

// finishSources orders the sources, largest first, in tokens.
func (s *scan) finishSources() {
	s.rep.Repeated /= 4
	for _, src := range s.sources {
		src.Tokens /= 4
		s.rep.Sources = append(s.rep.Sources, *src)
	}
	sort.Slice(s.rep.Sources, func(i, j int) bool {
		a, b := s.rep.Sources[i], s.rep.Sources[j]
		return a.Tokens > b.Tokens || a.Tokens == b.Tokens && a.Kind < b.Kind
	})
}
