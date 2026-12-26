package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// instructionsMax is the size past which an instruction file is worth a
	// warning. An agent is sent the whole file with every request: 16 KB is
	// about 4,000 tokens each time.
	instructionsMax = 16 << 10
	// instructionsImports is how deep Claude Code follows @path imports.
	instructionsImports = 5
	// instructionsRead bounds one file read here.
	instructionsRead = 4 << 20
)

// instructionFiles are the files a coding agent loads into every session of
// the project.
var instructionFiles = []string{"CLAUDE.md", filepath.Join(".claude", "CLAUDE.md"), "CLAUDE.local.md", "AGENTS.md"}

// importLine is an @path in a CLAUDE.md: at the start of a line or after a
// space, as Claude Code reads it.
var importLine = regexp.MustCompile(`(?:^|\s)@([\w./~-]+)`)

// instructionChecks warns of an instruction file that costs a lot in every
// request. Files of an ordinary size are not mentioned.
func instructionChecks(root string) []check {
	var out []check
	seen := map[string]bool{}
	for _, name := range instructionFiles {
		size, imports := instructionSize(root, filepath.Join(root, name), seen, 0)
		if size <= instructionsMax {
			continue
		}
		detail := fmt.Sprintf("%s is %d KB, about %d tokens", filepath.ToSlash(name), (size+1023)/1024, size/4)
		if imports > 0 {
			detail += fmt.Sprintf(", with the %d file(s) it imports", imports)
		}
		out = append(out, check{Name: "instruction file", Status: "warn", Detail: detail,
			Impact: "an agent that loads it is sent all of it with every request, whatever the task",
			Remedy: "keep what every task needs, and move the rest to files the agent opens when it needs them"})
	}
	return out
}

// instructionSize is the size of the file at path and of what it imports, and
// how many files that is. A file counts once, for the first that names it, and
// one outside the project or behind a link out of it counts for nothing.
func instructionSize(root, path string, seen map[string]bool, depth int) (size int64, imports int) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || seen[real] || !dirWithin(real, root) {
		return 0, 0
	}
	fi, err := os.Stat(real) //nolint:gosec // G703: resolved, and inside the project by the check above
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > instructionsRead {
		return 0, 0
	}
	data, err := os.ReadFile(real) //nolint:gosec // G304: a file inside the project, checked above
	if err != nil {
		return 0, 0
	}
	seen[real] = true
	size = int64(len(data))
	if depth == instructionsImports || filepath.Base(path) == "AGENTS.md" && depth == 0 {
		return size, 0
	}
	fenced := false
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		if fenced {
			continue
		}
		for _, m := range importLine.FindAllStringSubmatch(line, -1) {
			target := filepath.FromSlash(strings.TrimRight(m[1], "."))
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(path), target)
			}
			if s, n := instructionSize(root, target, seen, depth+1); s > 0 {
				size, imports = size+s, imports+n+1
			}
		}
	}
	return size, imports
}
