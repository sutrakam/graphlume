package hookrouter

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/hookindex"
)

// searchProgram is how a shell search program reads its arguments: the short
// and long options that take a value, and those that change what a match is
// (any case, inverted), after which the index's answer is not the one asked.
type searchProgram struct {
	shortValue string
	longValue  map[string]bool
	changes    string
	longChange map[string]bool
}

var searchPrograms = map[string]searchProgram{
	"grep": {
		shortValue: "ABCDdefm",
		longValue: map[string]bool{"--regexp": true, "--file": true, "--after-context": true, "--before-context": true, "--context": true,
			"--max-count": true, "--devices": true, "--directories": true, "--binary-files": true, "--label": true, "--include": true,
			"--exclude": true, "--exclude-dir": true, "--exclude-from": true, "--color": true, "--colour": true, "--group-separator": true},
		changes:    "iyv",
		longChange: map[string]bool{"--ignore-case": true, "--invert-match": true, "--files-without-match": true},
	},
	"rg": {
		shortValue: "ABCEMTdefgjmrt",
		longValue: map[string]bool{"--regexp": true, "--file": true, "--after-context": true, "--before-context": true, "--context": true,
			"--max-count": true, "--max-depth": true, "--max-columns": true, "--max-filesize": true, "--glob": true, "--iglob": true,
			"--type": true, "--type-not": true, "--type-add": true, "--type-clear": true, "--encoding": true, "--threads": true,
			"--replace": true, "--sort": true, "--sortr": true, "--color": true, "--colors": true, "--pre": true, "--pre-glob": true,
			"--path-separator": true, "--context-separator": true, "--field-match-separator": true, "--field-context-separator": true,
			"--ignore-file": true, "--engine": true, "--dfa-size-limit": true, "--regex-size-limit": true, "--max-columns-preview": true},
		changes: "iv",
		longChange: map[string]bool{"--ignore-case": true, "--invert-match": true, "--files": true, "--files-without-match": true,
			"--type-list": true},
	},
}

// shellSearch adds the index's answer to a grep or rg that the agent runs
// through the shell for one indexed name in this project. The command always
// runs as written, whatever hook_mode says: the answer is only context added
// to it, and anything this cannot read for certain gets nothing.
func (r *Router) shellSearch(ctx context.Context, in Input, cmd string) *Output {
	if !r.Config.GrepGuard || len(cmd) > maxCommand || ctx.Err() != nil {
		return nil
	}
	c, ok := parse(cmd)
	if !ok {
		return nil
	}
	prog, ok := searchPrograms[strings.TrimSuffix(filepath.Base(c.args[0]), ".exe")]
	if !ok {
		return nil
	}
	pattern, paths, ok := prog.read(c.args[1:])
	if !ok || !identifier.MatchString(pattern) {
		return nil
	}
	base, ok := r.searchDir(in, c.cd)
	if !ok {
		return nil
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	for _, p := range paths {
		if strings.ContainsAny(p, "$~") {
			return nil
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(base, p)
		}
		if _, ok := hookindex.Rel(r.Root, p); !ok {
			return nil
		}
	}
	text, _, ok := r.lookupAnswer(ctx, pattern, fmt.Sprintf("GraphLume: %s is an indexed definition; the index has where it is defined and called. "+
		"Your search runs as written; this is only added to it. "+callersCaveat+"\n", pattern), true)
	if !ok || ctx.Err() != nil {
		return nil
	}
	return &Output{Specific{Event: Event, Context: text}}
}

// searchDir is the directory a search runs in: cwd (the project when there is
// none), or the directory a leading `cd` names.
func (r *Router) searchDir(in Input, cd string) (string, bool) {
	base := in.CWD
	if base == "" {
		base = r.Root
	}
	if cd == "" {
		return base, true
	}
	ws, ok := words(cd)
	if !ok || len(ws) != 2 || ws[1].text == "" || strings.ContainsAny(ws[1].text, "$~") || ws[1].text == "-" {
		return "", false
	}
	dir := ws[1].text
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	return dir, true
}

// read finds the one pattern and the paths in a search's arguments. It is
// false when there is not exactly one pattern, when patterns come from a
// file, and when an option changes what a match is.
func (p searchProgram) read(args []string) (pattern string, paths []string, ok bool) {
	var patterns, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a, "=")
			if p.longChange[name] || name == "--file" {
				return "", nil, false
			}
			if !p.longValue[name] {
				continue
			}
			if !hasVal {
				if i+1 == len(args) {
					return "", nil, false
				}
				i++
				val = args[i]
			}
			if name == "--regexp" {
				patterns = append(patterns, val)
			}
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				ch := a[j]
				if strings.IndexByte(p.changes, ch) >= 0 || ch == 'f' {
					return "", nil, false
				}
				if strings.IndexByte(p.shortValue, ch) < 0 {
					continue
				}
				val := a[j+1:]
				if val == "" {
					if i+1 == len(args) {
						return "", nil, false
					}
					i++
					val = args[i]
				}
				if ch == 'e' {
					patterns = append(patterns, val)
				}
				break
			}
		default:
			positional = append(positional, a)
		}
	}
	if len(patterns) == 0 {
		if len(positional) == 0 {
			return "", nil, false
		}
		patterns, positional = positional[:1], positional[1:]
	}
	if len(patterns) != 1 {
		return "", nil, false
	}
	return patterns[0], positional, true
}
