package guards

import (
	"regexp"
	"strings"
)

type pyLine struct {
	indent int
	blank  bool
	masked string
	orig   string
}

type pyFile struct{ lines []pyLine }

var (
	rePyTerm = regexp.MustCompile(`^(return|raise|continue|break|sys\.exit\s*\()\b?`)
	rePyIf   = regexp.MustCompile(`^if\s+(.*?)\s*:\s*(.*)$`)
)

func parsePy(src []byte) *pyFile {
	masked := mask(src, "python")
	// Triple-quoted strings: blank their interior line by line.
	ml := strings.Split(string(masked), "\n")
	ol := strings.Split(string(src), "\n")
	in := ""
	for i, l := range ml {
		j := 0
		for j < len(l) {
			if in != "" {
				k := strings.Index(l[j:], in)
				if k < 0 {
					l = l[:j] + strings.Repeat(" ", len(l)-j)
					j = len(l)
					break
				}
				l = l[:j] + strings.Repeat(" ", k+3) + l[j+k+3:]
				j += k + 3
				in = ""
				continue
			}
			k3 := strings.Index(l[j:], `"""`)
			k1 := strings.Index(l[j:], `'''`)
			k, q := k3, `"""`
			if k < 0 || k1 >= 0 && k1 < k {
				k, q = k1, `'''`
			}
			if k < 0 {
				break
			}
			in = q
			j += k + 3
		}
		ml[i] = l
	}
	f := &pyFile{}
	for i := range ml {
		t := strings.TrimRight(ml[i], " \t\r")
		trim := strings.TrimLeft(t, " \t")
		ind := 0
		for _, c := range t[:len(t)-len(trim)] {
			if c == '\t' {
				ind += 8
			} else {
				ind++
			}
		}
		f.lines = append(f.lines, pyLine{indent: ind, blank: trim == "", masked: t, orig: ol[i]})
	}
	return f
}

func (l pyLine) text() string { return strings.TrimSpace(l.masked) }

func (f *pyFile) origText(i int) string { return strings.TrimSpace(f.lines[i].orig) }

// headerCond returns the condition of `kw <cond>:` using the unmasked text.
func (f *pyFile) headerCond(i int, kw string) string {
	o := f.origText(i)
	o = strings.TrimSpace(strings.TrimPrefix(o, kw))
	if k := strings.LastIndex(o, ":"); k >= 0 {
		o = o[:k]
	}
	return strings.TrimSpace(o)
}

func kwOf(t string) string {
	for _, k := range []string{"elif", "else", "except", "while", "if", "def", "async def", "try", "finally", "for", "with", "case", "match", "class"} {
		if t == k+":" || strings.HasPrefix(t, k+" ") || strings.HasPrefix(t, k+":") || strings.HasPrefix(t, k+"(") {
			return k
		}
	}
	return ""
}

func (f *pyFile) labels(line, col int) []string {
	if line < 1 || line > len(f.lines) {
		return nil
	}
	cur := line - 1
	site := f.lines[cur]
	if site.blank {
		return nil
	}
	curIndent := site.indent
	var levels [][]string
	flush := func(upTo, indent int, header []string, from int) {
		l := f.earlyExits(from+1, upTo, indent)
		levels = append(levels, append(l, header...))
	}
	upTo := cur
	var pending []string // header labels of the level being closed
	boundary := false
	for j := cur - 1; j >= 0; j-- {
		ln := f.lines[j]
		if ln.blank || ln.indent >= curIndent {
			continue
		}
		t := ln.text()
		kw := kwOf(t)
		if kw == "" {
			continue // continuation line of a wrapped header
		}
		// ln is the header of the block holding lines at curIndent.
		flush(upTo, curIndent, pending, j)
		pending = f.headerLabels(j, kw)
		upTo = j
		curIndent = ln.indent
		if kw == "def" || kw == "async def" {
			// The function body level is already flushed; its header adds none.
			boundary = true
			break
		}
		if kw == "class" {
			boundary = true
			break
		}
	}
	if !boundary {
		flush(upTo, curIndent, pending, -1) // module level
	}
	// Reaching the top of the file without a def: the last level is the
	// module body, which has no early exits worth reporting.
	var out []string
	for i := len(levels) - 1; i >= 0; i-- {
		out = append(out, levels[i]...)
	}
	out = append(out, inlineLabels(site.masked, site.orig, f.siteCol(site, col), inlineSyntax{and: "and", or: "or", pyCond: true})...)
	return dedup(out)
}

func (f *pyFile) siteCol(l pyLine, col int) int {
	if col > 0 {
		return col - 1
	}
	return l.indent
}

// headerLabels turns the header at line j into labels, folding in the
// earlier members of its if / elif chain.
func (f *pyFile) headerLabels(j int, kw string) []string {
	switch kw {
	case "if":
		return []string{f.headerCond(j, "if")}
	case "while":
		return []string{f.headerCond(j, "while")}
	case "except":
		c := f.headerCond(j, "except")
		if c == "" {
			return []string{"an error is raised"}
		}
		return []string{"an error is raised (" + c + ")"}
	case "elif", "else":
		var prior []string
		ind := f.lines[j].indent
		for k := j - 1; k >= 0; k-- {
			l := f.lines[k]
			if l.blank || l.indent > ind {
				continue
			}
			if l.indent < ind {
				break
			}
			lk := kwOf(l.text())
			if lk == "elif" {
				prior = append([]string{f.headerCond(k, "elif")}, prior...)
			} else if lk == "if" {
				prior = append([]string{f.headerCond(k, "if")}, prior...)
				break
			} else {
				break
			}
		}
		var out []string
		for _, c := range prior {
			out = append(out, neg(c))
		}
		if kw == "elif" {
			out = append(out, f.headerCond(j, "elif"))
		}
		return out
	case "case":
		return []string{"matches " + f.headerCond(j, "case")}
	}
	return nil
}

// earlyExits lists, for the block whose direct children sit at indent and
// span (from, to) exclusive of to, the negations of `if c:` statements that
// end in return / raise / continue / break and are not followed by else.
func (f *pyFile) earlyExits(from, to, indent int) []string {
	var out []string
	for i := from; i < to && i < len(f.lines); i++ {
		l := f.lines[i]
		if l.blank || l.indent != indent {
			continue
		}
		t := l.text()
		if kwOf(t) != "if" {
			continue
		}
		cond := f.headerCond(i, "if")
		// One-line form: if c: return
		if m := rePyIf.FindStringSubmatch(t); m != nil && strings.TrimSpace(m[2]) != "" {
			if rePyTerm.MatchString(strings.TrimSpace(m[2])) {
				out = append(out, neg(oneLineCond(f.origText(i))))
			}
			continue
		}
		// Block form: find the body and what follows it.
		last := -1
		k := i + 1
		for ; k < len(f.lines); k++ {
			b := f.lines[k]
			if b.blank {
				continue
			}
			if b.indent <= indent {
				break
			}
			last = k
		}
		if last < 0 || k <= i {
			continue
		}
		if k < len(f.lines) && f.lines[k].indent == indent {
			if w := kwOf(f.lines[k].text()); w == "elif" || w == "else" {
				continue
			}
		}
		if rePyTerm.MatchString(f.lines[last].text()) && k <= to {
			out = append(out, neg(cond))
		}
	}
	return out
}

func oneLineCond(o string) string {
	if m := rePyIf.FindStringSubmatch(o); m != nil {
		return strings.TrimSpace(m[1])
	}
	return o
}
