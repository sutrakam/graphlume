package db

import (
	"strings"

	"github.com/sutrakam/graphlume/internal/relazy"
)

// Use sites in a file that does not declare the model.
//
// A model is declared in one file and queried from many: the controller,
// the service, the context module. Each extractor therefore reads two
// things. Declarations (class -> table, by the ORM's own naming rule) are
// staged on the model's line, and the whole-run binding pass
// (internal/registry) gathers them into one repository-wide registry. A use
// whose receiver this file does not declare is staged as a reference to the
// model, EntityRef(module, Class), and bound against that registry.
//
// Where the language states where the class comes from (a Python or
// TypeScript import), module is that import path. Where it does not (Ruby's
// autoload, a PHP or Java class in scope, an Elixir alias), the capitalised
// name is all the file gives, and module is ormGuess: the reference binds
// only if some file declares a model of that name for the same ORM, and is
// otherwise not reported at all.

const (
	// ormGuess is the module of a reference known only by its class name.
	ormGuess = "?"
	// ormFallback precedes a conventional table name carried with a
	// reference to a type the source states is an entity.
	ormFallback = "~"
)

// GuessModule is ormGuess, for the JPQL reader in internal/analyze.
const GuessModule = ormGuess

var ormTypeNameRe = relazy.New(`[A-Z]\w*`)

// ormGuessSites reads `Name<sep>method…` where Name is a capitalised name
// this file does not declare (local) and the chain's methods are the ORM's.
// sep is "." or "::". The chain is classified strictly (ormClassifyStrict).
func ormGuessSites(framework string, lines []string, local map[string]bool, sep string, ms ormMethods) []ORMStatement {
	var out []ORMStatement
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if ormCommentLine(t) || !strings.Contains(line, sep) {
			continue
		}
		for _, ix := range ormTypeNameRe.FindAllStringIndex(line, -1) {
			at, end := ix[0], ix[1]
			if at > 0 {
				c := line[at-1]
				if isWordByte(c) || c == '.' || c == '@' || c == '"' || c == '\'' || c == '>' {
					continue
				}
			}
			name := line[at:end]
			if local[name] {
				continue
			}
			rest := line[end:]
			if !strings.HasPrefix(rest, sep) || len(rest) <= len(sep) || !isLowerByte(rest[len(sep)]) {
				continue
			}
			chain := rest
			for j := i + 1; j < len(lines) && j <= i+5; j++ {
				n := strings.TrimSpace(lines[j])
				if !strings.HasPrefix(n, ".") && !strings.HasPrefix(n, "->") {
					break
				}
				chain += " " + n
			}
			method, access := ormClassifyStrict(chain, ms)
			if access == "" {
				continue
			}
			if st, ok := emit(framework, framework+"."+method, access, i+1, true, EntityRef(ormGuess, name)); ok {
				out = append(out, st)
			}
		}
	}
	return out
}

func isLowerByte(c byte) bool { return c == '_' || c >= 'a' && c <= 'z' }

// ormClassifyStrict classifies a chain that starts at an unproven receiver.
// The chain is read method by method and stops at the first one that is not
// the ORM's, so `Article.find(id).comments.create(x)` is a read of articles
// and not a write: what follows `comments` is another model's. One unknown
// method directly after the receiver is let through when an ORM method
// follows it, which is how a scope or a custom finder is used
// (`Article.published.order(:id)`).
func ormClassifyStrict(chain string, ms ormMethods) (string, Access) {
	readM := ""
	depth := 0
	n := 0
	for i := 0; i < len(chain); i++ {
		c := chain[i]
		switch c {
		case '(', '[', '{':
			depth++
			continue
		case ')', ']', '}':
			depth--
			if depth < 0 {
				i = len(chain)
			}
			continue
		}
		if depth != 0 {
			continue
		}
		sepLen := 0
		switch {
		case c == '.':
			sepLen = 1
		case c == ':' && i+1 < len(chain) && chain[i+1] == ':':
			sepLen = 2
		case c == '-' && i+1 < len(chain) && chain[i+1] == '>':
			sepLen = 2
		case c == ' ' || c == '\t' || c == '!' || c == '?' || c == '&':
			continue
		default:
			if n == 0 {
				return "", ""
			}
			i = len(chain)
			continue
		}
		j := i + sepLen
		for j < len(chain) && (chain[j] == ' ' || chain[j] == '\t') {
			j++
		}
		k := j
		for k < len(chain) && isWordByte(chain[k]) {
			k++
		}
		if k == j {
			break
		}
		name := chain[j:k]
		i = k - 1
		n++
		access := Access("")
		switch {
		case ms.write[name]:
			access = AccessWrite
		case ms.both[name]:
			access = AccessReadWrite
		case ms.read[name]:
			access = AccessRead
		case ms.dyn != nil:
			access = ms.dyn(name)
		}
		switch access {
		case AccessWrite, AccessReadWrite:
			return name, access
		case AccessRead:
			if readM == "" {
				readM = name
			}
		default:
			if n > 1 {
				i = len(chain)
			}
		}
	}
	if readM != "" {
		return readM, AccessRead
	}
	return "", ""
}
