package security

import "strings"

// format is what kind of text a file holds, as far as credentials are written
// differently in it.
//
// `password hunter2` is a setting in an ini file, a node in KDL and an
// ordinary pair of words anywhere else, so the forms that carry no '=' or ':'
// are read only where the format says they are settings. It is a set of bits
// because a file can be more than one: a Dockerfile is also shell.
type format uint32

const (
	// formatUnknown is text with no path: an excerpt, a command's output.
	// Only forms that are unmistakable wherever they stand are read in it.
	formatUnknown    format = 1 << iota
	formatCode              // a path whose format has no form of its own
	formatShell             // a bare word is a literal: scripts, Dockerfiles, units
	formatMake              // ditto, and '+=' and '?=' assign one
	formatDocker            // ENV NAME value
	formatHTTP              // .http, .rest and .hurl requests
	formatIni               // name value
	formatProperties        // name value, with continuation lines
	formatNode              // name "value": KDL, Gradle, Groovy, Ruby
	formatRobot
	formatCSV
	formatXML
	formatYAML
	formatJSON
	formatSQL     // a backslash in single quotes is one
	formatWindows // and here in any: PowerShell and cmd
)

func (f format) has(g format) bool { return f&g != 0 }

var formatByExt = map[string]format{
	".sh": formatShell, ".bash": formatShell, ".zsh": formatShell, ".ksh": formatShell, ".fish": formatShell,
	".csh": formatShell, ".tcsh": formatShell, ".bat": formatShell | formatWindows,
	".cmd": formatShell | formatWindows, ".ps1": formatShell | formatWindows, ".psm1": formatShell | formatWindows,
	".desktop": formatShell, ".service": formatShell, ".tmux": formatShell,
	".mk": formatMake | formatShell, ".mak": formatMake | formatShell, ".make": formatMake | formatShell,
	".dockerfile": formatDocker | formatShell, ".containerfile": formatDocker | formatShell,
	".http": formatHTTP, ".rest": formatHTTP, ".hurl": formatHTTP,
	".ini": formatIni, ".cfg": formatIni, ".cnf": formatIni, ".conf": formatIni,
	".properties": formatProperties,
	".kdl":        formatNode, ".gradle": formatNode, ".groovy": formatNode, ".rb": formatNode,
	".robot": formatRobot, ".resource": formatRobot,
	".csv": formatCSV, ".tsv": formatCSV, ".psv": formatCSV,
	".xml": formatXML, ".config": formatXML, ".csproj": formatXML, ".props": formatXML, ".targets": formatXML,
	".plist": formatXML, ".xaml": formatXML, ".resx": formatXML, ".pom": formatXML, ".nuspec": formatXML,
	".html": formatXML, ".htm": formatXML, ".xhtml": formatXML, ".jsp": formatXML, ".wsdl": formatXML,
	".yaml": formatYAML | formatShell, ".yml": formatYAML | formatShell,
	".sql": formatSQL, ".psql": formatSQL, ".pgsql": formatSQL,
	".json": formatJSON, ".jsonc": formatJSON, ".json5": formatJSON,
}

var formatByBase = map[string]format{
	"dockerfile": formatDocker | formatShell, "containerfile": formatDocker | formatShell,
	"earthfile": formatDocker | formatShell,
	"makefile":  formatMake | formatShell, "gnumakefile": formatMake | formatShell,
	"justfile": formatShell, ".justfile": formatShell,
	".tmux.conf": formatIni | formatShell, "tmux.conf": formatIni | formatShell,
	".bashrc": formatShell, ".zshrc": formatShell, ".profile": formatShell, ".bash_profile": formatShell,
	".cshrc": formatShell, ".tcshrc": formatShell,
}

// formatOf classifies a path by its name alone.
func formatOf(path string) format {
	if path == "" {
		return formatUnknown
	}
	base := path
	if i := strings.LastIndexAny(base, `/\`); i >= 0 {
		base = base[i+1:]
	}
	base = strings.ToLower(base)
	if f, ok := formatByBase[base]; ok {
		return f
	}
	if strings.HasPrefix(base, "dockerfile.") || strings.HasPrefix(base, "containerfile.") {
		return formatDocker | formatShell
	}
	// redis.conf.example and settings.xml.dist are read as what they are an
	// example of.
	for _, s := range envExampleSuffixes {
		base = strings.TrimSuffix(base, s)
	}
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		if f, ok := formatByExt[base[i:]]; ok {
			return f
		}
	}
	return formatCode
}

// measureWords end a name that describes a credential instead of holding one:
// TOKEN_LIMIT, password-file, secretName. qualifierWords do the same at the
// front: maxToken, reset_password.
var measureWords = wordSet(
	"limit", "count", "length", "len", "size", "min", "max", "ttl", "expiry", "expires", "expiration", "expire",
	"timeout", "url", "uri", "endpoint", "file", "path", "dir", "directory", "folder", "name", "names", "type", "kind", "policy",
	"required", "enabled", "disabled", "changed", "modified", "date", "status", "state", "at", "age", "arn", "days", "hours", "minutes", "seconds",
	"prefix", "suffix", "header", "field", "column", "algorithm", "format", "rotation", "manager", "provider",
	"issuer", "store", "hint", "label", "placeholder", "title", "message", "error", "help", "description",
	"regex", "pattern", "rule", "rules", "strength", "ref", "source", "scope", "scopes", "audience", "mode",
	"class", "selector", "budget", "usage", "rate", "interval", "period", "stdin", "prompt",
	"authentication", "encryption", "tokens", "dialog", "command", "process", "cmd", "env", "var", "variable", "generator", "service", "validator")

var qualifierWords = wordSet(
	"max", "min", "num", "number", "count", "total", "use", "uses", "has", "is", "enable", "disable", "require",
	"requires", "show", "hide", "no", "allow", "reset", "forgot", "forgotten", "change", "missing", "invalid", "wrong",
	"permit", "confirm", "next")

func wordSet(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// secretName is the category of a name that holds a credential, for the forms
// that have less syntax to go on than an assignment. It wants a strong name,
// and one that is not about a credential.
func secretName(key string) (Category, bool) {
	if len(key) > maxKeyLen || classifyKey(key) != keyStrong {
		return "", false
	}
	first, last := edgeWords(key)
	if measureWords[last] || first != last && qualifierWords[first] {
		return "", false
	}
	return categoryForKey(key), true
}

// edgeWords are the first and last words of an identifier in lower case, for
// snake, kebab, dotted and camel case.
func edgeWords(key string) (first, last string) {
	key = strings.Trim(key, "_-.$")
	starts := func(i int) bool {
		if isNameSeparator(key[i-1]) {
			return true
		}
		upper := key[i] >= 'A' && key[i] <= 'Z'
		return upper && (key[i-1] < 'A' || key[i-1] > 'Z')
	}
	end := len(key)
	for i := 1; i < len(key); i++ {
		if starts(i) || isNameSeparator(key[i]) {
			end = i
			break
		}
	}
	begin := 0
	for i := len(key) - 1; i > 0; i-- {
		if starts(i) {
			begin = i
			break
		}
	}
	return strings.ToLower(key[:end]), strings.ToLower(key[begin:])
}

func isNameSeparator(c byte) bool { return c == '_' || c == '-' || c == '.' || c == '$' }

// configValue accepts val as the value of the credential key in a format whose
// syntax already says it is a value. Placeholders, references and words that
// are never credentials stay visible.
func configValue(key, val string) bool {
	if !plausibleValue(key, val, true, true, "") || strings.EqualFold(lastSegment(key), val) || strings.EqualFold(key, val) {
		return false
	}
	if looksLikePath(val) || isMarker(val) {
		return false
	}
	// max_tokens is caught by its name; `tokens 4096` only by its value.
	return categoryForKey(key) != CategoryToken || len(val) > 6 || !allDigits(val)
}

// isMarker is a value some later step fills in: @password@, %PASSWORD%,
// __Token__, or a usage text's upper-case PASSWORD.
func isMarker(val string) bool {
	if n := len(val); n > 2 && (val[0] == '@' && val[n-1] == '@' || val[0] == '%' && val[n-1] == '%' ||
		n > 4 && strings.HasPrefix(val, "__") && strings.HasSuffix(val, "__")) {
		return true
	}
	for i := 0; i < len(val); i++ {
		if c := val[i]; c != '_' && c != '-' && (c < 'A' || c > 'Z') {
			return false
		}
	}
	return classifyKey(val) == keyStrong
}

func allDigits(val string) bool {
	for i := 0; i < len(val); i++ {
		if val[i] < '0' || val[i] > '9' {
			return false
		}
	}
	return val != ""
}

// lineAt returns the end of the line that starts at ls, without its
// terminator, and the start of the next one.
func lineAt(text string, ls int) (le, next int) {
	n := strings.IndexByte(text[ls:], '\n')
	if n < 0 {
		return len(text), len(text)
	}
	le, next = ls+n, ls+n+1
	if le > ls && text[le-1] == '\r' {
		le--
	}
	return le, next
}

func skipBlanks(text string, i, end int) int {
	for i < end && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	return i
}

func skipWord(text string, i, end int) int {
	for i < end && !isSpaceByte(text[i]) {
		i++
	}
	return i
}

func skipName(text string, i, end int) int {
	for i < end && isKeyByte(text[i]) {
		i++
	}
	return i
}

// literalAt reads the quoted string or the bare word at i, bounded by end.
// next is where reading goes on after it.
func literalAt(text string, i, end int, f format) (vs, ve, next int, quoted bool) {
	if i >= end {
		return i, i, i, false
	}
	if o := openingQuote(text, i, end); o >= 0 && text[o] != '`' {
		i = o
		j, closed := closingQuote(text, i, end, f)
		if !closed {
			j = trimmedLine(text, i+1, end)
		}
		return i + 1, j, min(j+1, end), true
	}
	ve = skipWord(text, i, end)
	return i, ve, ve, false
}
