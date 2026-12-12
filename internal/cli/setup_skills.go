package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/packaging"
)

// skillTargets maps a directory of the embedded skill files to where setup
// --skills puts it in the project.
var skillTargets = []struct{ from, to string }{
	{"claude-plugin/skills", ".claude/skills"},
	{"cursor/rules", ".cursor/rules"},
	{"factory/skills", ".factory/skills"},
}

// installSkills writes the shipped agent skills into the project. A skill
// directory gets the graphlume- prefix so it never collides with the user's
// own. Files already identical are left alone; with dryRun nothing is
// written. It returns the project-relative paths written (or that would be).
func installSkills(root string, dryRun bool) ([]string, error) {
	var did []string
	for _, tg := range skillTargets {
		err := fs.WalkDir(packaging.Skills, tg.from, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel := strings.TrimPrefix(p, tg.from+"/")
			if dir, file := path.Split(rel); dir != "" {
				rel = "graphlume-" + strings.TrimSuffix(dir, "/") + "/" + file
			}
			inProject := path.Join(tg.to, rel)
			dst := filepath.Join(root, filepath.FromSlash(inProject))
			data, err := fs.ReadFile(packaging.Skills, p)
			if err != nil {
				return err
			}
			// .claude/, .cursor/ and .factory/ are often committed, so a
			// link among them is repository content: never read or write
			// through one that leads out of the project.
			if _, err := security.ValidatePath(root, inProject); err != nil {
				return fmt.Errorf("refusing to install a skill at %s: %w", inProject, err)
			}
			cur, _, err := security.ReadFileContained(root, inProject, security.WithMaxBytes(int64(len(data))))
			if err == nil && string(cur) == string(data) {
				return nil
			}
			did = append(did, inProject)
			if dryRun {
				return nil
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
				return err
			}
			return writeFileAtomicMode(dst, data, 0o644)
		})
		if err != nil {
			return did, err
		}
	}
	return did, nil
}

func printSkillsInstall(out io.Writer, did []string, dryRun bool) {
	if len(did) == 0 {
		_, _ = fmt.Fprintln(out, "GraphLume skills already installed.")
		return
	}
	verb := "Installed"
	if dryRun {
		verb = "Would install"
	}
	_, _ = fmt.Fprintf(out, "%s %d GraphLume skill files:\n", verb, len(did))
	for _, p := range did {
		_, _ = fmt.Fprintf(out, "  %s\n", p)
	}
}
