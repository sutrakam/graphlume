package hookrouter

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/tee"
)

// maxTeeCheck is the largest log the guard reads to see that it is redacted;
// a longer one is denied.
const maxTeeCheck = 16 << 20

// teeRead denies a Read under .graphlume/tee, of this project or any other,
// whatever the outline guard is set to: a raw copy, a command's output while
// it is still being written, and a log with a credential left in it. Only a
// log tee wrote, with nothing left for the redactor to find, passes: it is
// the one a wrapped command's output names.
func (r *Router) teeRead(in Input, p string) *Output {
	abs := filepath.Clean(r.abs(in, p))
	paths := []string{abs}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil && resolved != abs {
		paths = append(paths, resolved)
	}
	under := false
	for _, q := range paths {
		if _, ok := teeRest(q); ok {
			under = true
		}
	}
	if !under {
		return nil
	}
	if redactedLog(paths) {
		return nil
	}
	return deny(fmt.Sprintf("GraphLume: %s is under %s, where command output is kept, and it is not a log with its credentials redacted, so it is not read into this session. "+
		"Use the log the wrapped command's output named instead.", oneLine(p, 300), tee.Dir))
}

// redactedLog reports every path naming a log directly in a tee directory,
// the file a regular one no larger than maxTeeCheck, and the redactor finding
// nothing left in it.
func redactedLog(paths []string) bool {
	for _, q := range paths {
		if rest, ok := teeRest(q); !ok || len(rest) != 1 || !tee.IsLogName(rest[0]) {
			return false
		}
	}
	f, err := os.Open(paths[len(paths)-1])
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxTeeCheck {
		return false
	}
	ok, err := tee.IsRedacted(io.LimitReader(f, maxTeeCheck))
	return ok && err == nil
}

// teeRest is what follows the first .graphlume/tee in p, and whether there is
// one. Names are compared without case: some file systems ignore it.
func teeRest(p string) ([]string, bool) {
	parts := strings.Split(filepath.ToSlash(p), "/")
	want := strings.Split(tee.Dir, "/")
	for i := 0; i+len(want) <= len(parts); i++ {
		match := true
		for j, w := range want {
			if !strings.EqualFold(parts[i+j], w) {
				match = false
				break
			}
		}
		if match {
			return parts[i+len(want):], true
		}
	}
	return nil, false
}
