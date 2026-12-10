// Package format renders tabular answers as a compact text table: one header
// row, then tab-separated rows. It is a pure string encoder with no I/O.
package format

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Total relations: whether Total is the exact count of matches or a lower bound.
const (
	TotalEq  = "eq"
	TotalGte = "gte"
)

const (
	minDictSavingBytes = 64
	minDictSavingPct   = 15
	maxDictEntries     = 8
)

// Table is a tabular answer. Total < 0 means the total is unknown and is omitted.
type Table struct {
	Columns       []string
	Rows          [][]string
	Total         int
	TotalRelation string // TotalEq or TotalGte; empty means TotalEq
}

// Options selects which columns hold paths eligible for prefix compression.
type Options struct {
	PathColumns []string
}

// Encode renders t. A path-prefix dictionary is used only when it shrinks the
// output by at least 15% and at least 64 bytes.
func Encode(t Table, opt Options) string {
	pathCols := map[int]bool{}
	for i, c := range t.Columns {
		for _, p := range opt.PathColumns {
			if c == p {
				pathCols[i] = true
			}
		}
	}
	plain := render(t, pathCols, nil)
	dict := buildDict(t, pathCols)
	if len(dict) == 0 {
		return plain
	}
	withDict := render(t, pathCols, dict)
	saved := len(plain) - len(withDict)
	if saved >= minDictSavingBytes && saved*100 >= len(plain)*minDictSavingPct {
		return withDict
	}
	return plain
}

type dictEntry struct{ token, prefix string }

func token(i int) string { return "@" + strconv.Itoa(i) }

// buildDict greedily picks the directory prefixes that save the most bytes.
func buildDict(t Table, pathCols map[int]bool) []dictEntry {
	var vals []string
	for _, r := range t.Rows {
		for c := range pathCols {
			if c < len(r) {
				vals = append(vals, r[c])
			}
		}
	}
	var dict []dictEntry
	for len(dict) < maxDictEntries {
		count := map[string]int{}
		for _, v := range vals {
			if strings.HasPrefix(v, "@") {
				continue
			}
			for i := 0; i < len(v); i++ {
				if v[i] == '/' {
					count[v[:i+1]]++
				}
			}
		}
		best, bestSave := "", 0
		tk := len(token(len(dict) + 1))
		for p, n := range count {
			if s := n * (len(p) - tk); s > bestSave || (s == bestSave && s > 0 && p < best) {
				best, bestSave = p, s
			}
		}
		if best == "" || bestSave <= len(best)+tk+2 {
			break
		}
		dict = append(dict, dictEntry{token(len(dict) + 1), best})
		for i, v := range vals {
			if strings.HasPrefix(v, best) {
				vals[i] = "@" + v[len(best):] // mark covered; excludes it from further counting
			}
		}
	}
	return dict
}

func render(t Table, pathCols map[int]bool, dict []dictEntry) string {
	var b strings.Builder
	if t.Total >= 0 {
		rel := t.TotalRelation
		if rel == "" {
			rel = TotalEq
		}
		fmt.Fprintf(&b, "#total\t%d\t%s\n", t.Total, rel)
	}
	// Longest prefix first so the most specific token wins.
	ordered := append([]dictEntry(nil), dict...)
	sort.SliceStable(ordered, func(i, j int) bool { return len(ordered[i].prefix) > len(ordered[j].prefix) })
	for _, d := range dict {
		fmt.Fprintf(&b, "#dict\t%s\t%s\n", d.token, escape(d.prefix))
	}
	for i, c := range t.Columns {
		if i > 0 {
			b.WriteByte('\t')
		}
		b.WriteString(escape(c))
	}
	b.WriteByte('\n')
	for _, r := range t.Rows {
		for i, v := range r {
			if i > 0 {
				b.WriteByte('\t')
			}
			if pathCols[i] {
				v = compress(v, ordered)
			}
			b.WriteString(escape(v))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// compress replaces a leading dictionary prefix with its token. A value that
// itself starts with "@" is prefixed with a backslash-free marker "@@".
func compress(v string, ordered []dictEntry) string {
	if strings.HasPrefix(v, "@") {
		return "@" + v
	}
	for _, d := range ordered {
		if strings.HasPrefix(v, d.prefix) {
			return d.token + "|" + v[len(d.prefix):]
		}
	}
	return v
}

func escape(s string) string {
	if !strings.ContainsAny(s, "\\\t\n\r") {
		return s
	}
	r := strings.NewReplacer("\\", `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	return r.Replace(s)
}

func unescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case 't':
				b.WriteByte('\t')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Decode parses output of Encode back into a Table, expanding any path
// dictionary. Options must name the same path columns used to encode.
func Decode(s string, opt Options) (Table, error) {
	t := Table{Total: -1}
	dict := map[string]string{}
	header := true
	var pathCols map[int]bool
	for _, line := range strings.Split(strings.TrimSuffix(s, "\n"), "\n") {
		if strings.HasPrefix(line, "#total\t") {
			f := strings.Split(line, "\t")
			if len(f) != 3 {
				return t, fmt.Errorf("format: bad total line %q", line)
			}
			n, err := strconv.Atoi(f[1])
			if err != nil {
				return t, fmt.Errorf("format: bad total %q", f[1])
			}
			t.Total, t.TotalRelation = n, f[2]
			continue
		}
		if strings.HasPrefix(line, "#dict\t") {
			f := strings.Split(line, "\t")
			if len(f) != 3 {
				return t, fmt.Errorf("format: bad dict line %q", line)
			}
			dict[f[1]] = unescape(f[2])
			continue
		}
		cells := strings.Split(line, "\t")
		if header {
			header = false
			pathCols = map[int]bool{}
			for i, c := range cells {
				c = unescape(c)
				t.Columns = append(t.Columns, c)
				for _, p := range opt.PathColumns {
					if c == p {
						pathCols[i] = true
					}
				}
			}
			continue
		}
		row := make([]string, len(cells))
		for i, c := range cells {
			c = unescape(c)
			if pathCols[i] && strings.HasPrefix(c, "@") {
				if strings.HasPrefix(c, "@@") {
					c = c[1:]
				} else if tk, rest, ok := strings.Cut(c, "|"); ok {
					p, found := dict[tk]
					if !found {
						return t, fmt.Errorf("format: unknown dictionary token %q", tk)
					}
					c = p + rest
				}
			}
			row[i] = c
		}
		t.Rows = append(t.Rows, row)
	}
	return t, nil
}
