package cli

import (
	"strconv"
	"strings"
)

// The Codex config is edited as text, not parsed and rewritten, so comments,
// ordering and every other table stay byte for byte. This file finds
// GraphLume's server wherever TOML lets it be written: a [mcp_servers.x]
// table (bare or quoted keys, spaces around the dots) with its sub-tables such
// as .env, a name = { ... } entry in [mcp_servers], an entry inside a one-line
// mcp_servers = { ... }, or dotted keys at the top of the file.

// codexInline is the one-line form of the server entry.
func codexInline(spec agentServerSpec) string {
	quoted := make([]string, len(spec.Args))
	for i, a := range spec.Args {
		quoted[i] = strconv.Quote(a)
	}
	return tomlKeyText(spec.Name) + " = { command = " + strconv.Quote(spec.Command) +
		", args = [" + strings.Join(quoted, ", ") + "] }"
}

func codexBlock(spec agentServerSpec) string {
	quoted := make([]string, len(spec.Args))
	for i, a := range spec.Args {
		quoted[i] = strconv.Quote(a)
	}
	return "[mcp_servers." + tomlKeyText(spec.Name) + "]\n" +
		"command = " + strconv.Quote(spec.Command) + "\n" +
		"args = [" + strings.Join(quoted, ", ") + "]\n"
}

func tomlKeyText(k string) string {
	if k != "" && strings.Trim(k, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") == "" {
		return k
	}
	return strconv.Quote(k)
}

// mergeCodexTOML registers the server. An existing definition of the same
// name, in any of the forms above, is replaced where it stands; otherwise a
// table is appended after a separator unmergeCodexTOML takes off again. The
// entry takes the file's line ends.
func mergeCodexTOML(existing []byte, spec agentServerSpec) []byte {
	out, found := spliceCodex(string(existing), spec.Name, &spec)
	if found {
		return []byte(out)
	}
	if out == "" {
		return []byte(codexBlock(spec))
	}
	eol := eolOf(out)
	return []byte(out + guidanceSeparator(eol) + withEOL(codexBlock(spec), eol))
}

// unmergeCodexTOML removes the server, its sub-tables included. A table at the
// end of the file takes the separator mergeCodexTOML put before it.
func unmergeCodexTOML(existing []byte, name string) ([]byte, bool, error) {
	s := string(existing)
	out, found := spliceCodex(s, name, nil)
	if !found {
		return nil, false, nil
	}
	if strings.HasPrefix(s, out) {
		out = strings.TrimSuffix(out, guidanceSeparator(eolOf(s)))
	}
	return []byte(out), true, nil
}

// spliceCodex removes every definition of name under mcp_servers. With spec
// non-nil the first one is replaced by the new entry (a table for a table, a
// one-line entry for the other forms, so the file stays valid TOML).
func spliceCodex(s, name string, spec *agentServerSpec) (string, bool) {
	lines := strings.SplitAfter(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	var out []string
	var cur []string // the table the lines belong to
	found, placed := false, false
	eol := eolOf(s)
	place := func(text string) {
		if spec != nil && !placed {
			out = append(out, withEOL(text, eol))
			placed = true
		}
	}
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			out = append(out, l)
			continue
		}
		if path, ok := parseTOMLHeader(t); ok {
			cur = path
			if isCodexServer(path, name) {
				found = true
				// the table and everything up to the next header that is not its own
				j := i + 1
				for ; j < len(lines); j++ {
					jt := strings.TrimSpace(lines[j])
					if p, ok := parseTOMLHeader(jt); ok && !isCodexServer(p, name) {
						break
					}
				}
				if spec != nil && !placed {
					block := codexBlock(*spec)
					if j < len(lines) {
						block += "\n"
					}
					place(block)
				}
				i = j - 1
				continue
			}
			out = append(out, l)
			continue
		}
		parts, rest, ok := parseTOMLKey(t)
		if !ok || !strings.HasPrefix(rest, "=") {
			out = append(out, l)
			continue
		}
		end := valueEnd(lines, i, strings.TrimSpace(rest[1:]))
		full := append(append([]string{}, cur...), parts...)
		switch {
		case isCodexServer(full, name) && len(cur) < 2:
			found = true
			if spec != nil && !placed {
				if len(cur) == 0 {
					place("mcp_servers." + codexInline(*spec) + "\n")
				} else {
					place(codexInline(*spec) + "\n")
				}
			}
		case len(full) == 1 && full[0] == "mcp_servers" && len(cur) == 0 && strings.HasPrefix(strings.TrimSpace(rest[1:]), "{"):
			text := strings.Join(lines[i:end+1], "")
			nl, changed := spliceInlineTable(strings.TrimSpace(rest[1:]), name, spec, &placed)
			if changed {
				found = true
				out = append(out, "mcp_servers = "+nl+eol)
			} else {
				out = append(out, text)
			}
		default:
			out = append(out, lines[i:end+1]...)
		}
		i = end
	}
	return strings.Join(out, ""), found
}

func isCodexServer(path []string, name string) bool {
	return len(path) >= 2 && path[0] == "mcp_servers" && path[1] == name
}

// parseTOMLHeader reads [a."b".c] or [[a.b]] (the whole line, a comment aside).
func parseTOMLHeader(t string) ([]string, bool) {
	if !strings.HasPrefix(t, "[") {
		return nil, false
	}
	closer, body := "]", t[1:]
	if strings.HasPrefix(t, "[[") {
		closer, body = "]]", t[2:]
	}
	parts, rest, ok := parseTOMLKey(body)
	if !ok || !strings.HasPrefix(rest, closer) {
		return nil, false
	}
	after := strings.TrimSpace(rest[len(closer):])
	if after != "" && !strings.HasPrefix(after, "#") {
		return nil, false
	}
	return parts, true
}

// parseTOMLKey reads a dotted key (bare, "basic" or 'literal' parts) from the
// start of s and returns the parts and what follows, left-trimmed.
func parseTOMLKey(s string) ([]string, string, bool) {
	var parts []string
	i := 0
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return nil, "", false
		}
		switch s[i] {
		case '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j >= len(s) {
				return nil, "", false
			}
			v, err := strconv.Unquote(s[i : j+1])
			if err != nil {
				v = s[i+1 : j]
			}
			parts = append(parts, v)
			i = j + 1
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return nil, "", false
			}
			parts = append(parts, s[i+1:i+1+j])
			i += j + 2
		default:
			j := i
			for j < len(s) && (s[j] == '-' || s[j] == '_' || s[j] >= '0' && s[j] <= '9' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
				j++
			}
			if j == i {
				return nil, "", false
			}
			parts = append(parts, s[i:j])
			i = j
		}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == '.' {
			i++
			continue
		}
		return parts, s[i:], true
	}
}

// valueEnd is the index of the last line of the value that starts on line i
// (a multi-line array or string goes on past it). first is the text after "=".
func valueEnd(lines []string, i int, first string) int {
	depth, multi := 0, ""
	scan := func(s string) {
		for k := 0; k < len(s); k++ {
			if multi != "" {
				if strings.HasPrefix(s[k:], multi) {
					k += 2
					multi = ""
				} else if multi == `"""` && s[k] == '\\' {
					k++
				}
				continue
			}
			switch c := s[k]; c {
			case '#':
				return
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			case '"', '\'':
				if strings.HasPrefix(s[k:], strings.Repeat(string(c), 3)) {
					multi = strings.Repeat(string(c), 3)
					k += 2
					continue
				}
				for k++; k < len(s) && s[k] != c; k++ {
					if c == '"' && s[k] == '\\' {
						k++
					}
				}
			}
		}
	}
	scan(first)
	for j := i; ; j++ {
		if depth <= 0 && multi == "" {
			return j
		}
		if j+1 >= len(lines) {
			return j
		}
		scan(lines[j+1])
	}
}

type inlinePair struct {
	key  []string
	text string
}

// spliceInlineTable edits a one-line table "{ a = 1, graphlume = {...} }":
// the entry named name is dropped, or the first one is replaced when spec is
// set. changed is false when the table has no such entry.
func spliceInlineTable(v, name string, spec *agentServerSpec, placed *bool) (string, bool) {
	if i := strings.Index(v, "}"); i < 0 {
		return v, false
	}
	pairs, ok := splitInlinePairs(v)
	if !ok {
		return v, false
	}
	var keep []string
	changed := false
	for _, p := range pairs {
		if len(p.key) >= 1 && p.key[0] == name {
			changed = true
			if spec != nil && !*placed {
				keep = append(keep, codexInline(*spec))
				*placed = true
			}
			continue
		}
		keep = append(keep, p.text)
	}
	if !changed {
		return v, false
	}
	if len(keep) == 0 {
		return "{}", true
	}
	return "{ " + strings.Join(keep, ", ") + " }", true
}

// splitInlinePairs splits "{ k = v, k2 = v2 } # c" into its pairs.
func splitInlinePairs(v string) ([]inlinePair, bool) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "{") {
		return nil, false
	}
	var pairs []inlinePair
	depth, start := 0, 1
	flush := func(end int) bool {
		seg := strings.TrimSpace(v[start:end])
		if seg == "" {
			return true
		}
		parts, rest, ok := parseTOMLKey(seg)
		if !ok || !strings.HasPrefix(rest, "=") {
			return false
		}
		pairs = append(pairs, inlinePair{key: parts, text: seg})
		return true
	}
	for k := 0; k < len(v); k++ {
		switch c := v[k]; c {
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return pairs, flush(k)
			}
		case ',':
			if depth == 1 {
				if !flush(k) {
					return nil, false
				}
				start = k + 1
			}
		case '"', '\'':
			for k++; k < len(v) && v[k] != c; k++ {
				if c == '"' && v[k] == '\\' {
					k++
				}
			}
		}
	}
	return nil, false
}
