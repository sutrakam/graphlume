package cli

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Goose's config.yaml is edited as text where it can be, so every byte outside
// GraphLume's entry (indentation, quoting, spacing before comments, blank
// lines, CRLF) stays as it was and uninstall gives the file back as it was.
// Re-encoding the YAML tree kept the comments but rewrote the rest. A file
// the text edit cannot place the entry in safely (flow style, an extensions
// key that is not at the left margin, a result that does not parse back to
// the entry) falls back to the tree edit.

// gooseLines splits s into lines that keep their line ends.
func gooseLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	return lines
}

// yamlIndent is the number of leading spaces of a line, and whether the line
// holds anything other than space and a comment.
func yamlIndent(l string) (int, bool) {
	t := strings.TrimLeft(l, " ")
	body := strings.TrimSpace(t)
	return len(l) - len(t), body != "" && !strings.HasPrefix(body, "#")
}

// gooseBlock locates the top-level `extensions:` block mapping: the index of
// its line, the indent of its children (0 when it has none) and the index
// just after its last child line (trailing blank and comment lines are not
// part of it). ok is false when there is no such block-style key.
func gooseBlock(lines []string) (at, childIndent, end int, ok bool) {
	at = -1
	for i, l := range lines {
		t := strings.TrimRight(l, "\r\n")
		if !strings.HasPrefix(t, "extensions:") {
			continue
		}
		rest := strings.TrimSpace(strings.TrimPrefix(t, "extensions:"))
		if rest != "" && !strings.HasPrefix(rest, "#") {
			return i, 0, 0, false // flow style or a scalar
		}
		at = i
		break
	}
	if at < 0 {
		return -1, 0, 0, false
	}
	end = at + 1
	for i := at + 1; i < len(lines); i++ {
		ind, content := yamlIndent(lines[i])
		if !content {
			continue
		}
		if ind == 0 {
			break
		}
		if childIndent == 0 {
			childIndent = ind
		}
		end = i + 1
	}
	return at, childIndent, end, true
}

// gooseChild locates the child key name of the block (lines at..end, children
// at indent ci): its first line and the line after its last.
func gooseChild(lines []string, at, end, ci int, name string) (from, to int, ok bool) {
	for i := at + 1; i < end; i++ {
		ind, content := yamlIndent(lines[i])
		if !content || ind != ci {
			continue
		}
		key := strings.TrimSpace(lines[i])
		if key != name+":" && !strings.HasPrefix(key, name+": ") && !strings.HasPrefix(key, name+":\t") {
			continue
		}
		to = i + 1
		for j := i + 1; j < end; j++ {
			jind, jcontent := yamlIndent(lines[j])
			if jcontent && jind <= ci {
				break
			}
			if jcontent {
				to = j + 1
			}
		}
		return i, to, true
	}
	return 0, 0, false
}

// yamlScalarText is v as one YAML scalar, quoted when YAML needs it.
func yamlScalarText(v string) string {
	b, err := yaml.Marshal(v)
	if err != nil {
		return `"` + v + `"`
	}
	return strings.TrimSuffix(string(b), "\n")
}

// gooseEntryText is GraphLume's extension entry, its key at indent ci and its
// fields one step (unit) further in.
func gooseEntryText(spec agentServerSpec, ci, unit int, eol string) string {
	key := strings.Repeat(" ", ci)
	in := strings.Repeat(" ", ci+unit)
	var b strings.Builder
	b.WriteString(key + yamlScalarText(spec.Name) + ":" + eol)
	b.WriteString(in + "type: stdio" + eol)
	b.WriteString(in + "name: " + yamlScalarText(spec.Name) + eol)
	b.WriteString(in + "cmd: " + yamlScalarText(spec.Command) + eol)
	if len(spec.Args) == 0 {
		b.WriteString(in + "args: []" + eol)
	} else {
		b.WriteString(in + "args:" + eol)
		for _, a := range spec.Args {
			b.WriteString(in + "  - " + yamlScalarText(a) + eol)
		}
	}
	b.WriteString(in + "enabled: true" + eol)
	b.WriteString(in + "timeout: 300" + eol)
	return b.String()
}

// gooseHasEntry reports whether data parses as YAML whose extensions.<name>
// is spec's entry (want true), or has no such entry (want false).
func gooseHasEntry(data []byte, spec agentServerSpec, want bool) bool {
	var doc struct {
		Extensions map[string]struct {
			Type    string   `yaml:"type"`
			Name    string   `yaml:"name"`
			Cmd     string   `yaml:"cmd"`
			Args    []string `yaml:"args"`
			Enabled bool     `yaml:"enabled"`
			Timeout int      `yaml:"timeout"`
		} `yaml:"extensions"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return false
	}
	e, ok := doc.Extensions[spec.Name]
	if !want {
		return !ok
	}
	return ok && e.Type == "stdio" && e.Name == spec.Name && e.Cmd == spec.Command &&
		strings.Join(e.Args, "\x00") == strings.Join(spec.Args, "\x00") && e.Enabled && e.Timeout == 300
}

// mergeGooseText sets extensions.<name> by editing the text; ok is false when
// it cannot, and the caller edits the tree instead.
func mergeGooseText(existing []byte, spec agentServerSpec) ([]byte, bool) {
	s := string(existing)
	eol := eolOf(s)
	lines := gooseLines(s)
	at, ci, end, found := gooseBlock(lines)
	var out string
	switch {
	case !found && at >= 0:
		return nil, false
	case !found:
		// No extensions key: one is appended, after the separator uninstall
		// takes off again.
		out = appendGuidance(s, "extensions:"+eol+gooseEntryText(spec, 2, 2, eol))
	default:
		unit := ci
		if ci == 0 {
			ci, unit = 2, 2
		}
		entry := gooseEntryText(spec, ci, unit, eol)
		if from, to, ok := gooseChild(lines, at, end, ci, spec.Name); ok {
			out = strings.Join(lines[:from], "") + entry + strings.Join(lines[to:], "")
		} else {
			head := strings.Join(lines[:end], "")
			if !strings.HasSuffix(head, "\n") {
				head += eol
			}
			out = head + entry + strings.Join(lines[end:], "")
		}
	}
	if !gooseHasEntry([]byte(out), spec, true) {
		return nil, false
	}
	return []byte(out), true
}

// unmergeGooseText removes extensions.<name> by editing the text; ok is false
// when it cannot, and the caller edits the tree instead.
func unmergeGooseText(existing []byte, name string) ([]byte, bool) {
	s := string(existing)
	lines := gooseLines(s)
	at, ci, end, found := gooseBlock(lines)
	if !found || ci == 0 {
		return nil, false
	}
	from, to, ok := gooseChild(lines, at, end, ci, name)
	if !ok {
		return nil, false
	}
	rest := append(append([]string{}, lines[:from]...), lines[to:]...)
	// The extensions key install appended (the last line, after the
	// separator), now holding nothing, goes too, with the separator.
	if _, ci2, _, ok := gooseBlock(rest); ok && ci2 == 0 && at == len(rest)-1 {
		head := strings.Join(rest[:at], "")
		if sep := guidanceSeparator(eolOf(s)); head == "" || strings.HasSuffix(head, sep) {
			rest = []string{strings.TrimSuffix(head, sep)}
		}
	}
	out := strings.Join(rest, "")
	if !gooseHasEntry([]byte(out), agentServerSpec{Name: name}, false) {
		return nil, false
	}
	return []byte(out), true
}
