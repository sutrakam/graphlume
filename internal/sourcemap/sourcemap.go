// Package sourcemap reads version 3 source maps: what a code generator such
// as svelte2tsx writes beside its output to say which position of the
// original each position of the output came from.
//
// Only what GraphLume needs is decoded: generated line and column to source,
// line and column. Names are skipped. Columns are in whatever unit the
// generator counted; for a JavaScript tool that is UTF-16 code units, the
// unit scip-typescript counts in.
package sourcemap

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// ErrInvalid is returned for a map that does not decode.
var ErrInvalid = errors.New("sourcemap: invalid")

// Segment is one mapping: GenCol is its generated column and, when
// HasSource, it came from Source (an index into Map.Sources) at Line and
// Col. All are 0-based.
type Segment struct {
	GenCol    int32
	HasSource bool
	Source    int32
	Line      int32
	Col       int32
}

// Map is a decoded source map.
type Map struct {
	Sources []string
	lines   [][]Segment
}

type rawMap struct {
	Version  int             `json:"version"`
	Sources  []string        `json:"sources"`
	Mappings string          `json:"mappings"`
	Sections json.RawMessage `json:"sections"`
}

// Parse decodes a version 3 source map. An index map (one with "sections")
// and any other version are refused, as is a segment naming a source the
// map does not list.
func Parse(b []byte) (*Map, error) {
	var r rawMap
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if r.Version != 3 {
		return nil, fmt.Errorf("%w: version %d, want 3", ErrInvalid, r.Version)
	}
	if len(r.Sections) > 0 {
		return nil, fmt.Errorf("%w: an index map (sections) is not read", ErrInvalid)
	}
	lines, err := Decode(r.Mappings)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		for _, s := range l {
			if s.HasSource && int(s.Source) >= len(r.Sources) {
				return nil, fmt.Errorf("%w: a segment names source %d of %d", ErrInvalid, s.Source, len(r.Sources))
			}
		}
	}
	return &Map{Sources: r.Sources, lines: lines}, nil
}

// Exact returns the segment that starts at exactly this generated line and
// column. A column with no segment of its own has no answer: the segment
// before it is not stretched to cover it, because that is how text a
// generator inserted gets attributed to the source text it was inserted
// beside. Two segments at one column that disagree have no answer either.
func (m *Map) Exact(line, col int32) (Segment, bool) {
	if m == nil || line < 0 || int(line) >= len(m.lines) {
		return Segment{}, false
	}
	segs := m.lines[line]
	i := sort.Search(len(segs), func(i int) bool { return segs[i].GenCol >= col })
	if i == len(segs) || segs[i].GenCol != col {
		return Segment{}, false
	}
	for j := i + 1; j < len(segs) && segs[j].GenCol == col; j++ {
		if segs[j] != segs[i] {
			return Segment{}, false
		}
	}
	return segs[i], true
}

// Decode reads the "mappings" field: one entry per generated line, each the
// line's segments in column order. Generated columns restart at every line;
// source index, line and column carry on across the whole field.
func Decode(mappings string) ([][]Segment, error) {
	var out [][]Segment
	var line []Segment
	var genCol, src, srcLine, srcCol int64
	for i := 0; ; {
		if i == len(mappings) || mappings[i] == ';' {
			sort.SliceStable(line, func(a, b int) bool { return line[a].GenCol < line[b].GenCol })
			out = append(out, line)
			if i == len(mappings) {
				return out, nil
			}
			line, genCol = nil, 0
			i++
			continue
		}
		if mappings[i] == ',' {
			i++
			continue
		}
		var f [5]int64
		n := 0
		for i < len(mappings) && mappings[i] != ',' && mappings[i] != ';' {
			if n == len(f) {
				return nil, fmt.Errorf("%w: a segment has more than five fields", ErrInvalid)
			}
			v, next, err := vlq(mappings, i)
			if err != nil {
				return nil, err
			}
			f[n], n, i = v, n+1, next
		}
		if n != 1 && n != 4 && n != 5 {
			return nil, fmt.Errorf("%w: a segment has %d fields", ErrInvalid, n)
		}
		genCol += f[0]
		var seg Segment
		var ok bool
		if seg.GenCol, ok = narrow(genCol); !ok {
			return nil, fmt.Errorf("%w: generated column %d", ErrInvalid, genCol)
		}
		if n >= 4 {
			src, srcLine, srcCol = src+f[1], srcLine+f[2], srcCol+f[3]
			s, ok1 := narrow(src)
			l, ok2 := narrow(srcLine)
			c, ok3 := narrow(srcCol)
			if !ok1 || !ok2 || !ok3 {
				return nil, fmt.Errorf("%w: source position %d:%d:%d", ErrInvalid, src, srcLine, srcCol)
			}
			seg.HasSource, seg.Source, seg.Line, seg.Col = true, s, l, c
		}
		line = append(line, seg)
	}
}

// narrow returns v as an int32 when it is a position a map can hold: not
// negative, and within int32.
func narrow(v int64) (int32, bool) {
	if v < 0 || v > math.MaxInt32 {
		return 0, false
	}
	return int32(v), true
}

const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"

// vlq reads the base64 VLQ value of s that starts at i, and returns it and
// the index after it.
func vlq(s string, i int) (int64, int, error) {
	var v int64
	for shift := 0; ; shift += 5 {
		if i >= len(s) {
			return 0, i, fmt.Errorf("%w: a value ends in the middle", ErrInvalid)
		}
		if shift > 30 {
			return 0, i, fmt.Errorf("%w: a value is too large", ErrInvalid)
		}
		d := strings.IndexByte(alphabet, s[i])
		if d < 0 {
			return 0, i, fmt.Errorf("%w: %q is not base64", ErrInvalid, s[i])
		}
		i++
		v |= int64(d&31) << shift
		if d&32 == 0 {
			break
		}
	}
	if v&1 == 1 {
		return -(v >> 1), i, nil
	}
	return v >> 1, i, nil
}
