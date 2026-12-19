package fs

import (
	"errors"
	iofs "io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// IgnorePredicate returns a function reporting whether a repo-relative path
// should be ignored, for callers that need ignore decisions outside a walk.
//
// The file watcher is the motivating caller. fsnotify has no recursive mode, so
// a watch must be registered per directory; registering one on .git or
// node_modules would consume scarce OS watch descriptors and deliver thousands
// of events nobody wants.
//
// SCOPE: applies configuration-level exclude/include rules, the hidden-file
// rule, and ignore rules from the root and first-level .gitignore /
// .graphlumeignore files. Deeper per-directory ignore files are still handled
// by Walk/Diff.
func (w *Walker) IgnorePredicate() func(relPath string, isDir bool) bool {
	rules := w.loadTopLevelIgnoreRules()
	return func(relPath string, isDir bool) bool {
		if relPath == "" || relPath == "." {
			return false
		}
		rp := relPathWrap(relPath)
		if w.configExcludedPath(&rp, isDir) {
			return true
		}
		// The hidden-file rule is not repo-supplied either, and it is the
		// difference between watching a project and watching its virtual
		// environment, its editor state and every copy of it an agent keeps
		// under a hidden directory.
		if w.hiddenPathExcluded(relPath, isDir) {
			return true
		}
		if isDir {
			if rules.prunesPath(&rp) {
				return true
			}
		} else {
			if rules.ignoredPath(&rp, false) {
				return true
			}
			// Include patterns apply to files only: a restrictive pattern such as
			// "**/*.go" matches no directory, so testing directories against it
			// would prune the tree at depth one.
			if len(w.include) > 0 && !w.includedPath(&rp) {
				return true
			}
		}
		return false
	}
}

func relPathWrap(rel string) relPath {
	return relPath{rel: rel}
}

func (w *Walker) loadTopLevelIgnoreRules() ruleSet {
	rootHandle, err := os.OpenRoot(w.root)
	if err != nil {
		return ruleSet{}
	}
	defer func() { _ = rootHandle.Close() }()

	entries, err := os.ReadDir(w.root)
	if err != nil {
		return ruleSet{}
	}
	rules := loadDirRules(rootHandle, gitExcludeRules(w.gitExcludeFiles()), "", entries)
	for _, e := range entries {
		if !e.IsDir() || e.Type()&iofs.ModeSymlink != 0 {
			continue
		}
		name := e.Name()
		if w.configExcluded(name, true) || w.hiddenExcluded(name, name, true) {
			continue
		}
		subEntries, err := os.ReadDir(filepath.Join(w.root, name))
		if err != nil {
			continue
		}
		rules = loadDirRules(rootHandle, rules, name, subEntries)
	}
	return rules
}

// ShapesWalk reports whether the file at the repo-relative slash path rel is
// one that decides which files a walk takes or how it classes them: an
// ignore file at any level, or a .gitattributes file. A caller told only
// which files changed cannot see the files such a change affects.
func ShapesWalk(rel string) bool {
	base := path.Base(rel)
	return base == ".gitattributes" || slices.Contains(ignoreFileNames, base)
}

// Probe answers questions about single files of a walker's tree without a
// walk, through one handle on the root. Close it when done.
type Probe struct {
	w    *Walker
	root *os.Root
}

// Probe opens a Probe on w's root.
func (w *Walker) Probe() (*Probe, error) {
	root, err := os.OpenRoot(w.root)
	if err != nil {
		return nil, err
	}
	return &Probe{w: w, root: root}, nil
}

// Close releases the probe's handle on the root.
func (p *Probe) Close() error { return p.root.Close() }

// Lstat describes rel without following a final symbolic link.
func (p *Probe) Lstat(rel string) (iofs.FileInfo, error) { return p.root.Lstat(osRel(rel)) }

// HasIgnoreFile reports whether the repo-relative slash directory dir holds
// an ignore file. IgnorePredicate reads none below the first level; a caller
// that must judge a path below one tells it apart this way.
func (p *Probe) HasIgnoreFile(dir string) bool {
	for _, name := range ignoreFileNames {
		if _, err := p.root.Lstat(osRel(path.Join(dir, name))); err == nil {
			return true
		}
	}
	return false
}

// Hash is the content hash a walk records for the regular file rel. A file
// the walk records no hash for (not regular, too large, binary, unreadable)
// reports an error.
func (p *Probe) Hash(rel string) (string, error) {
	sum, binary, err := hashFileHead(p.root, rel, p.w.maxFileSize, nil)
	if err != nil {
		return "", err
	}
	if binary {
		return "", errBinaryFile
	}
	return sum, nil
}

var errBinaryFile = errors.New("binary file")
