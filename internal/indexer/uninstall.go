package indexer

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/errs"
)

// Uninstalled is what Uninstall removed.
type Uninstalled struct {
	// Name is the indexer or toolchain asked for.
	Name string
	// Removed lists what was deleted: toolchain directory names
	// (<name>@<version>) and, for a 1.0 install, the legacy file's path.
	Removed []string
	// Known reports that Name is a pinned indexer or the managed Node, so an
	// empty Removed means "not installed" rather than "no such thing".
	Known bool
}

// Uninstall removes every installed version of one indexer or toolchain from
// GraphLume's own toolchain folder, and a 1.0 install of the same name from
// ~/.graphlume. It never touches the full edition's shipped folder, a tool
// found on PATH, or any other toolchain: a name is matched exactly, and one
// that is not a bare name is refused.
func Uninstall(name string) (Uninstalled, error) {
	res := Uninstalled{Name: name}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\@`) {
		return res, errs.New(errs.KindInvalid, "indexer.Uninstall", fmt.Sprintf("%q is not an indexer or toolchain name; see: graphlume indexers list", name))
	}
	var pin Pin
	for _, p := range Pins() {
		if string(p.Indexer) == name {
			pin, res.Known = p, true
		}
	}
	if name == "node" {
		res.Known = true
	}
	base := ToolchainsDir()
	if base != "" {
		entries, err := os.ReadDir(base)
		if err != nil && !os.IsNotExist(err) {
			return res, errs.Wrap(errs.KindInternal, "indexer.Uninstall", err)
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), name+"@") {
				continue
			}
			res.Known = true
			if err := os.RemoveAll(filepath.Join(base, e.Name())); err != nil {
				return res, errs.Wrap(errs.KindInternal, "indexer.Uninstall", err)
			}
			res.Removed = append(res.Removed, e.Name())
		}
	}
	if pin.Binary != "" {
		if legacy := GraphlumeBinDir(); legacy != "" {
			p := filepath.Join(legacy, legacyBinaryName(legacy, pin))
			if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() {
				if err := os.Remove(p); err != nil {
					return res, errs.Wrap(errs.KindInternal, "indexer.Uninstall", err)
				}
				res.Removed = append(res.Removed, p)
			}
		}
	}
	if !res.Known {
		return res, errs.New(errs.KindInvalid, "indexer.Uninstall", fmt.Sprintf("%q is not a pinned indexer or an installed toolchain; see: graphlume indexers list", name))
	}
	sort.Strings(res.Removed)
	return res, nil
}
