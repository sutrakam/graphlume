package cli

import (
	"encoding/json"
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

// embeddedPluginRoot is the plugin folder inside the binary.
const embeddedPluginRoot = "claude-plugin"

// installPlugin writes the plugin embedded in the binary to
// <root>/.graphlume/claude-plugin, the folder `claude --plugin-dir` is pointed
// at. A file that differs from the embedded one is kept (it may be the user's
// edit) unless force is set. It returns the project-relative paths written (or
// that would be) and those kept.
func installPlugin(root string, dryRun, force bool) (wrote, kept []string, err error) {
	err = fs.WalkDir(packaging.Skills, embeddedPluginRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		inProject := path.Join(pluginDirPath, strings.TrimPrefix(p, embeddedPluginRoot+"/"))
		data, err := fs.ReadFile(packaging.Skills, p)
		if err != nil {
			return err
		}
		if _, err := security.ValidatePath(root, inProject); err != nil {
			return fmt.Errorf("refusing to install the plugin at %s: %w", inProject, err)
		}
		cur, _, rerr := security.ReadFileContained(root, inProject, security.WithMaxBytes(int64(len(data))))
		if rerr == nil && string(cur) == string(data) {
			return nil
		}
		dst := filepath.Join(root, filepath.FromSlash(inProject))
		if _, serr := os.Lstat(dst); serr == nil && !force {
			kept = append(kept, inProject)
			return nil
		}
		wrote = append(wrote, inProject)
		if dryRun {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		return writeFileAtomicMode(dst, data, 0o644)
	})
	return wrote, kept, err
}

func printPluginInstall(out io.Writer, wrote, kept []string, dryRun bool) {
	if len(wrote) == 0 && len(kept) == 0 {
		_, _ = fmt.Fprintf(out, "GraphLume plugin already installed at %s.\n", pluginDirPath)
		return
	}
	verb := "Installed"
	if dryRun {
		verb = "Would install"
	}
	if len(wrote) > 0 {
		_, _ = fmt.Fprintf(out, "%s the GraphLume plugin (%d files) under %s; load it with 'claude --plugin-dir %s'.\n", verb, len(wrote), pluginDirPath, pluginDirPath)
	}
	if len(kept) > 0 {
		_, _ = fmt.Fprintf(out, "Kept %d plugin files that differ from the built-in copy (pass --force to replace them):\n", len(kept))
		for _, k := range kept {
			_, _ = fmt.Fprintf(out, "  %s\n", k)
		}
	}
}

// pluginVersion reads the version out of a plugin.json.
func pluginVersion(data []byte) string {
	var m struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &m) != nil {
		return ""
	}
	return m.Version
}

// pluginCheck reports whether the materialised plugin exists and matches the
// copy embedded in this binary.
func pluginCheck(root string) check {
	const name = "plugin manifest"
	const fix = "graphlume setup --plugin"
	embedded, err := fs.ReadFile(packaging.Skills, embeddedPluginRoot+"/.claude-plugin/plugin.json")
	if err != nil {
		return check{Name: name, Status: "warn", Detail: "this build embeds no plugin"}
	}
	cur, _, err := security.ReadFileContained(root, pluginManifestPath, security.WithMaxBytes(1<<16))
	if err != nil {
		return check{
			Name: name, Status: "warn", Detail: pluginManifestPath + " absent",
			Impact: "the GraphLume plugin (skills and the read-only explorer subagent) is not installed here; the one-line registration still works",
			Remedy: fix,
		}
	}
	have, want := pluginVersion(cur), pluginVersion(embedded)
	if have != want {
		return check{
			Name: name, Status: "warn",
			Detail: fmt.Sprintf("%s is out of date (version %q, this binary ships %q)", pluginManifestPath, have, want),
			Impact: "the installed plugin differs from the one this binary ships",
			Remedy: fix + " --force",
		}
	}
	return check{
		Name: name, Status: "ok",
		Detail: fmt.Sprintf("%s present, version %s — load it with 'claude --plugin-dir %s'", pluginManifestPath, want, filepath.Join(root, filepath.FromSlash(pluginDirPath))),
	}
}
