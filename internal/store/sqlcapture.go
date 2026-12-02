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

// sqlCapture records each distinct INDEXED BY statement this process runs.
type sqlCapture struct {
	dir  string
	mu   sync.Mutex
	seen map[string]bool
	file *os.File
}

func (c *sqlCapture) note(site, query string) {
	if !strings.Contains(query, "INDEXED BY") {
		return
	}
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
	if c.file == nil {
		if err := os.MkdirAll(c.dir, 0o750); err != nil {
			return
		}
		f, err := os.OpenFile(filepath.Join(c.dir, fmt.Sprintf("indexed-by-%d.jsonl", os.Getpid())), //nolint:gosec // G304: a directory the developer names
			os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		c.file = f
	}
	b, err := json.Marshal(struct {
		Site string `json:"site"`
		SQL  string `json:"sql"`
	}{site, norm})
	if err == nil {
		_, _ = c.file.Write(append(b, '\n'))
	}
}

func (c *sqlCapture) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.file != nil {
		_ = c.file.Close()
		c.file = nil
	}
}
