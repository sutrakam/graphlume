// Package claudeconfig edits the statusLine key of a Claude Code settings
// file. The file is the user's: every byte outside that key is kept as it is
// (key order, number forms and spacing, which decoding into a map and
// encoding again would lose), and a file that is not plain JSON is refused.
package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const key = "statusLine"

// Command and RefreshSeconds are what GraphLume writes.
const (
	Command        = "graphlume statusline"
	RefreshSeconds = 10
)

// ErrOther means the file has a status line GraphLume did not write.
var ErrOther = errors.New("another status line is configured")

// ErrChanged means the file changed between reading and replacing it.
var ErrChanged = errors.New("the settings file changed while it was being edited; nothing was written")

// StatusLine is the statusLine setting.
type StatusLine struct {
	Type            string `json:"type"`
	Command         string `json:"command"`
	RefreshInterval int    `json:"refreshInterval,omitempty"`
}

// Ours reports whether s runs GraphLume's status line: as written here, or by
// the binary's full path.
func (s StatusLine) Ours() bool {
	f := strings.Fields(s.Command)
	if len(f) < 2 || f[1] != "statusline" {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(strings.Trim(f[0], `"'`)), ".exe")
	return base == "graphlume"
}

type member struct {
	name       string
	start, end int // the key's first byte to the value's last
	value      int // the value's first byte
}

// members locates the top-level members of a JSON object.
func members(data []byte) ([]member, int, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
	}
	if tok != json.Delim('{') {
		return nil, 0, errors.New("not a JSON object")
	}
	open := int(dec.InputOffset())
	var out []member
	prev := open
	for dec.More() {
		start := prev + len(data[prev:]) - len(bytes.TrimLeft(data[prev:], " \t\r\n,"))
		tok, err := dec.Token()
		if err != nil {
			return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
		}
		name, _ := tok.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
		}
		end := int(dec.InputOffset())
		out = append(out, member{name: name, start: start, end: end, value: end - len(raw)})
		prev = end
	}
	if _, err := dec.Token(); err != nil {
		return nil, 0, fmt.Errorf("not plain JSON (it may contain comments): %w", err)
	}
	if rest := bytes.TrimSpace(data[dec.InputOffset():]); len(rest) > 0 {
		return nil, 0, errors.New("text after the JSON object")
	}
	return out, open, nil
}

func find(ms []member) (int, error) {
	at := -1
	for i, m := range ms {
		if m.name == key {
			if at >= 0 {
				return 0, fmt.Errorf("%q appears twice", key)
			}
			at = i
		}
	}
	return at, nil
}

// Read is the file's statusLine; ok is false when it has none.
func Read(data []byte) (s StatusLine, ok bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return s, false, nil
	}
	ms, _, err := members(data)
	if err != nil {
		return s, false, err
	}
	i, err := find(ms)
	if err != nil || i < 0 {
		return s, false, err
	}
	if err := json.Unmarshal(data[ms[i].value:ms[i].end], &s); err != nil {
		return s, true, fmt.Errorf("%q: %w", key, err)
	}
	return s, true, nil
}

// Set returns data with GraphLume's status line. One GraphLume did not write
// is replaced only when replace is set.
func Set(data []byte, replace bool) ([]byte, error) {
	want := fmt.Sprintf(`{"type": "command", "command": %q, "refreshInterval": %d}`, Command, RefreshSeconds)
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n  \"" + key + "\": " + want + "\n}\n"), nil
	}
	ms, open, err := members(data)
	if err != nil {
		return nil, err
	}
	i, err := find(ms)
	if err != nil {
		return nil, err
	}
	if i >= 0 {
		var have StatusLine
		err := json.Unmarshal(data[ms[i].value:ms[i].end], &have)
		if err == nil && have.Ours() {
			return data, nil // already there; the user's own options are kept
		}
		if !replace {
			return nil, ErrOther
		}
		return splice(data, ms[i].value, ms[i].end, want), nil
	}
	entry := "\"" + key + "\": " + want
	if len(ms) == 0 {
		return splice(data, open, open, "\n  "+entry), nil
	}
	// As the first member is set apart from the brace, so is this one from
	// the member before it.
	sep := string(data[open:ms[0].start])
	last := ms[len(ms)-1].end
	return splice(data, last, last, ","+sep+entry), nil
}

// Remove returns data without GraphLume's status line. Any other is left.
func Remove(data []byte) ([]byte, error) {
	s, ok, err := Read(data)
	if err != nil || !ok || !s.Ours() {
		return data, err
	}
	ms, open, err := members(data)
	if err != nil {
		return nil, err
	}
	i, err := find(ms)
	if err != nil {
		return nil, err
	}
	switch {
	case len(ms) == 1:
		return splice(data, open, ms[0].end, ""), nil
	case i == 0:
		return splice(data, ms[0].start, ms[1].start, ""), nil
	default:
		return splice(data, ms[i-1].end, ms[i].end, ""), nil
	}
}

func splice(data []byte, from, to int, with string) []byte {
	out := make([]byte, 0, len(data)+len(with))
	out = append(out, data[:from]...)
	out = append(out, with...)
	return append(out, data[to:]...)
}

// Edit applies change to the file at path. Nothing is written when change
// returns the same bytes. A symbolic link is followed, so a settings file
// kept with dotfiles stays a link; the mode is kept; the previous contents
// are kept beside it as <name>.graphlume.bak; the file is replaced whole or
// not at all.
func Edit(path string, change func([]byte) ([]byte, error)) (changed bool, err error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	} else if _, lerr := os.Lstat(path); lerr == nil {
		return false, fmt.Errorf("%s is a link to a file that does not exist", path)
	}
	before, err := os.ReadFile(filepath.Clean(path))
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	after, err := change(before)
	if err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	if bytes.Equal(before, after) {
		return false, nil
	}
	if !json.Valid(after) {
		return false, fmt.Errorf("%s: the edit did not produce valid JSON; nothing was written", path)
	}
	mode := fs.FileMode(0o600)
	if exists {
		fi, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		mode = fi.Mode().Perm()
		if err := replaceFile(path+".graphlume.bak", before, mode); err != nil {
			return false, fmt.Errorf("back up %s: %w", path, err)
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	if cur, err := os.ReadFile(filepath.Clean(path)); (err == nil) != exists || (exists && !bytes.Equal(cur, before)) {
		return false, ErrChanged
	}
	return true, replaceFile(path, after, mode)
}

func replaceFile(path string, data []byte, mode fs.FileMode) (err error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
