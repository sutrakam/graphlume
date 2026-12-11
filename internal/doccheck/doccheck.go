// Package doccheck holds the documentation to the command tree. It finds
// `graphlume <command> --flag` mentions in Markdown code and reports the ones
// that name a command or a flag the CLI does not have.
package doccheck

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Mention is one invocation of graphlume found in a document.
type Mention struct {
	Line  int      // 1-based line in the document
	Words []string // the words after "graphlume", up to the end of the command
	Text  string   // the source text of the mention
}

// Problem is a mention that disagrees with the command tree.
type Problem struct {
	File    string
	Line    int
	Mention string
	Reason  string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", p.File, p.Line, p.Mention, p.Reason)
}

// Extract returns the graphlume invocations in the code of a Markdown
// document: every line of a fenced block that starts with `graphlume` (after an
// optional shell prompt) and every inline code span that does.
func Extract(md string) []Mention {
	var out []Mention
	fence := false
	for i, line := range strings.Split(md, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			fence = !fence
			continue
		}
		if fence {
			if m, ok := mention(trim, i+1); ok {
				out = append(out, m)
			}
			continue
		}
		parts := strings.Split(line, "`")
		for k := 1; k < len(parts); k += 2 {
			if m, ok := mention(strings.TrimSpace(parts[k]), i+1); ok {
				out = append(out, m)
			}
		}
	}
	return out
}

func mention(s string, line int) (Mention, bool) {
	s = strings.TrimPrefix(strings.TrimPrefix(s, "$ "), "> ")
	if !strings.HasPrefix(s, "graphlume ") {
		return Mention{}, false
	}
	// A pipeline, list or comment ends the command.
	for _, sep := range []string{" | ", " && ", " || ", " ; ", " # ", " > ", " >> ", " 2>", " (", "$(", "`"} {
		if j := strings.Index(s, sep); j >= 0 {
			s = s[:j]
		}
	}
	words := strings.Fields(s)[1:]
	if len(words) == 0 {
		return Mention{}, false
	}
	// "graphlume dev (commit ...)" is the version command's output, not a command.
	if len(words) == 1 && words[0] == "dev" {
		return Mention{}, false
	}
	// Output that starts with a version ("graphlume 1.2.0", "graphlume v1.1.0
	// → v1.2.0 at ...") names no command: no command is named like a version.
	if versionLike(words[0]) {
		return Mention{}, false
	}
	return Mention{Line: line, Words: words, Text: strings.Join(append([]string{"graphlume"}, words...), " ")}, true
}

// Check compares one mention with the tree under root.
func Check(root *cobra.Command, m Mention) string {
	cmd := root
	var flags []string
	for i := 0; i < len(m.Words); i++ {
		w := m.Words[i]
		if strings.HasPrefix(w, "-") {
			flags = append(flags, w)
			// A flag that takes a value consumes the next word.
			if name, ok := flagName(w); ok && !strings.Contains(w, "=") {
				if f := lookup(cmd, name); f != nil && f.NoOptDefVal == "" && i+1 < len(m.Words) {
					i++
				}
			}
			continue
		}
		if next := child(cmd, w); next != nil {
			cmd = next
		} else if cmd == root && isCommandWord(w) {
			return fmt.Sprintf("no command %q", w)
		}
	}
	for _, w := range flags {
		name, ok := flagName(w)
		if !ok {
			continue
		}
		if !hasFlag(cmd, name) {
			return fmt.Sprintf("%q has no flag %s", cmd.CommandPath(), name)
		}
	}
	return ""
}

func lookup(cmd *cobra.Command, name string) *pflag.Flag {
	for _, fs := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags(), cmd.PersistentFlags()} {
		if fs == nil {
			continue
		}
		if len(name) == 1 {
			if f := fs.ShorthandLookup(name); f != nil {
				return f
			}
		} else if f := fs.Lookup(name); f != nil {
			return f
		}
	}
	return nil
}

// isCommandWord reports whether a word in command position reads as a command
// name rather than a placeholder or a path.
func isCommandWord(w string) bool {
	if w == "" || w[0] < 'a' || w[0] > 'z' {
		return false
	}
	for _, r := range w {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func child(cmd *cobra.Command, name string) *cobra.Command {
	for _, c := range cmd.Commands() {
		if c.Name() == name {
			return c
		}
		for _, a := range c.Aliases {
			if a == name {
				return c
			}
		}
	}
	return nil
}

// flagName returns the flag a word names: "--limit=5" is "limit", "-n" is "n".
// A placeholder such as "--<flag>" or "--flag..." is not a flag.
func flagName(w string) (string, bool) {
	w = strings.Trim(w, "`,.;)\"'")
	if w == "--" || w == "-" {
		return "", false
	}
	var name string
	switch {
	case strings.HasPrefix(w, "--"):
		name = w[2:]
	case strings.HasPrefix(w, "-") && len(w) >= 2:
		name = w[1:2]
	default:
		return "", false
	}
	if j := strings.IndexAny(name, "=["); j >= 0 {
		name = name[:j]
	}
	if name == "" || name[0] >= '0' && name[0] <= '9' {
		return "", false // "-1" is a number
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return "", false
		}
	}
	return name, true
}

func hasFlag(cmd *cobra.Command, name string) bool {
	if name == "help" || name == "h" {
		return true
	}
	if name == "version" && cmd.Root().Version != "" {
		return true
	}
	return lookup(cmd, name) != nil
}

// versionLike reports whether w reads as a version: a digit, or v and a digit.
func versionLike(w string) bool {
	w = strings.TrimPrefix(w, "v")
	return w != "" && w[0] >= '0' && w[0] <= '9'
}
