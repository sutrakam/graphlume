package doccheck

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sutrakam/graphlume/internal/gitexec"
)

// VisibleFiles lists the files of the repository at root that belong to it:
// tracked ones and new ones git does not ignore, as slash-separated paths
// relative to root. Notes kept on disk and listed in .gitignore are left out,
// so a check never fails on a file the repository does not ship. Outside a
// git checkout (a source export) it walks the tree, skipping .git, dist and
// node_modules.
func VisibleFiles(root string) []string {
	if _, err := os.Stat(filepath.Join(root, ".git")); err == nil {
		cmd := gitexec.Command(context.Background(), root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
		if out, err := cmd.Output(); err == nil {
			var files []string
			for _, f := range bytes.Split(out, []byte{0}) {
				if len(f) == 0 {
					continue
				}
				// A tracked file deleted in the working tree is still listed.
				if _, err := os.Stat(filepath.Join(root, string(f))); err == nil {
					files = append(files, string(f))
				}
			}
			sort.Strings(files)
			return files
		}
	}
	var files []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // an unreadable entry is not part of the listing
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".git" || rel == "dist" || strings.Contains(rel, "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		files = append(files, rel)
		return nil
	})
	sort.Strings(files)
	return files
}
