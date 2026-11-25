// Package notebook reads the Python code in a Jupyter notebook (.ipynb) as a
// Python file whose lines are the notebook's own lines.
//
// A notebook is JSON. Jupyter saves it one source line per JSON line:
//
//	"source": [
//	 "import math\n",
//	 "def area(r):\n",
//	 "    return math.pi * r * r\n"
//	]
//
// ToPython writes each code line on the line of the JSON string that holds it
// and leaves every other line empty, so a definition at line 12 of the
// converted text is at line 12 of the .ipynb file: a location the reader can
// open. The tree-sitter parse and the scip-python mirror both read this one
// conversion, so their positions agree.
//
// A notebook that does not have one source line per JSON line (written by a
// tool that puts a cell in a single string) cannot be aligned, and is refused
// rather than indexed at the wrong lines.
package notebook

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
)

// Ext is the notebook file extension.
const Ext = ".ipynb"

// Is reports whether path names a notebook.
func Is(path string) bool { return strings.HasSuffix(path, Ext) }

// errUnaligned is a notebook whose source lines do not each sit on their own
// JSON line.
var errUnaligned = errors.New("notebook source is not one line per JSON line")

// sourceLine is one string of a cell's source and the 0-based JSON line it is on.
type sourceLine struct {
	line int
	text string
}

// ToPython returns the notebook's code cells as Python, line-aligned with src.
// ok is false when src is not a notebook, has no code, or cannot be aligned.
func ToPython(src []byte) (py []byte, ok bool) {
	cells, err := readCells(src)
	if err != nil {
		return nil, false
	}
	starts := lineStarts(src)
	lines := make([]string, len(starts))
	hasCode := false
	for _, c := range cells {
		if c.kind != "code" || len(c.source) == 0 {
			continue
		}
		cellMagic := false
		for i, s := range c.source {
			text := strings.TrimSuffix(s.text, "\n")
			text = strings.TrimSuffix(text, "\r")
			if strings.ContainsAny(text, "\n\r") {
				return nil, false
			}
			ln := lineOf(starts, s.line)
			if lines[ln] != "" {
				// Two source strings on one JSON line.
				return nil, false
			}
			trimmed := strings.TrimSpace(text)
			if i == 0 && strings.HasPrefix(trimmed, "%%") {
				// A cell magic (%%bash, %%sql) makes the whole cell another
				// language.
				cellMagic = true
			}
			if cellMagic || isMagic(trimmed) {
				continue
			}
			if trimmed != "" {
				hasCode = true
			}
			lines[ln] = text
		}
	}
	if !hasCode {
		return nil, false
	}
	return []byte(strings.Join(lines, "\n")), true
}

// isMagic reports an IPython line that is not Python: a line magic (%time),
// a shell escape (!pip), or a help request (obj? or ?obj).
func isMagic(trimmed string) bool {
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	return trimmed[0] == '%' || trimmed[0] == '!' || trimmed[0] == '?' || strings.HasSuffix(trimmed, "?")
}

type cell struct {
	kind   string
	source []sourceLine
}

// readCells walks the notebook's JSON and records, for every cell, its type
// and each source string with the byte offset it ends at (the line is
// resolved later). Nothing else in the notebook — outputs, metadata — is kept.
func readCells(src []byte) ([]cell, error) {
	dec := json.NewDecoder(bytes.NewReader(src))
	if err := expectDelim(dec, '{'); err != nil {
		return nil, err
	}
	var cells []cell
	for dec.More() {
		key, err := readKey(dec)
		if err != nil {
			return nil, err
		}
		if key != "cells" {
			if err := skipValue(dec); err != nil {
				return nil, err
			}
			continue
		}
		if err := expectDelim(dec, '['); err != nil {
			return nil, err
		}
		for dec.More() {
			c, err := readCell(dec)
			if err != nil {
				return nil, err
			}
			cells = append(cells, c)
		}
		if err := expectDelim(dec, ']'); err != nil {
			return nil, err
		}
	}
	return cells, nil
}

func readCell(dec *json.Decoder) (cell, error) {
	var c cell
	if err := expectDelim(dec, '{'); err != nil {
		return c, err
	}
	for dec.More() {
		key, err := readKey(dec)
		if err != nil {
			return c, err
		}
		switch key {
		case "cell_type":
			tok, err := dec.Token()
			if err != nil {
				return c, err
			}
			s, ok := tok.(string)
			if !ok {
				return c, errUnaligned
			}
			c.kind = s
		case "source":
			src, err := readSource(dec)
			if err != nil {
				return c, err
			}
			c.source = src
		default:
			if err := skipValue(dec); err != nil {
				return c, err
			}
		}
	}
	return c, expectDelim(dec, '}')
}

// readSource reads a cell's source: a list of strings, or one string. Each
// string's line is recorded as the byte offset just past it; a JSON string
// cannot span lines, so that offset is on the string's own line.
func readSource(dec *json.Decoder) ([]sourceLine, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if s, ok := tok.(string); ok {
		return []sourceLine{{line: int(dec.InputOffset()), text: s}}, nil
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, errUnaligned
	}
	var out []sourceLine
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		s, ok := tok.(string)
		if !ok {
			return nil, errUnaligned
		}
		out = append(out, sourceLine{line: int(dec.InputOffset()), text: s})
	}
	return out, expectDelim(dec, ']')
}

func readKey(dec *json.Decoder) (string, error) {
	tok, err := dec.Token()
	if err != nil {
		return "", err
	}
	k, ok := tok.(string)
	if !ok {
		return "", errUnaligned
	}
	return k, nil
}

func expectDelim(dec *json.Decoder, want json.Delim) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if d, ok := tok.(json.Delim); !ok || d != want {
		return errUnaligned
	}
	return nil
}

// skipValue reads one complete JSON value and discards it.
func skipValue(dec *json.Decoder) error {
	depth := 0
	for {
		tok, err := dec.Token()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return io.ErrUnexpectedEOF
			}
			return err
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
		}
		if depth == 0 {
			return nil
		}
	}
}

// lineStarts returns the byte offset each line of src begins at.
func lineStarts(src []byte) []int {
	starts := []int{0}
	for i, b := range src {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// lineOf returns the 0-based line holding the byte just before offset end:
// the closing quote of a string that ends at end.
func lineOf(starts []int, end int) int {
	pos := end - 1
	if pos < 0 {
		pos = 0
	}
	return sort.Search(len(starts), func(i int) bool { return starts[i] > pos }) - 1
}
