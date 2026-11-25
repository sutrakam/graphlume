package pipeline

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
)

// notebookJSON is a minimal schema for parsing code cells from Jupyter (.ipynb) notebooks.
type notebookJSON struct {
	Cells []notebookCell `json:"cells"`
}

type notebookCell struct {
	CellType string `json:"cell_type"`
	Source   any    `json:"source"`
}

// transformIpynbToPython extracts executable code lines from Jupyter notebooks
// into a Python source file, replacing non-code sections with comments to preserve line alignment.
func transformIpynbToPython(content []byte) ([]byte, bool) {
	var nb notebookJSON
	if err := json.Unmarshal(content, &nb); err != nil || len(nb.Cells) == 0 {
		return nil, false
	}

	var sb strings.Builder
	hasCode := false

	for cellIdx, cell := range nb.Cells {
		sb.WriteString("# --- Cell ")
		sb.WriteString(string(rune('0' + cellIdx%10)))
		sb.WriteString(" ---\n")

		var lines []string
		switch src := cell.Source.(type) {
		case string:
			lines = strings.Split(src, "\n")
		case []any:
			for _, item := range src {
				if s, ok := item.(string); ok {
					lines = append(lines, strings.Split(s, "\n")...)
				}
			}
		case []string:
			for _, s := range src {
				lines = append(lines, strings.Split(s, "\n")...)
			}
		}

		if cell.CellType != "code" {
			// Mask markdown or raw cells as comments to keep line continuity
			for _, l := range lines {
				sb.WriteString("# ")
				sb.WriteString(l)
				sb.WriteString("\n")
			}
			continue
		}

		hasCode = true
		for _, l := range lines {
			// Mask magic commands (% or !) which are invalid in pure Python
			trimmed := strings.TrimSpace(l)
			if strings.HasPrefix(trimmed, "%") || strings.HasPrefix(trimmed, "!") {
				sb.WriteString("# ")
				sb.WriteString(l)
				sb.WriteString("\n")
			} else {
				sb.WriteString(l)
				sb.WriteString("\n")
			}
		}
	}

	if !hasCode {
		return nil, false
	}
	return []byte(sb.String()), true
}

// stageIpynbMirrors writes temporary .ipynb.py mirror files alongside .ipynb
// files in Python projects, enabling scip-python compiler indexing for notebooks.
func stageIpynbMirrors(root string, projects []indexer.Project) []string {
	var out []string
	for _, p := range projects {
		if p.Language != indexer.LangPython {
			continue
		}
		projDir := filepath.Join(root, filepath.FromSlash(p.Dir))
		_ = filepath.WalkDir(projDir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".ipynb_checkpoints" || name == ".venv" || name == "venv" || name == "__pycache__" || name == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".ipynb") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil || len(src) == 0 {
				return nil
			}
			pySrc, ok := transformIpynbToPython(src)
			if !ok {
				return nil
			}
			mirrorPath := path + ".py"
			w, err := os.OpenFile(mirrorPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return nil
			}
			_, werr := w.Write(pySrc)
			if cerr := w.Close(); werr != nil || cerr != nil {
				_ = os.Remove(mirrorPath)
				return nil
			}
			out = append(out, mirrorPath)
			return nil
		})
	}
	return out
}
