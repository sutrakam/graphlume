package fs

import (
	iofs "io/fs"
	"os"
	"path/filepath"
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
	rules := loadDirRules(rootHandle, ruleSet{}, "", entries)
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
