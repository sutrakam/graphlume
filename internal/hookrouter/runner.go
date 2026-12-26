package hookrouter

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/binname"
)

// RunsWrapper reports a command line that runs something under 'hook wrap',
// or 'exec', its other name.
func RunsWrapper(line string) bool {
	f := strings.Fields(line)
	for i, w := range f {
		if !binname.IsOurs(filepath.Base(strings.Trim(w, `"'`))) || i+1 == len(f) {
			continue
		}
		if f[i+1] == "exec" || i+2 < len(f) && f[i+1] == "hook" && f[i+2] == "wrap" {
			return true
		}
	}
	return false
}

// runners are programs that only start another: what follows these words, and
// flags from the list, is the command that prints.
var runners = []struct {
	words []string
	flags string // flags that take no value, and may stand in between
}{
	{[]string{"npx"}, "-y --yes --no --no-install -q --quiet"},
	{[]string{"bunx"}, "--bun"},
	{[]string{"npm", "exec"}, "-y --yes --no -q --"},
	{[]string{"pnpm", "exec"}, ""},
	{[]string{"pnpm", "dlx"}, ""},
	{[]string{"yarn", "exec"}, ""},
	{[]string{"yarn", "dlx"}, "-q"},
	{[]string{"bun", "x"}, "--bun"},
	{[]string{"uv", "run"}, "--frozen --locked --no-sync --isolated --all-extras --all-groups --dev --no-dev -q --quiet --"},
	{[]string{"uvx"}, "-q --quiet"},
	{[]string{"poetry", "run"}, ""},
	{[]string{"pipenv", "run"}, ""},
	{[]string{"pdm", "run"}, ""},
	{[]string{"hatch", "run"}, ""},
	{[]string{"rye", "run"}, ""},
	{[]string{"bundle", "exec"}, ""},
}

// nodeTools are looked for behind a package manager with no word between:
// `yarn jest` runs the jest of the project.
var nodeTools = map[string]bool{"jest": true, "vitest": true, "tsc": true, "eslint": true}

// ran is the command that prints: args without the programs that only start
// it, its own directory, and, for Maven and Gradle, the flags before the goal.
// It is nil when that cannot be told, or is a command Claude Code looks at by
// name.
func ran(args []string) []string {
	for range 3 { // `uv run python -m pytest`
		rest := started(args)
		if rest == nil {
			break
		}
		args = rest
	}
	if len(args) == 0 {
		return nil
	}
	name := strings.TrimSuffix(filepath.Base(args[0]), ".exe")
	if name == "git" || neverWrapped[name] {
		return nil
	}
	args = append([]string{name}, args[1:]...)
	switch name {
	case "gradlew":
		args[0] = "gradle"
	case "mvnw":
		args[0] = "mvn"
	case "yarn", "bun", "pnpm":
		if len(args) > 2 && args[1] == "run" && args[2] == "test" {
			return append([]string{name}, args[2:]...)
		}
		return args
	default:
		return args
	}
	return args
}

// started is the command the program at the front of args starts, or nil.
func started(args []string) []string {
	name := strings.TrimSuffix(filepath.Base(args[0]), ".exe")
	if name == "py" || strings.HasPrefix(name, "python") && strings.Trim(name[len("python"):], "0123456789.") == "" {
		if len(args) > 2 && args[1] == "-m" {
			return args[2:]
		}
		return nil
	}
	if (name == "yarn" || name == "pnpm" || name == "bun") && len(args) > 1 && nodeTools[args[1]] {
		return args[1:]
	}
	for _, r := range runners {
		if name != r.words[0] || len(args) < len(r.words) || !slices.Equal(args[1:len(r.words)], r.words[1:]) {
			continue
		}
		rest, flags := args[len(r.words):], strings.Fields(r.flags)
		for len(rest) > 0 && slices.Contains(flags, rest[0]) {
			rest = rest[1:]
		}
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			return nil // a flag whose value cannot be told from the command
		}
		return rest
	}
	return nil
}

// valued are the flags of Maven and Gradle that take the next word.
var valued = map[string]bool{"-pl": true, "--projects": true, "-f": true, "--file": true, "-rf": true, "--resume-from": true, "-s": true, "--settings": true,
	"-T": true, "--threads": true, "-P": true, "-p": true, "--project-dir": true, "-x": true, "--exclude-task": true, "-I": true, "--init-script": true,
	"-b": true, "--tests": true, "-g": true, "--max-workers": true, "--console": true}

// goals are what a Maven or Gradle command is told to do.
func goals(args []string) []string {
	var out []string
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case valued[a]:
			i++
		case !strings.HasPrefix(a, "-"):
			out = append(out, a[strings.LastIndexByte(a, ':')+1:])
		}
	}
	return out
}

// leads are the ways a simple command may be named in wrap_commands and
// exclude_commands: as it is written, and as what it comes to.
func leads(body string) []string {
	out := []string{body}
	ws, ok := words(body)
	if !ok || len(ws) == 0 {
		return out
	}
	args := make([]string, len(ws))
	for i, w := range ws {
		args[i] = w.text
	}
	args = ran(args)
	if args == nil {
		return out
	}
	if args[0] == "mvn" || args[0] == "gradle" {
		for _, g := range goals(args) {
			out = append(out, args[0]+" "+g)
		}
	}
	return append(out, strings.Join(args, " "))
}

// staysOpen reports a command that watches files, or reads what a person
// types, or prints a file rather than what it did: shortened, or held back
// until it ends, its output would be of no use.
func staysOpen(args []string) bool {
	has := func(names ...string) bool {
		return slices.ContainsFunc(args[1:], func(a string) bool {
			for _, n := range names {
				if a == n || strings.HasPrefix(a, n+"=") && a != n+"=false" {
					return true
				}
			}
			return false
		})
	}
	if args[0] == "git" {
		// `git show REV:path` prints the file.
		return len(args) > 2 && args[1] == "show" && slices.ContainsFunc(args[2:], func(a string) bool {
			return strings.Contains(a, ":") && !strings.HasPrefix(a, "-") && !strings.HasPrefix(a, ":")
		})
	}
	args = ran(args)
	if len(args) == 0 {
		return false
	}
	if has("--watch", "--watchAll", "--watch-all", "--watch-files") {
		return true
	}
	switch args[0] {
	case "vitest":
		// On its own it watches, unless told to run once.
		once := has("--run") || slices.ContainsFunc(args[1:], func(a string) bool { return strings.HasPrefix(a, "--watch=false") || a == "--no-watch" })
		return !once && (len(args) == 1 || args[1] != "run" && args[1] != "list")
	case "tsc":
		return has("-w")
	case "pytest":
		return has("-f", "--looponfail", "--pdb", "--trace")
	case "gradle":
		return has("-t", "--continuous") || slices.ContainsFunc(goals(args), func(g string) bool { return g == "run" || strings.HasSuffix(g, "Run") })
	case "mvn":
		return slices.ContainsFunc(goals(args), func(g string) bool { return g == "run" || g == "dev" })
	case "docker":
		// The build's context or its file from the standard input, or the
		// image itself to the standard output.
		return len(args) > 1 && (args[1] == "build" || args[1] == "buildx") && has("-", "-o", "--output", "-f=-", "--file=-", "-it", "-i")
	case "yarn", "bun":
		script := args[1:]
		if len(script) > 0 && script[0] == "run" {
			script = script[1:]
		}
		return len(script) > 0 && slices.ContainsFunc(strings.FieldsFunc(script[0], func(c rune) bool { return c == ':' || c == '-' || c == '_' }),
			func(part string) bool {
				return slices.Contains([]string{"dev", "start", "serve", "server", "watch", "storybook", "preview"}, part)
			})
	}
	return false
}
