package indexer

import (
	"encoding/json"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// PSR4Mapping is one `autoload.psr-4` entry of a composer.json: the PHP
// namespace prefix and the directories its classes live in. It is how a
// namespaced class name becomes a file, which the name alone does not say:
// `App\Util\Helper` is src/Util/Helper.php only because composer.json maps
// `App\` to `src/`.
type PSR4Mapping struct {
	// Project is the directory holding the composer.json, relative to the
	// repository root with forward slashes ("" is the root). The mapping
	// applies to files beneath it.
	Project string
	// Namespace is the prefix as written, without the trailing backslash
	// ("" maps every namespace, as Composer's fallback directory does).
	Namespace string
	// Dirs are repository-relative, forward-slash directories.
	Dirs []string
}

const maxComposerFile = 1 << 20

// PSR4Mappings reads the `autoload.psr-4` and `autoload-dev.psr-4` maps of
// every composer.json among the indexed files. files are repository-relative
// paths. Nothing is run or downloaded; a file that is not a regular file
// inside the repository, or does not parse, contributes nothing. A target that
// leaves the project directory is dropped.
func PSR4Mappings(repoRoot string, files []string) []PSR4Mapping {
	if repoRoot == "" {
		return nil
	}
	var out []PSR4Mapping
	for _, f := range files {
		if path.Base(f) != "composer.json" || strings.HasPrefix(f, "vendor/") || strings.Contains(f, "/vendor/") {
			continue
		}
		project := path.Dir(f)
		if project == "." {
			project = ""
		}
		data, ok := readLimited(filepath.Join(repoRoot, filepath.FromSlash(f)), maxComposerFile)
		if !ok {
			continue
		}
		var doc struct {
			Autoload    map[string]map[string]json.RawMessage `json:"autoload"`
			AutoloadDev map[string]map[string]json.RawMessage `json:"autoload-dev"`
		}
		if json.Unmarshal(data, &doc) != nil {
			continue
		}
		for _, block := range []map[string]map[string]json.RawMessage{doc.Autoload, doc.AutoloadDev} {
			ns := make([]string, 0, len(block["psr-4"]))
			for k := range block["psr-4"] {
				ns = append(ns, k)
			}
			sort.Strings(ns)
			for _, k := range ns {
				var dirs []string
				raw := block["psr-4"][k]
				var one string
				var many []string
				switch {
				case json.Unmarshal(raw, &one) == nil:
					dirs = []string{one}
				case json.Unmarshal(raw, &many) == nil:
					dirs = many
				}
				m := PSR4Mapping{Project: project, Namespace: strings.TrimSuffix(strings.ReplaceAll(k, `\\`, `\`), `\`)}
				for _, d := range dirs {
					d = path.Clean(path.Join(project, strings.TrimPrefix(filepath.ToSlash(d), "./")))
					if d == "." {
						d = ""
					}
					if d == ".." || strings.HasPrefix(d, "../") || path.IsAbs(d) {
						continue
					}
					m.Dirs = append(m.Dirs, d)
				}
				if len(m.Dirs) > 0 {
					out = append(out, m)
				}
			}
		}
	}
	return out
}
