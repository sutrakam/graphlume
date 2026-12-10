package compat

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type protoField struct {
	name, typ string
	label     string // repeated, optional, required or ""
	line      int
}

type protoMsg struct {
	fields        map[int]protoField
	reservedNums  map[int]bool
	reservedNames map[string]bool
	line          int
}

type protoFile struct {
	msgs map[string]*protoMsg
	rpcs map[string]int // "Service.Method" -> line
}

var (
	protoFieldRe    = regexp.MustCompile(`^(?:(repeated|optional|required)\s+)?(map\s*<[^>]*>|[A-Za-z_][\w.]*)\s+([A-Za-z_]\w*)\s*=\s*(\d+)`)
	protoBlockRe    = regexp.MustCompile(`^(message|enum|service|oneof|extend)\s+([A-Za-z_][\w.]*)`)
	protoRPCRe      = regexp.MustCompile(`^rpc\s+([A-Za-z_]\w*)`)
	protoRangeRe    = regexp.MustCompile(`^(\d+)(?:\s+to\s+(\d+|max))?$`)
	protoReservedRe = regexp.MustCompile(`^reserved\s+(.*)$`)
)

// maxReservedRange bounds how many numbers one `reserved 1 to max` expands to.
const maxReservedRange = 1 << 16

// blankComments replaces comments with spaces, keeping every newline so line
// numbers survive.
func blankComments(src, lineStart string) string {
	b := []byte(src)
	n := len(b)
	for i := 0; i < n; i++ {
		switch {
		case b[i] == '"' || b[i] == '\'':
			q := b[i]
			for i++; i < n && b[i] != q && b[i] != '\n'; i++ {
			}
		case strings.HasPrefix(src[i:], "/*"):
			end := strings.Index(src[i+2:], "*/")
			stop := n
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for ; i < stop; i++ {
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
			i--
		case strings.HasPrefix(src[i:], lineStart):
			for ; i < n && b[i] != '\n'; i++ {
				b[i] = ' '
			}
			i--
		}
	}
	return string(b)
}

func parseProto(src string) protoFile {
	f := protoFile{msgs: map[string]*protoMsg{}, rpcs: map[string]int{}}
	text := blankComments(src, "//")
	type frame struct {
		kind, name string
	}
	var stack []frame
	cur := func() (msg string, kind string) {
		var parts []string
		for _, fr := range stack {
			if fr.kind == "message" {
				parts = append(parts, fr.name)
			}
		}
		if len(stack) > 0 {
			kind = stack[len(stack)-1].kind
		}
		if kind == "oneof" { // transparent: its fields belong to the enclosing message
			kind = "message"
		}
		return strings.Join(parts, "."), kind
	}
	var stmt strings.Builder
	line, stmtLine := 1, 0
	flush := func(term byte) {
		s := strings.Join(strings.Fields(stmt.String()), " ")
		stmt.Reset()
		ln := stmtLine
		stmtLine = 0
		if s == "" {
			if term == '}' && len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
			return
		}
		switch term {
		case '{':
			if m := protoRPCRe.FindStringSubmatch(s); m != nil && len(stack) > 0 && stack[len(stack)-1].kind == "service" {
				f.rpcs[stack[len(stack)-1].name+"."+m[1]] = ln
				stack = append(stack, frame{"other", ""})
			} else if m := protoBlockRe.FindStringSubmatch(s); m != nil {
				stack = append(stack, frame{m[1], m[2]})
				if m[1] == "message" {
					name, _ := cur()
					f.msgs[name] = &protoMsg{fields: map[int]protoField{}, reservedNums: map[int]bool{},
						reservedNames: map[string]bool{}, line: ln}
				}
			} else {
				stack = append(stack, frame{"other", ""}) // option body
			}
		case ';':
			msg, kind := cur()
			switch {
			case kind == "service":
				if m := protoRPCRe.FindStringSubmatch(s); m != nil {
					f.rpcs[stack[len(stack)-1].name+"."+m[1]] = ln
				}
			case kind == "message" && f.msgs[msg] != nil:
				addProtoStmt(f.msgs[msg], s, ln)
			}
		case '}':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c == '\n' {
			line++
		}
		switch c {
		case '{', ';':
			flush(c)
		case '}':
			flush(c)
		default:
			if stmtLine == 0 && c != ' ' && c != '\n' && c != '\t' && c != '\r' {
				stmtLine = line
			}
			stmt.WriteByte(c)
		}
	}
	return f
}

func addProtoStmt(m *protoMsg, s string, line int) {
	if r := protoReservedRe.FindStringSubmatch(s); r != nil {
		for _, part := range strings.Split(r[1], ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, `"`) || strings.HasPrefix(part, "'") {
				m.reservedNames[strings.Trim(part, `"'`)] = true
				continue
			}
			g := protoRangeRe.FindStringSubmatch(part)
			if g == nil {
				continue
			}
			lo, _ := strconv.Atoi(g[1])
			hi := lo
			switch g[2] {
			case "":
			case "max":
				hi = lo + maxReservedRange
			default:
				hi, _ = strconv.Atoi(g[2])
			}
			hi = min(hi, lo+maxReservedRange)
			for n := lo; n <= hi; n++ {
				m.reservedNums[n] = true
			}
		}
		return
	}
	if g := protoFieldRe.FindStringSubmatch(s); g != nil && !strings.HasPrefix(s, "option ") {
		n, _ := strconv.Atoi(g[4])
		m.fields[n] = protoField{name: g[3], typ: strings.ReplaceAll(g[2], " ", ""), label: g[1], line: line}
	}
}

func protoChanges(base, head map[string]string) []Change {
	var out []Change
	paths := unionKeys(base, head, ".proto")
	for _, p := range paths {
		b, hasB := base[p]
		h, hasH := head[p]
		bf, hf := protoFile{}, protoFile{}
		if hasB {
			bf = parseProto(b)
		}
		if hasH {
			hf = parseProto(h)
		}
		out = append(out, diffProto(p, bf, hf, hasB, hasH)...)
	}
	return out
}

func diffProto(path string, b, h protoFile, hasB, hasH bool) []Change {
	var out []Change
	add := func(v Verdict, subj, msg string, line int) {
		out = append(out, Change{Rule: RuleProto, Verdict: v, Subject: subj, Message: msg, Path: path, Line: line})
	}
	for _, name := range sortedKeys(b.msgs) {
		bm := b.msgs[name]
		hm, ok := h.msgs[name]
		if !ok {
			why := "message removed: every client that sends or decodes it breaks"
			if !hasH {
				why = "file removed with message " + name + ": every client that sends or decodes it breaks"
			}
			add(Breaking, "message "+name, why, bm.line)
			continue
		}
		nums := make([]int, 0, len(bm.fields))
		for n := range bm.fields {
			nums = append(nums, n)
		}
		slices.Sort(nums)
		for _, n := range nums {
			bfld := bm.fields[n]
			subj := fmt.Sprintf("%s field %d (%s)", name, n, bfld.name)
			hfld, ok := hm.fields[n]
			switch {
			case !ok:
				if moved := findFieldByName(hm, bfld.name); moved != 0 {
					add(Breaking, subj, fmt.Sprintf("field number changed from %d to %d: old and new peers decode each other's data wrongly", n, moved), hm.fields[moved].line)
				} else if hm.reservedNums[n] || hm.reservedNames[bfld.name] {
					add(Safe, subj, "field removed and its number reserved", hm.line)
				} else {
					add(Risky, subj, "field removed without reserving its number or name: a later field can reuse the number and corrupt old data", hm.line)
				}
			case hfld.name != bfld.name && hfld.typ != bfld.typ:
				add(Breaking, subj, fmt.Sprintf("field number %d reused: was %s %s, now %s %s", n, bfld.typ, bfld.name, hfld.typ, hfld.name), hfld.line)
			case hfld.typ != bfld.typ:
				add(Breaking, subj, fmt.Sprintf("type changed from %s to %s: the wire encoding may differ", bfld.typ, hfld.typ), hfld.line)
			case hfld.name != bfld.name:
				add(Risky, subj, fmt.Sprintf("renamed to %s: binary peers are unaffected, JSON and generated code are", hfld.name), hfld.line)
			case hfld.label != bfld.label:
				add(Risky, subj, fmt.Sprintf("label changed from %q to %q", bfld.label, hfld.label), hfld.line)
			}
		}
		for _, n := range sortedInts(hm.fields) {
			if _, existed := bm.fields[n]; existed {
				continue
			}
			hf := hm.fields[n]
			subj := fmt.Sprintf("%s field %d (%s)", name, n, hf.name)
			switch {
			case bm.reservedNums[n] || bm.reservedNames[hf.name]:
				add(Breaking, subj, "field uses a number or name the base reserved", hf.line)
			case hf.label == "required":
				add(Breaking, subj, "required field added: old senders never set it", hf.line)
			default:
				add(Safe, subj, "field added", hf.line)
			}
		}
	}
	for _, name := range sortedKeys(h.msgs) {
		if _, ok := b.msgs[name]; !ok {
			add(Safe, "message "+name, "message added", h.msgs[name].line)
		}
	}
	for _, name := range sortedKeys(b.rpcs) {
		if _, ok := h.rpcs[name]; !ok {
			add(Breaking, "rpc "+name, "rpc removed: callers get UNIMPLEMENTED", b.rpcs[name])
		}
	}
	for _, name := range sortedKeys(h.rpcs) {
		if _, ok := b.rpcs[name]; !ok {
			add(Safe, "rpc "+name, "rpc added", h.rpcs[name])
		}
	}
	return out
}

func findFieldByName(m *protoMsg, name string) int {
	for n, f := range m.fields {
		if f.name == name {
			return n
		}
	}
	return 0
}
