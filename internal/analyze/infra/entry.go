package infra

import (
	"path"
	"strings"
)

// Entry is one source file an ENTRYPOINT/CMD may start, relative to the
// image's build context.
//
// Named is true when the command writes the file (`python app.py`,
// `gunicorn app:app`, `./start.sh`): the image runs that file if the build
// copied it. It is false for a file a tool picks by its own convention
// (`fastapi run` with no path reads main.py or app/main.py; `dotnet X.dll`
// is built from a project whose Program.cs holds Main): a lead, not a fact.
type Entry struct {
	Path  string
	Named bool
}

// EntryCandidates lists, in the order to try them, the files a Dockerfile
// command may run. The caller keeps the first that the build context holds.
// Nothing here reads a value: the command was redacted when it was parsed,
// and a redacted or computed token ($VAR) names no file.
func EntryCandidates(cmd string) []Entry {
	toks := commandTokens(cmd)
	if len(toks) == 0 {
		return nil
	}
	var out []Entry
	named := func(p string) {
		if p = cleanEntry(p); p != "" {
			out = append(out, Entry{Path: p, Named: true})
		}
	}
	guess := func(ps ...string) {
		for _, p := range ps {
			out = append(out, Entry{Path: p})
		}
	}
	prog := path.Base(toks[0])
	args := toks[1:]
	switch prog {
	case "sh", "bash", "/bin/sh", "/bin/bash":
		if len(args) > 0 && args[0] == "-c" {
			if len(args) > 1 {
				return EntryCandidates(args[1])
			}
			return nil
		}
	}
	switch {
	case prog == "python" || prog == "python3" || strings.HasPrefix(prog, "python3."):
		for i, a := range args {
			if a == "-m" && i+1 < len(args) {
				mod := strings.ReplaceAll(args[i+1], ".", "/")
				named(mod + ".py")
				named(mod + "/__main__.py")
				return out
			}
		}
	case prog == "gunicorn" || prog == "uvicorn" || prog == "hypercorn" || prog == "daphne":
		for _, a := range args {
			if strings.HasPrefix(a, "-") || !strings.Contains(a, ":") || strings.Contains(a, "/") {
				continue
			}
			mod := strings.ReplaceAll(a[:strings.Index(a, ":")], ".", "/")
			named(mod + ".py")
			named(mod + "/__init__.py")
			return out
		}
	case prog == "fastapi" && len(args) > 0 && (args[0] == "run" || args[0] == "dev"):
		for _, a := range args[1:] {
			if strings.HasSuffix(a, ".py") {
				named(a)
				return out
			}
		}
		// The FastAPI CLI's own search order when no path is given.
		guess("main.py", "app/main.py", "api/main.py", "app.py", "api.py")
		return out
	case prog == "dotnet" && len(args) > 0 && strings.HasSuffix(args[0], ".dll"):
		proj := strings.TrimSuffix(path.Base(args[0]), ".dll")
		guess("Program.cs", proj+"/Program.cs", "src/"+proj+"/Program.cs")
		return out
	case prog == "java":
		return nil
	}
	// The program itself when it is a file of the image (`./start.sh`,
	// `/app/entrypoint.sh`), then the first argument that is a source file
	// (`node server.js`, `python app.py`, `bun run src/index.ts`).
	if isSourcePath(toks[0]) && (strings.Contains(toks[0], "/") || strings.HasPrefix(toks[0], ".")) {
		named(toks[0])
	}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if isSourcePath(a) {
			named(a)
			if strings.HasPrefix(a, "dist/") || strings.HasPrefix(a, "build/") {
				// A compiled file is built from a source file of the same
				// name under src/.
				base := strings.TrimSuffix(a[strings.Index(a, "/")+1:], path.Ext(a))
				guess("src/"+base+".ts", "src/"+base+".js")
			}
			break
		}
	}
	return out
}

var entryExts = []string{".py", ".js", ".mjs", ".cjs", ".ts", ".sh", ".bash", ".rb", ".php", ".pl", ".go"}

func isSourcePath(t string) bool {
	if strings.ContainsAny(t, "$`*?") || IsRedacted(t) {
		return false
	}
	for _, e := range entryExts {
		if strings.HasSuffix(t, e) && len(t) > len(e) {
			return true
		}
	}
	return false
}

// cleanEntry makes a path the command names relative to the build context:
// an absolute path in the image keeps its last segments for the caller to
// match (the WORKDIR it was copied to is not the context).
func cleanEntry(p string) string {
	p = strings.Trim(p, `"'`)
	if p == "" || strings.ContainsAny(p, "$`*?") {
		return ""
	}
	p = path.Clean(p)
	p = strings.TrimPrefix(p, "/")
	if p == "." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

// commandTokens splits an ENTRYPOINT/CMD in either form: the exec form
// (`["gunicorn", "app:app"]`) or the shell form (`gunicorn app:app`).
func commandTokens(cmd string) []string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, "[") {
		var out []string
		for _, t := range strings.Split(strings.Trim(cmd, "[]"), ",") {
			t = strings.TrimSpace(t)
			t = strings.Trim(t, `"'`)
			if t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	return strings.Fields(cmd)
}
