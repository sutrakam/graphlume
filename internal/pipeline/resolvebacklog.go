package pipeline

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// backlogFile is where files still owed a re-resolution are recorded, beside
// the index.
const backlogFile = "resolve.backlog"

// goTypesOwed is the backlog's first line when the Go type check has not run
// since a Go file was re-resolved. It is deferred with the files so that a
// pass that stops, or a process that dies, still owes it.
const goTypesOwed = "!gotypes"

// resolveBacklog is the durable list of files whose references a change made
// stale and that one step did not get to. A step re-resolves at most
// ResolveCap files; the rest are written here BEFORE the step starts, so a
// crash loses nothing, and are taken first by the next step. It is a plain
// file, as reindex.pending is: it needs no schema change and survives a
// restore of the database.
type resolveBacklog struct {
	path string
}

func newResolveBacklog(dir string) *resolveBacklog {
	if dir == "" {
		return nil
	}
	return &resolveBacklog{path: filepath.Join(dir, backlogFile)}
}

// load returns the files in the backlog and whether a type check is owed.
func (b *resolveBacklog) load() (paths []string, owesTypes bool) {
	if b == nil {
		return nil, false
	}
	f, err := os.Open(b.path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case line == goTypesOwed:
			owesTypes = true
		default:
			paths = append(paths, line)
		}
	}
	return paths, owesTypes
}

// save replaces the backlog. Nothing to record removes the file. The write is
// to a temporary file and a rename, so a reader never sees half a list.
func (b *resolveBacklog) save(paths []string, owesTypes bool) error {
	if b == nil {
		return nil
	}
	if len(paths) == 0 && !owesTypes {
		if err := os.Remove(b.path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	uniq := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		uniq[p] = struct{}{}
	}
	sorted := make([]string, 0, len(uniq))
	for p := range uniq {
		sorted = append(sorted, p)
	}
	sort.Strings(sorted)
	var sb strings.Builder
	if owesTypes {
		sb.WriteString(goTypesOwed + "\n")
	}
	for _, p := range sorted {
		sb.WriteString(p + "\n")
	}
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(sb.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}

// size is how many files the backlog holds.
func (b *resolveBacklog) size() int {
	p, _ := b.load()
	return len(p)
}
