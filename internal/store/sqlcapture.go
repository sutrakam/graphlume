package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var (
	inListRe  = regexp.MustCompile(`\(\s*\?(?:\s*,\s*\?)+\s*\)`)
	commentRe = regexp.MustCompile(`(?m)--[^\n]*`)
)

// normalizeSQL strips line comments, collapses whitespace, and collapses every
// IN list of placeholders, so one query built for different list lengths is one
// entry.
func normalizeSQL(q string) string {
	q = commentRe.ReplaceAllString(q, "")
	return inListRe.ReplaceAllString(strings.Join(strings.Fields(q), " "), "(?)")
}

// sqlCapture records each distinct statement this process runs, by the
// function that ran it: every one in statements-<pid>.jsonl (the index audit's
// input, see indexaudit_test.go), and those with an INDEXED BY hint also in
// indexed-by-<pid>.jsonl (the plan audit's input). A statement a _test.go
// function ran is marked "test" in statements-<pid>.jsonl, so the index audit
// can leave test-only queries out.
type sqlCapture struct {
	dir   string
	mu    sync.Mutex
	seen  map[string]bool
	files map[string]*os.File
}

func (c *sqlCapture) note(site string, fromTest bool, query string) {
	norm := normalizeSQL(query)
	if strings.HasPrefix(strings.ToUpper(norm), "EXPLAIN ") {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key := site + "\x00" + norm
	if c.seen[key] {
		return
	}
	if c.seen == nil {
		c.seen = map[string]bool{}
	}
	c.seen[key] = true
	if b, err := json.Marshal(struct {
		Site string `json:"site"`
		SQL  string `json:"sql"`
		Test bool   `json:"test,omitempty"`
	}{site, norm, fromTest}); err == nil {
		c.write("statements", append(b, '\n'))
	}
	if !strings.Contains(norm, "INDEXED BY") {
		return
	}
	if b, err := json.Marshal(struct {
		Site string `json:"site"`
		SQL  string `json:"sql"`
	}{site, norm}); err == nil {
		c.write("indexed-by", append(b, '\n'))
	}
}

// write appends one line to <prefix>-<pid>.jsonl; c.mu is held.
func (c *sqlCapture) write(prefix string, line []byte) {
	f := c.files[prefix]
	if f == nil {
		if err := os.MkdirAll(c.dir, 0o750); err != nil {
			return
		}
		var err error
		f, err = os.OpenFile(filepath.Join(c.dir, fmt.Sprintf("%s-%d.jsonl", prefix, os.Getpid())), //nolint:gosec // G304: a directory the developer names
			os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		if c.files == nil {
			c.files = map[string]*os.File{}
		}
		c.files[prefix] = f
	}
	_, _ = f.Write(line)
}

func (c *sqlCapture) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, f := range c.files {
		_ = f.Close()
		delete(c.files, k)
	}
}
