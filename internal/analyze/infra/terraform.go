package infra

import (
	"fmt"
	"regexp"
	"strings"
)

// Terraform is read with a bounded block scanner rather than an HCL parser, and
// that is a decision with a reason rather than a shortcut.
//
// Nothing in go.mod parses HCL. Adding hashicorp/hcl would pull a large
// dependency tree into a binary whose redaction path is deliberately
// standard-library-only (see internal/security's package comment), for the sake
// of one thing: the labels on a block header. So this reads block HEADERS —
// `resource "aws_db_instance" "main"` — and stops.
//
// The bound has a useful consequence. A .tf file routinely contains
// `password = "…"`, `default = "…"` on a secret variable, and an inline
// provider credential. This scanner never reads an attribute at all, so there is
// no path from an attribute value into the output. What it gives up is the
// attribute-level detail — which port an `aws_security_group_rule` opens, which
// image an `aws_ecs_task_definition` runs — and that limit is reported as part
// of the format rather than left for a reader to discover.
//
// What it must still get right is which braces are real: a `#` inside a string
// is not a comment, and a heredoc body can contain anything at all including
// unbalanced braces. Both are handled below, because getting either wrong makes
// the depth count drift and turns nested blocks into top-level resources.

var tfBlockHeader = regexp.MustCompile(
	`^\s*(resource|data|module|provider|variable|output|locals|terraform)\b\s*` +
		`(?:"([^"]*)")?\s*(?:"([^"]*)")?`)

// maxTerraformLines bounds one file.
const maxTerraformLines = 100000

func parseTerraform(path string, src []byte) File {
	f := File{Path: path, Format: FormatTerraform}

	var (
		depth      int
		inComment  bool // inside /* … */
		heredoc    string
		vars       KeySet
		lines      = strings.Split(string(src), "\n")
		truncated  bool
		blockLimit = maxUnits
	)
	vars.Type = "terraform-variables"
	vars.Name = fileBase(path)
	refs := tfRefs{f: &f, seen: map[string]struct{}{}}

	for i, raw := range lines {
		if i >= maxTerraformLines {
			truncated = true
			break
		}

		if heredoc != "" {
			// Heredoc bodies are skipped whole. They are the one place in a .tf
			// file where arbitrary text — a script, a policy document, a
			// certificate — sits at what would otherwise look like statement
			// level.
			if strings.TrimSpace(raw) == heredoc {
				heredoc = ""
				continue
			}
			// The body is opaque text, except where it says otherwise: an
			// interpolation is an expression, and a name in it is a reference.
			refs.expr(tfInterpolations(raw, true), i+1)
			continue
		}

		code, delta, nextHeredoc, nextComment := tfScanLine(raw, inComment)
		inComment = nextComment

		if depth == 0 {
			if m := tfBlockHeader.FindStringSubmatch(code); m != nil {
				if len(f.Units)+len(vars.Keys) >= blockLimit {
					truncated = true
					break
				}
				addTerraformBlock(&f, &vars, m, i+1)
				refs.open(m, len(f.Units)-1)
			}
		}
		refs.line(code, depth, i+1)

		depth += delta
		if depth <= 0 {
			refs.close()
		}
		if depth < 0 {
			// A closing brace with nothing open means the scanner's idea of
			// nesting has drifted from the file's — a malformed file, or a
			// construct this reader does not understand. Resetting to zero and
			// carrying on keeps the remaining blocks readable, and the reset is
			// recorded so the file is never reported as fully read.
			depth = 0
			f.Problems = append(f.Problems, Problem{
				Reason: ReasonMalformedYAML,
				Line:   i + 1,
				Detail: "unbalanced braces; block nesting could not be tracked from here",
			})
		}
		heredoc = nextHeredoc
	}

	if truncated {
		f.Problems = append(f.Problems, Problem{
			Reason: ReasonLimit,
			Detail: fmt.Sprintf("stopped after %d blocks or %d lines", blockLimit, maxTerraformLines),
		})
	}
	refs.close()
	if len(vars.Keys) > 0 {
		f.KeySets = append(f.KeySets, vars)
	}
	return f
}

// References.
//
// A block header says what a module declares; an expression says what it uses.
// `var.enable_nat_gateway` in a resource's `count` is the only statement in the
// repository that the variable is read, and without it every variable of every
// module reads as configuration nobody consumes.
//
// What is kept is the NAME after `var.` and the line. Attribute values are still
// never stored: the text of a string is looked at only inside `${ … }` and
// `%{ … }`, where it is an expression, and only names matching the reference
// shape leave this file. The one attribute read as a value is a module's
// `source`, which says which directory or registry module the block
// instantiates; it goes through the same redaction an image reference does.

var (
	tfVarRef    = regexp.MustCompile(`(?:^|[^\w.-])var\.([A-Za-z_][A-Za-z0-9_-]*)`)
	tfAttrName  = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_-]*)\s*=(?:[^=]|$)`)
	tfSourceVal = regexp.MustCompile(`^\s*source\s*=\s*"([^"]*)"\s*$`)
)

// tfMetaArgs are the arguments of a module block that Terraform itself reads;
// every other one sets a variable of the module instantiated.
var tfMetaArgs = map[string]bool{
	"source": true, "version": true, "count": true, "for_each": true,
	"providers": true, "depends_on": true,
}

type tfArg struct {
	name string
	line int
}

// tfRefs follows the top-level block the scan is inside and records the
// references made there.
type tfRefs struct {
	f    *File
	seen map[string]struct{}

	kind  string // the open top-level block's keyword, "" at file level
	block string // its address, as the HCL parser names it
	unit  int    // index in f.Units of an open module block, else -1
	local bool   // the open module block's source is a directory in this repository
	args  []tfArg
}

// open notes the block a header line starts. unit is the index of the unit the
// header has just added, meaningful for a module block only.
func (r *tfRefs) open(m []string, unit int) {
	r.close()
	kind, first, second := m[1], m[2], m[3]
	r.kind, r.unit = kind, -1
	a, okA := cleanName(first)
	b, okB := cleanName(second)
	switch kind {
	case "resource":
		if okA && okB {
			r.block = a + "." + b
		}
	case "data":
		if okA && okB {
			r.block = "data." + a + "." + b
		}
	case "module":
		if okA {
			r.block = "module." + a
			if unit >= 0 && unit < len(r.f.Units) && r.f.Units[unit].Type == "module" && r.f.Units[unit].Name == a {
				r.unit = unit
			}
		}
	case "output":
		if okA {
			r.block = "output." + a
		}
	case "variable":
		if okA {
			r.block = "var." + a
		}
	case "provider":
		if okA {
			r.block = "provider." + a
		}
	}
}

// line reads one line of code: its references, and inside a module or locals
// block the name it assigns. depth is the nesting before the line.
func (r *tfRefs) line(code string, depth, line int) {
	if depth == 1 {
		switch r.kind {
		case "locals":
			if m := tfAttrName.FindStringSubmatch(code); m != nil {
				if n, ok := cleanName(m[1]); ok {
					r.block = "local." + n
				}
			}
		case "module":
			if m := tfSourceVal.FindStringSubmatch(code); m != nil {
				r.source(m[1])
			} else if m := tfAttrName.FindStringSubmatch(code); m != nil && !tfMetaArgs[m[1]] && len(r.args) < maxKeys {
				r.args = append(r.args, tfArg{m[1], line})
			}
		}
	}
	r.expr(tfInterpolations(code, false), line)
}

// source records which module a module block instantiates.
//
// Kept where an image reference is kept, because it plays that part: it is the
// one statement of what the block runs. A source can be a git URL carrying a
// credential, so it is redacted like every other emitted string.
func (r *tfRefs) source(raw string) {
	if r.unit < 0 {
		return
	}
	src := safe(raw)
	if src == "" {
		return
	}
	r.f.Units[r.unit].Image = src
	r.local = strings.HasPrefix(raw, "./") || strings.HasPrefix(raw, "../")
}

// expr records the variable references in expression text.
func (r *tfRefs) expr(text string, line int) {
	if !strings.Contains(text, "var.") {
		return
	}
	for _, m := range tfVarRef.FindAllStringSubmatch(text, -1) {
		r.f.addRead(r.seen, KeyRead{Name: m[1], Line: line, Mechanism: MechanismTerraformVar, Block: r.block})
	}
}

// close ends the open block. A module call's arguments are recorded only when
// its source is a directory of this repository: they set that module's
// variables, which are declared here. The arguments of a registry module name
// variables no file in the repository declares, and recording them would
// report each as a setting that is read and declared nowhere.
func (r *tfRefs) close() {
	if r.kind == "module" && r.local {
		for _, a := range r.args {
			r.f.addRead(r.seen, KeyRead{Name: a.name, Line: a.line, Mechanism: MechanismTerraformModuleArg, Block: r.block})
		}
	}
	r.kind, r.block, r.unit, r.local, r.args = "", "", -1, false, nil
}

// tfInterpolations returns the part of a line that is an expression: everything
// outside a string, and inside one only what sits in `${ … }` or `%{ … }`.
// The rest of a string is replaced by a space, so a sentence that happens to
// say "var.x" is not a reference. heredoc is true for a heredoc body, which
// is one string from end to end.
func tfInterpolations(line string, heredoc bool) string {
	if !strings.Contains(line, "var.") {
		return ""
	}
	var b strings.Builder
	inString := heredoc
	interp := 0 // brace depth inside an interpolation
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case interp > 0:
			switch c {
			case '{':
				interp++
			case '}':
				interp--
			}
			if interp > 0 {
				b.WriteByte(c)
			} else {
				b.WriteByte(' ')
			}
		case inString:
			switch {
			case c == '\\' && i+1 < len(line):
				i++
			case (c == '$' || c == '%') && i+1 < len(line) && line[i+1] == '{':
				interp = 1
				i++
				b.WriteByte(' ')
			case c == '"' && !heredoc:
				inString = false
				b.WriteByte(' ')
			}
		case c == '"':
			inString = true
			b.WriteByte(' ')
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// addTerraformBlock turns one matched header into what it declares.
//
// Variables are collected as a key set rather than as units: a variable is not a
// thing that runs, it is the configuration surface of the module — the same role
// a Helm values file plays, and it belongs next to it in a report.
func addTerraformBlock(f *File, vars *KeySet, m []string, line int) {
	kind, first, second := m[1], m[2], m[3]

	switch kind {
	case "variable":
		if k, ok := newEnvKey(first, line, SourceLiteral, ""); ok {
			if vars.Line == 0 {
				vars.Line = line
			}
			vars.Keys = append(vars.Keys, k)
		}
	case "resource", "data":
		typ, ok := cleanName(first)
		if !ok {
			return
		}
		name, ok := cleanName(second)
		if !ok {
			// A resource with no second label is not valid Terraform, but the
			// type is still a declaration of intent worth listing.
			name = "(unnamed)"
		}
		f.Units = append(f.Units, Unit{Name: name, Type: kind + ":" + typ, Line: line})
	case "module", "provider":
		name, ok := cleanName(first)
		if !ok {
			return
		}
		f.Units = append(f.Units, Unit{Name: name, Type: kind, Line: line})
	case "output", "locals", "terraform":
		// Deliberately not reported. An output is a value this module publishes
		// and `locals`/`terraform` are bookkeeping; none of the three is a
		// service, a dependency or a setting, and listing them would pad the
		// inventory with rows nobody acts on.
	}
}

// tfScanLine strips comments, counts braces outside strings, and detects the
// start of a heredoc.
//
// Returns the line with comments removed but STRING CONTENTS INTACT, because the
// block header's labels are strings and the header regex needs them.
func tfScanLine(line string, inComment bool) (code string, delta int, heredoc string, stillComment bool) {
	var b strings.Builder
	inStr := false

	for i := 0; i < len(line); i++ {
		c := line[i]

		if inComment {
			if c == '*' && i+1 < len(line) && line[i+1] == '/' {
				inComment = false
				i++
			}
			continue
		}

		if inStr {
			b.WriteByte(c)
			switch {
			case c == '\\' && i+1 < len(line):
				i++
				b.WriteByte(line[i])
			case c == '"':
				inStr = false
			}
			continue
		}

		switch {
		case c == '"':
			inStr = true
			b.WriteByte(c)
		case c == '#':
			return b.String(), delta, "", false
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return b.String(), delta, "", false
		case c == '/' && i+1 < len(line) && line[i+1] == '*':
			inComment = true
			i++
		case c == '<' && i+1 < len(line) && line[i+1] == '<':
			// `<<TAG` or `<<-TAG`. Everything from here to the terminator is
			// opaque text, so the rest of this line contributes no braces.
			if tag := heredocTag(line[i+2:]); tag != "" {
				return b.String(), delta, tag, inComment
			}
			b.WriteByte(c)
		case c == '{':
			delta++
			b.WriteByte(c)
		case c == '}':
			delta--
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), delta, "", inComment
}

// heredocTag reads the identifier that opens a heredoc, or "" when what follows
// `<<` is not one (`a << b` is a shift in an expression, not a heredoc).
func heredocTag(rest string) string {
	rest = strings.TrimPrefix(rest, "-")
	end := 0
	for end < len(rest) {
		c := rest[end]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' {
			end++
			continue
		}
		break
	}
	if end == 0 || end > 64 {
		return ""
	}
	// Anything after the tag on the same line means this was not a heredoc
	// opener; a real one ends the line.
	if strings.TrimSpace(rest[end:]) != "" {
		return ""
	}
	return rest[:end]
}

func fileBase(path string) string {
	base := strings.ReplaceAll(path, "\\", "/")
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	if name, ok := cleanName(base); ok {
		return name
	}
	return "variables"
}
