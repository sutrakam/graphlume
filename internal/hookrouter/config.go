package hookrouter

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/security"
)

// ConfigFile is the pipeline's configuration, relative to the project.
const ConfigFile = ".graphlume/pipeline.toml"

const maxConfigBytes = 64 << 10

// Config is .graphlume/pipeline.toml.
//
// The file is the repository's as far as this package is concerned, so nothing
// in it can run, allow or reach anything: it chooses among commands Claude
// already asked to run which are wrapped, and how much of their output is
// shown.
type Config struct {
	MaxOutputTokens int
	ReadMinLines    int
	ReadGuard       bool
	ReadRewrite     string
	GrepGuard       bool
	RepeatGuard     bool
	HookMode        string
	Wrap            []string
	Exclude         []string
}

// Read rewrite modes (pipeline.toml read_rewrite).
const (
	// RewriteOff: a long whole-file Read is answered with the outline.
	RewriteOff = "off"
	// RewriteTargeted: when the session's last GraphLume answer named a
	// definition in the file, the Read is narrowed to it instead. Experimental:
	// promoted to default only on a paired agent evaluation's result.
	RewriteTargeted = "targeted"
)

// DefaultConfig is the configuration of a project that has no file.
func DefaultConfig() Config {
	return Config{
		MaxOutputTokens: 1200, ReadMinLines: 250, ReadGuard: true, ReadRewrite: RewriteOff, GrepGuard: true, RepeatGuard: true, HookMode: ModeDeny,
		Wrap: []string{"go test", "go build", "go vet", "pytest", "ruff", "vitest", "jest", "npm test", "npm run",
			"pnpm test", "yarn test", "bun test", "tsc", "eslint", "git status", "git log", "git show", "make",
			"cargo test", "cargo nextest", "cargo build", "cargo check", "cargo clippy", "golangci-lint run", "mvn test", "mvn verify",
			"gradle test", "gradle build", "gradle check", "dotnet test", "dotnet build", "rspec", "phpunit", "docker build", "docker buildx build"},
		Exclude: []string{"graphlume", "rm ", "sudo ", "chmod ", "chown "},
	}
}

// DefaultFile is the file `init --claude` writes.
func DefaultFile() string {
	c := DefaultConfig()
	list := func(v []string) string {
		q := make([]string, len(v))
		for i, s := range v {
			q[i] = strconv.Quote(s)
		}
		return "[" + strings.Join(q, ", ") + "]"
	}
	return fmt.Sprintf(`# How 'graphlume hook' treats Claude Code's tool calls in this project.

# Most of a wrapped command's output that reaches the agent, in tokens
# (estimated as bytes / 4).
max_output_tokens = %d

# A whole-file Read of an indexed file longer than this is answered with the
# file's outline instead; a Read with offset or limit always goes through.
read_guard_enabled = %t
read_guard_min_lines = %d

# Experimental. "targeted": when GraphLume just named a definition in the
# file, narrow the Read to it (no permission is decided) instead of answering
# with the outline; a whole-file Write of that file is then refused until it
# has been read in full. "off" (the default) keeps the outline.
read_rewrite = "%s"

# A Grep for one exact indexed identifier runs as asked, with its definitions
# and callers from the index added to it.
grep_guard_enabled = %t

# Lines of a shell command's output that the same agent was already shown in the
# last 30 minutes, 20 or more in a row and unchanged, are left out with a note.
# The same command run again is answered whole.
repeat_guard_enabled = %t

# How a Read of a long indexed file is answered. "deny" (the default; the name
# is older than what it does) runs the Read narrowed to its first lines, with
# the outline. "enrich" runs it as asked and adds the outline, answers a Glob
# for an indexed name too, and notes a Read of a file that was only partly
# parsed. In both, a search gets a reminder after 3, 6, 12 ... searches
# without a GraphLume call, and no call is denied for what the index knows.
hook_mode = "%s"

# Commands (by leading words) run under 'graphlume hook wrap'. A program that
# only starts another is seen through: "pytest" is also 'python -m pytest' and
# 'uv run pytest', "jest" 'npx jest', "gradle test" './gradlew test'. One that
# watches files, as 'vitest' does without 'run', is never wrapped.
wrap_commands = %s

# Commands never touched. An entry ending in a space matches that program only.
exclude_commands = %s
`, c.MaxOutputTokens, c.ReadGuard, c.ReadMinLines, c.ReadRewrite, c.GrepGuard, c.RepeatGuard, c.HookMode, list(c.Wrap), list(c.Exclude))
}

// LoadConfig reads the project's configuration; a missing file is the
// defaults. On an error the defaults are returned with it.
func LoadConfig(root string) (Config, error) {
	data, _, err := security.ReadFileContained(root, filepath.FromSlash(ConfigFile), security.WithMaxBytes(maxConfigBytes))
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return DefaultConfig(), err
	}
	c, err := parseConfig(string(data))
	if err != nil {
		return DefaultConfig(), fmt.Errorf("%s: %w", ConfigFile, err)
	}
	return c, nil
}

// parseConfig reads the part of TOML this file needs: top-level keys holding
// an integer, a boolean or an array of strings. A key it does not know is
// left alone, so an older build reads a newer file.
func parseConfig(text string) (Config, error) {
	c := DefaultConfig()
	p := tomlParser{s: strings.TrimPrefix(text, "\ufeff"), line: 1}
	for {
		key, val, ok, err := p.next()
		if err != nil {
			return c, fmt.Errorf("line %d: %w", p.line, err)
		}
		if !ok {
			return c, nil
		}
		if err := c.set(key, val); err != nil {
			return c, err
		}
	}
}

func (c *Config) set(key string, val any) error {
	num := func(into *int, least int) error {
		n, ok := val.(int)
		if !ok || n < least || n > 1_000_000 {
			return fmt.Errorf("%s: want a number from %d to 1000000", key, least)
		}
		*into = n
		return nil
	}
	boolean := func(into *bool) error {
		b, ok := val.(bool)
		if !ok {
			return fmt.Errorf("%s: want true or false", key)
		}
		*into = b
		return nil
	}
	list := func(into *[]string) error {
		v, ok := val.([]string)
		if !ok {
			return fmt.Errorf("%s: want a list of strings", key)
		}
		for _, s := range v {
			if strings.TrimSpace(s) == "" {
				return fmt.Errorf("%s: an entry is empty", key)
			}
		}
		*into = v
		return nil
	}
	switch key {
	case "max_output_tokens":
		return num(&c.MaxOutputTokens, 50)
	case "read_guard_min_lines":
		return num(&c.ReadMinLines, 1)
	case "read_guard_enabled":
		return boolean(&c.ReadGuard)
	case "read_rewrite":
		s, ok := val.(string)
		if !ok || (s != RewriteOff && s != RewriteTargeted) {
			return fmt.Errorf("%s: want %q or %q", key, RewriteOff, RewriteTargeted)
		}
		c.ReadRewrite = s
		return nil
	case "grep_guard_enabled":
		return boolean(&c.GrepGuard)
	case "repeat_guard_enabled":
		return boolean(&c.RepeatGuard)
	case "hook_mode":
		s, ok := val.(string)
		if !ok || (s != ModeDeny && s != ModeEnrich) {
			return fmt.Errorf("%s: want %q or %q", key, ModeDeny, ModeEnrich)
		}
		c.HookMode = s
		return nil
	case "wrap_commands":
		return list(&c.Wrap)
	case "exclude_commands":
		return list(&c.Exclude)
	}
	return nil
}

type tomlParser struct {
	s    string
	i    int
	line int
}

// space skips blanks and comments, and newlines too when across is set.
func (p *tomlParser) space(across bool) {
	for p.i < len(p.s) {
		switch ch := p.s[p.i]; {
		case ch == ' ' || ch == '\t' || ch == '\r':
			p.i++
		case ch == '#':
			for p.i < len(p.s) && p.s[p.i] != '\n' {
				p.i++
			}
		case ch == '\n' && across:
			p.i++
			p.line++
		default:
			return
		}
	}
}

func (p *tomlParser) next() (key string, val any, ok bool, err error) {
	p.space(true)
	if p.i >= len(p.s) {
		return "", nil, false, nil
	}
	if p.s[p.i] == '[' {
		return "", nil, false, errors.New("tables are not used in this file")
	}
	start := p.i
	for p.i < len(p.s) && (p.s[p.i] == '_' || p.s[p.i] == '-' || p.s[p.i] >= 'a' && p.s[p.i] <= 'z' ||
		p.s[p.i] >= 'A' && p.s[p.i] <= 'Z' || p.s[p.i] >= '0' && p.s[p.i] <= '9') {
		p.i++
	}
	key = p.s[start:p.i]
	p.space(false)
	if key == "" || p.i >= len(p.s) || p.s[p.i] != '=' {
		return "", nil, false, errors.New("want key = value")
	}
	p.i++
	p.space(false)
	if val, err = p.value(); err != nil {
		return "", nil, false, fmt.Errorf("%s: %w", key, err)
	}
	p.space(false)
	if p.i < len(p.s) && p.s[p.i] != '\n' {
		return "", nil, false, fmt.Errorf("%s: text after the value", key)
	}
	return key, val, true, nil
}

func (p *tomlParser) value() (any, error) {
	if p.i >= len(p.s) {
		return nil, errors.New("no value")
	}
	switch p.s[p.i] {
	case '"', '\'':
		return p.str()
	case '[':
		p.i++
		out := []string{}
		for {
			p.space(true)
			if p.i >= len(p.s) {
				return nil, errors.New("the list is not closed")
			}
			if p.s[p.i] == ']' {
				p.i++
				return out, nil
			}
			if p.s[p.i] != '"' && p.s[p.i] != '\'' {
				return nil, errors.New("a list holds strings only")
			}
			s, err := p.str()
			if err != nil {
				return nil, err
			}
			out = append(out, s)
			p.space(true)
			if p.i < len(p.s) && p.s[p.i] == ',' {
				p.i++
			} else if p.i < len(p.s) && p.s[p.i] != ']' {
				return nil, errors.New("want a comma between entries")
			}
		}
	}
	start := p.i
	for p.i < len(p.s) && !strings.ContainsRune(" \t\r\n#", rune(p.s[p.i])) {
		p.i++
	}
	word := p.s[start:p.i]
	switch word {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	n, err := strconv.Atoi(strings.ReplaceAll(word, "_", ""))
	if err != nil {
		return nil, fmt.Errorf("%q is not a value this file uses", word)
	}
	return n, nil
}

func (p *tomlParser) str() (string, error) {
	quote := p.s[p.i]
	end := p.i + 1
	for end < len(p.s) && p.s[end] != quote && p.s[end] != '\n' {
		if quote == '"' && p.s[end] == '\\' {
			end++
		}
		end++
	}
	if end >= len(p.s) || p.s[end] != quote {
		return "", errors.New("the string is not closed")
	}
	raw := p.s[p.i : end+1]
	p.i = end + 1
	if quote == '\'' {
		return raw[1 : len(raw)-1], nil
	}
	s, err := strconv.Unquote(raw)
	if err != nil {
		return "", fmt.Errorf("%s: not a string", raw)
	}
	return s, nil
}
