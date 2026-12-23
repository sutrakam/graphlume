package claudeconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// ErrBusy means another program kept rewriting the file while GraphLume
// edited it, so nothing was written.
var ErrBusy = errors.New("the config file kept changing while GraphLume edited it (another program is writing it); nothing was written, run the command again")

// SetNested returns data with outer[name] set to entry (a JSON value). Only
// that member is touched: every other byte of the file (key order, number
// literals, spacing) stays as it was. An empty data yields a fresh document.
func SetNested(data []byte, outer, name string, entry any) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return marshalFresh(outer, name, entry)
	}
	ms, open, err := members(data)
	if err != nil {
		return nil, refusing(err)
	}
	i, err := findKey(ms, outer)
	if err != nil {
		return nil, err
	}
	// What is inserted takes the file's line ends: a CRLF file stays CRLF.
	eol := lineEnd(data)
	if i < 0 {
		sep, last := memberSeparator(data, ms, open)
		val, err := encode(map[string]any{name: entry}, indentOf(sep))
		if err != nil {
			return nil, err
		}
		return splice(data, last, last, withLineEnd(joinMember(len(ms) > 0, sep, outer, val), eol)), nil
	}
	inner := data[ms[i].value:ms[i].end]
	if !bytes.HasPrefix(inner, []byte("{")) {
		return nil, fmt.Errorf("existing %q is not an object; refusing to rewrite it", outer)
	}
	ims, iopen, err := members(inner)
	if err != nil {
		return nil, refusing(err)
	}
	j, err := findKey(ims, name)
	if err != nil {
		return nil, err
	}
	base := ms[i].value
	if j >= 0 {
		val, err := encode(entry, indentOf(memberIndent(inner, ims)))
		if err != nil {
			return nil, err
		}
		return splice(data, base+ims[j].value, base+ims[j].end, withLineEnd(string(val), eol)), nil
	}
	sep, last := memberSeparator(inner, ims, iopen)
	if len(ims) == 0 {
		// An empty object `{}`: the members go on their own lines, one
		// level in from the object's own line.
		sep = "\n" + indentOf(lineStart(data, ms[i].start)) + "  "
	}
	val, err := encode(entry, indentOf(sep))
	if err != nil {
		return nil, err
	}
	return splice(data, base+last, base+last, withLineEnd(joinMember(len(ims) > 0, sep, name, val), eol)), nil
}

// lineEnd is the line end data uses: CRLF when it has one, LF otherwise.
func lineEnd(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

// withLineEnd returns s with every line end written as eol.
func withLineEnd(s, eol string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if eol == "\n" {
		return s
	}
	return strings.ReplaceAll(s, "\n", eol)
}

// RemoveNested returns data without outer[name]; removed is false when it was
// not there. Every other byte is kept.
func RemoveNested(data []byte, outer, name string) (out []byte, removed bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, false, nil
	}
	ms, open, err := members(data)
	if err != nil {
		return nil, false, fmt.Errorf("existing config is not plain JSON: %w", err)
	}
	i, err := findKey(ms, outer)
	if err != nil || i < 0 {
		return nil, false, err
	}
	inner := data[ms[i].value:ms[i].end]
	if !bytes.HasPrefix(inner, []byte("{")) {
		return nil, false, nil
	}
	ims, iopen, err := members(inner)
	if err != nil {
		return nil, false, fmt.Errorf("existing config is not plain JSON: %w", err)
	}
	j, err := findKey(ims, name)
	if err != nil || j < 0 {
		return nil, false, err
	}
	base := ms[i].value
	switch {
	case len(ims) == 1 && emptiedOnItsOwnLines(inner, ims[0].end):
		// The object SetNested made to hold the entry, on lines of its own:
		// it goes with the entry, and the comma and line before it, so the
		// file is as it was before. An empty object written as {} by hand
		// stays.
		if len(ms) == 1 {
			return splice(data, open, ms[0].end, ""), true, nil
		}
		return cut(data, 0, ms, i), true, nil
	case len(ims) == 1:
		return splice(data, base+iopen, base+ims[0].end, ""), true, nil
	case j == 0:
		return splice(data, base+ims[0].start, base+ims[1].start, ""), true, nil
	default:
		return splice(data, base+ims[j-1].end, base+ims[j].end, ""), true, nil
	}
}

// emptiedOnItsOwnLines reports whether the object inner, whose only member
// ends at end, is left empty with a line break before its closing brace once
// that member goes: the shape SetNested gives an object it creates.
func emptiedOnItsOwnLines(inner []byte, end int) bool {
	rest := string(inner[end:])
	return strings.TrimSpace(rest) == "}" && strings.Contains(rest, "\n")
}

func refusing(err error) error {
	return fmt.Errorf("existing config is not plain JSON (it may contain comments); refusing to rewrite it: %w", err)
}

func findKey(ms []member, k string) (int, error) {
	at := -1
	for i, m := range ms {
		if m.name == k {
			if at >= 0 {
				return 0, fmt.Errorf("%q appears twice; refusing to rewrite it", k)
			}
			at = i
		}
	}
	return at, nil
}

// memberSeparator is the whitespace that sets the first member apart from
// the opening brace (reused before a new member) and where the last member
// ends (where a new one is inserted).
func memberSeparator(data []byte, ms []member, open int) (sep string, last int) {
	if len(ms) == 0 {
		return "\n  ", open
	}
	return string(data[open:ms[0].start]), ms[len(ms)-1].end
}

func joinMember(hasOthers bool, sep, k string, val []byte) string {
	kb, _ := json.Marshal(k)
	m := string(kb) + ": " + string(val)
	if hasOthers {
		return "," + sep + m
	}
	return sep + m
}

// indentOf is the indentation after the last line break of s.
func indentOf(s string) string {
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return ""
}

func lineStart(data []byte, at int) string {
	i := bytes.LastIndexByte(data[:at], '\n')
	line := string(data[i+1 : at])
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}

// memberIndent is the whitespace before the first member of an object.
func memberIndent(inner []byte, ims []member) string {
	if len(ims) == 0 {
		return "\n  "
	}
	return string(inner[1:ims[0].start])
}

func encode(v any, indent string) ([]byte, error) {
	b, err := json.MarshalIndent(v, indent, "  ")
	if err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return b, nil
}

func marshalFresh(outer, name string, entry any) ([]byte, error) {
	out, err := json.MarshalIndent(map[string]any{outer: map[string]any{name: entry}}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode config: %w", err)
	}
	return append(out, '\n'), nil
}

// stamp identifies a file's state without reading it.
type stamp struct {
	exists bool
	size   int64
	mtime  int64
}

func stampOf(path string) (stamp, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return stamp{}, nil
	}
	if err != nil {
		return stamp{}, err
	}
	return stamp{exists: true, size: fi.Size(), mtime: fi.ModTime().UnixNano()}, nil
}

// Apply reads path with read, computes the new contents with change and, when
// they differ and write is not nil, stores them with write. Programs such as
// Claude Code rewrite their own config while they run, so the file is stat'ed
// before the read and again just before the write: when its modification time
// or size moved, the file is read again and the edit redone, once; a second
// move is ErrBusy. A file that does not exist reads as nil before.
func Apply(path string, read func() ([]byte, error), change func(before []byte) ([]byte, error), write func(after []byte) error) (before, after []byte, err error) {
	for attempt := 0; attempt < 2; attempt++ {
		first, err := stampOf(path)
		if err != nil {
			return nil, nil, err
		}
		before = nil
		if first.exists {
			if before, err = read(); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, nil, err
			}
		}
		if after, err = change(before); err != nil {
			return before, nil, err
		}
		if write == nil || (first.exists && bytes.Equal(before, after)) {
			return before, after, nil
		}
		now, err := stampOf(path)
		if err != nil {
			return nil, nil, err
		}
		if now != first {
			continue
		}
		return before, after, write(after)
	}
	return nil, nil, ErrBusy
}
