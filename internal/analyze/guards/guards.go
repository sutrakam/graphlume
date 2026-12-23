// Package guards answers "under what condition does this line run?" for one
// call site, from the site up to the boundary of its function.
//
// The answer is built at query time from source text, not stored. The
// conditions are the ones a reader would collect by looking upward: the
// enclosing if / else-if / else, switch case, loop condition and catch
// clause, a ternary or && / || on the call's own line, and earlier early
// exits in the same function (`if (c) return` means the lines after it run
// only when c is false). Labels come back outermost first.
//
// The scan is structural but text-based (comments and string contents are
// masked, braces or indentation give the blocks), so it works without a
// grammar and never fails on a file that does not compile. A construct it
// cannot read is left out, never guessed: a missing label means "not known",
// not "unconditional". A Cache keeps one parsed form per file, keyed by the
// content, so a query over many call sites in one file scans it once.
package guards

import (
	"crypto/sha256"
	"strings"
	"sync"
)

// Labels returns the conditions that guard the code at line:col (both
// 1-based; col 0 means the first non-blank column of the line), outermost
// first. lang is a GraphLume language name; Python is read by indentation,
// every other language as brace-delimited. The result is empty when the site
// is unconditional within its function.
func Labels(lang string, src []byte, line, col int) []string {
	return parseFile(lang, src).labels(line, col)
}

// A Cache holds one parsed form per file.
type Cache struct {
	mu     sync.Mutex
	max    int
	m      map[string]*cached
	parses int
}

type cached struct {
	sum [sha256.Size]byte
	f   *file
}

// NewCache returns a cache that keeps at most max files (at least 1).
func NewCache(max int) *Cache {
	if max < 1 {
		max = 1
	}
	return &Cache{max: max, m: map[string]*cached{}}
}

// Parses reports how many times a file was actually scanned.
func (c *Cache) Parses() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.parses
}

// Labels is guards.Labels with the parse of path reused while its content is
// unchanged.
func (c *Cache) Labels(path, lang string, src []byte, line, col int) []string {
	sum := sha256.Sum256(src)
	key := path + "\x00" + lang
	c.mu.Lock()
	e, ok := c.m[key]
	if !ok || e.sum != sum {
		if !ok && len(c.m) >= c.max {
			for k := range c.m {
				delete(c.m, k)
				break
			}
		}
		e = &cached{sum: sum, f: parseFile(lang, src)}
		c.m[key] = e
		c.parses++
	}
	f := e.f
	c.mu.Unlock()
	return f.labels(line, col)
}

// Format joins labels into one `when:` phrase.
func Format(labels []string) string {
	return strings.Join(labels, " and ")
}

type file struct {
	py     *pyFile
	braces *braceFile
}

func parseFile(lang string, src []byte) *file {
	if lang == "python" {
		return &file{py: parsePy(src)}
	}
	return &file{braces: parseBraces(src, lang)}
}

func (f *file) labels(line, col int) []string {
	if f.py != nil {
		return f.py.labels(line, col)
	}
	return f.braces.labels(line, col)
}

func neg(c string) string { return "not (" + c + ")" }
