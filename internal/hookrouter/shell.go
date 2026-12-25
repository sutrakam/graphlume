package hookrouter

import (
	"slices"
	"strings"
)

// command is a shell command this package understands: an optional
// `cd DIR &&`, environment assignments, and one simple command. Anything else
// (a pipe, a list, a substitution, a here-document, a redirection other than
// 2>&1) is not parsed and not touched: wrapping it would hide its parts from
// Claude Code, which checks each part of a compound command on its own.
type command struct {
	cd   string   // "cd DIR", without the &&
	env  string   // the assignments as written
	body string   // the simple command as written
	args []string // its words, unquoted as far as that needs no expansion
}

// steers are variables that decide what a shell or this program does.
var steers = map[string]bool{"PATH": true, "SHELL": true, "ZDOTDIR": true, "BASH_ENV": true, "ENV": true, "HOME": true,
	"IFS": true, "TMPDIR": true, "PWD": true, "SHELLOPTS": true, "BASHOPTS": true, "PS4": true, "CDPATH": true}

type word struct {
	text       string // quotes removed
	start, end int
}

// parse reads a command, or reports that it is not one this package touches:
// one of another form, and one that stays open (staysOpen).
func parse(s string) (command, bool) {
	var c command
	if head, rest, found := cutAnd(s); found {
		words, ok := words(head)
		if !ok || len(words) != 2 || words[0].text != "cd" {
			return c, false
		}
		c.cd, s = strings.TrimSpace(head), rest
	}
	ws, ok := words(s)
	if !ok || len(ws) == 0 {
		return c, false
	}
	first := 0
	for first < len(ws) && assignment(s[ws[first].start:ws[first].end]) {
		// Assignments stay in front of the wrapper, so one it or its shell
		// reads would change what runs.
		name, _, _ := strings.Cut(ws[first].text, "=")
		if steers[name] || strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_") ||
			strings.HasPrefix(name, "GRAPHLUME_") || strings.HasPrefix(name, "CLAUDE") {
			return c, false
		}
		first++
	}
	if first == len(ws) {
		return c, false
	}
	if first > 0 {
		c.env = s[ws[0].start:ws[first-1].end]
	}
	c.body = strings.TrimRight(s[ws[first].start:], " \t")
	for _, w := range ws[first:] {
		c.args = append(c.args, w.text)
	}
	return c, !staysOpen(c.args)
}

// assignment reports NAME=... as the shell reads it: the name is unquoted.
func assignment(raw string) bool {
	name, _, found := strings.Cut(raw, "=")
	if !found || name == "" || name[0] >= '0' && name[0] <= '9' {
		return false
	}
	for i := range len(name) {
		ch := name[i]
		if ch != '_' && (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return false
		}
	}
	return true
}

// cutAnd splits s at its first unquoted &&.
func cutAnd(s string) (head, rest string, found bool) {
	var quote byte
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; {
		case quote == 0 && ch == '\\', quote == '"' && ch == '\\':
			i++
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '\'' || ch == '"':
			quote = ch
		case ch == '&' && i+1 < len(s) && s[i+1] == '&':
			return s[:i], s[i+2:], true
		}
	}
	return s, "", false
}

// words splits a simple command. It is false for anything a simple command
// does not hold.
func words(s string) ([]word, bool) {
	var out []word
	s2 := strings.Trim(s, " \t")
	if strings.ContainsAny(s2, "\n\r\x00") {
		return nil, false
	}
	var b strings.Builder
	start, in := 0, false
	var quote byte
	flush := func(end int) {
		if in {
			out = append(out, word{b.String(), start, end})
			b.Reset()
			in = false
		}
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if quote == '\'' {
			if ch == '\'' {
				quote = 0
			} else {
				b.WriteByte(ch)
			}
			continue
		}
		if ch == '`' || ch == '$' && i+1 < len(s) && s[i+1] == '(' {
			return nil, false // command substitution, also inside double quotes
		}
		if quote == '"' {
			switch {
			case ch == '"':
				quote = 0
			case ch == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`", s[i+1]) >= 0:
				i++
				b.WriteByte(s[i])
			default:
				b.WriteByte(ch)
			}
			continue
		}
		if ch == ' ' || ch == '\t' {
			flush(i)
			continue
		}
		if !in {
			if strings.HasPrefix(s[i:], "2>&1") && (i+4 == len(s) || s[i+4] == ' ' || s[i+4] == '\t') {
				i += 3
				continue
			}
			if ch == '#' || ch == '!' && (i+1 == len(s) || s[i+1] == ' ') {
				return nil, false
			}
			in, start = true, i
		}
		switch ch {
		case '&', '|', ';', '<', '>', '(', ')', '{', '}':
			return nil, false
		case '$':
			// $'..' and $".." are quoting forms of their own.
			if i+1 < len(s) && (s[i+1] == '\'' || s[i+1] == '"') {
				return nil, false
			}
			b.WriteByte(ch)
		case '\'', '"':
			quote = ch
		case '\\':
			if i+1 == len(s) {
				return nil, false
			}
			i++
			b.WriteByte(s[i])
		default:
			b.WriteByte(ch)
		}
	}
	if quote != 0 {
		return nil, false
	}
	flush(len(s))
	return out, true
}

// Quote renders s as one POSIX shell word, left bare when it needs no quotes.
func Quote(s string) string {
	plain := s != ""
	for i := range len(s) {
		ch := s[i]
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') && strings.IndexByte("_-./:=@%+,", ch) < 0 {
			plain = false
			break
		}
	}
	// An assignment in the first position is not a command, so = is quoted.
	if plain && !strings.Contains(s, "=") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Join renders argv as a shell command that runs exactly those words.
func Join(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		q[i] = Quote(a)
	}
	return strings.Join(q, " ")
}

// prefixed reports a command that begins with entry's words, or that starts
// one that does (leads). An entry ending in a space, as in "rm ", is the same.
func prefixed(body, entry string) bool {
	entry = strings.TrimSpace(entry)
	begins := func(s string) bool { return s == entry || strings.HasPrefix(s, entry+" ") }
	return entry != "" && (begins(body) || slices.ContainsFunc(leads(body), begins))
}
