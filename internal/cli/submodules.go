package cli

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/config"
)

// maxGitmodulesBytes bounds the read of .gitmodules, a file of the repository.
const maxGitmodulesBytes = 1 << 20

// skippedSubmodules are the submodules checked out under the repository root
// whose code the index leaves out, because index.submodules is off. The walk
// steps over them in silence (acquire/fs/linkedgit.go), so an answer that finds
// nothing in one would otherwise read as nothing being there. Any failure to
// read .gitmodules names none.
func skippedSubmodules(cfg config.Config) []string {
	if cfg.Submodules || cfg.RepoRoot == "" {
		return nil
	}
	// Rooted: the paths are the repository's own text.
	root, err := os.OpenRoot(cfg.RepoRoot)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	if fi, err := root.Stat(".gitmodules"); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := root.Open(".gitmodules")
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var out []string
	sc := bufio.NewScanner(io.LimitReader(f, maxGitmodulesBytes))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "path") {
			continue
		}
		p := path.Clean(strings.Trim(strings.TrimSpace(val), `"`))
		if !filepath.IsLocal(filepath.FromSlash(p)) || p == "." {
			continue
		}
		// Checked out: its .git is a file. With none there is no code to miss,
		// and a .git directory is walked as any folder is.
		if fi, err := root.Stat(filepath.FromSlash(p + "/.git")); err == nil && fi.Mode().IsRegular() {
			out = append(out, p)
		}
	}
	return out
}

// submodulesLine is the row that names them.
func submodulesLine(paths []string) string {
	const most = 3
	named, more := paths, ""
	if len(named) > most {
		more = fmt.Sprintf(" and %d more", len(named)-most)
		named = named[:most]
	}
	return fmt.Sprintf("%d not indexed (%s%s); set index.submodules: true in %s to include their code",
		len(paths), strings.Join(named, ", "), more, config.RepoConfigName)
}

// writeSkippedSubmodules prints that row in an index summary.
func writeSkippedSubmodules(out io.Writer, cfg config.Config) {
	if skipped := skippedSubmodules(cfg); len(skipped) > 0 {
		_, _ = fmt.Fprintf(out, "  %-*s%s\n", indexLabelWidth, "Submodules:", termSafe(submodulesLine(skipped)))
	}
}
