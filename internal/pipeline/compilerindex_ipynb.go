package pipeline

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/indexer"
	"github.com/satyendrakumarsingh/graphlume/internal/notebook"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// maxNotebookBytes bounds the notebook read for a mirror. A notebook carries
// its outputs (plots, tables) and can run to hundreds of megabytes; one that
// large was not parsed into the graph either (see the parser's size limit).
const maxNotebookBytes = 64 << 20

// stageIpynbMirrors writes a <notebook>.ipynb.py mirror beside each notebook
// the graph parsed in a Python project, so scip-python reads the notebook's
// code. The mirror is notebook.ToPython's text, the same text the graph was
// parsed from, so its lines are the notebook's and the compiler's positions
// land where the graph has the definitions; the importer maps the mirror's
// path back to the notebook (resolve/scip cleanDocumentPath).
//
// Only notebooks in the index are mirrored: index.exclude, .gitignore and the
// size limit have already been applied to that list, and a mirror of a
// notebook the graph does not hold could only be an unmatched document.
// Returns the mirrors written, for the staging ledger to remove.
func stageIpynbMirrors(root string, projects []indexer.Project, files []model.File) []string {
	var dirs []string
	for _, p := range projects {
		if p.Language == indexer.LangPython {
			dirs = append(dirs, p.Dir)
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return nil
	}
	defer func() { _ = r.Close() }()

	var out []string
	for _, f := range files {
		if !notebook.Is(f.Path) || f.Language != string(indexer.LangPython) || f.ParseStatus == model.ParseStatusSkipped || f.ParseStatus == model.ParseStatusFailed {
			continue
		}
		if !underAny(f.Path, dirs) {
			continue
		}
		py, ok := readNotebook(r, f.Path)
		if !ok {
			continue
		}
		mirror := f.Path + ".py"
		// O_EXCL: a file already at this path is the user's, never ours to
		// overwrite (and never ours to remove afterwards).
		w, err := r.OpenFile(filepath.FromSlash(mirror), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			continue
		}
		_, werr := w.Write(py)
		if cerr := w.Close(); werr != nil || cerr != nil {
			_ = r.Remove(filepath.FromSlash(mirror))
			continue
		}
		out = append(out, filepath.Join(root, filepath.FromSlash(mirror)))
	}
	return out
}

// readNotebook reads a notebook inside r and converts it.
func readNotebook(r *os.Root, rel string) ([]byte, bool) {
	// Judge the entry before opening it: opening a FIFO blocks. The handle is
	// judged again, so an entry swapped after the Lstat is still refused.
	if fi, err := r.Lstat(filepath.FromSlash(rel)); err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	f, err := r.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	src, err := io.ReadAll(io.LimitReader(f, maxNotebookBytes+1))
	if err != nil || len(src) > maxNotebookBytes {
		return nil, false
	}
	return notebook.ToPython(src)
}

// underAny reports whether the slash path rel is inside one of the project
// directories ("." is the repository root).
func underAny(rel string, dirs []string) bool {
	for _, d := range dirs {
		if d == "." || d == "" || strings.HasPrefix(rel, d+"/") {
			return true
		}
	}
	return false
}
