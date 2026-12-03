package cli

import (
	stdctx "context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/edit"
)

// renameBuildCheck is the check CommitChecked runs after the renamed files
// are written: each Go package a file was changed in is built again, and a
// failure undoes the rename. A package that did not build before the rename
// is left out, because no build can tell whether the rename broke it; note
// says so, and says when there is nothing to check at all.
func renameBuildCheck(ctx stdctx.Context, root string, prepared []edit.Prepared) (check func(stdctx.Context) error, note string) {
	dirs := map[string]bool{}
	tests := map[string]bool{}
	for _, p := range prepared {
		rel := filepath.ToSlash(p.Path)
		if filepath.IsAbs(p.Path) {
			if r, err := filepath.Rel(root, p.Path); err == nil {
				rel = filepath.ToSlash(r)
			}
		}
		if !strings.HasSuffix(rel, ".go") {
			continue
		}
		d := path.Dir(rel)
		dirs[d] = true
		if strings.HasSuffix(rel, "_test.go") {
			tests[d] = true
		}
	}
	if len(dirs) == 0 {
		return nil, "no Go file changed; the rename is checked by parsing only"
	}
	scratch, err := os.MkdirTemp("", "graphlume-rename-")
	if err != nil {
		return nil, fmt.Sprintf("not built: %v", err)
	}
	order := make([]string, 0, len(dirs))
	for d := range dirs {
		order = append(order, d)
	}
	sort.Strings(order)

	type pkg struct {
		dir   string
		tool  *goTool
		tests bool
	}
	var pkgs []pkg
	var skipped []string
	for _, d := range order {
		t := newGoTool(root, d)
		if t == nil {
			_ = os.RemoveAll(scratch)
			return nil, "go is not on PATH; the rename is checked by parsing only"
		}
		ok, _, err := t.build(ctx, tests[d], "", scratch)
		if err != nil || !ok {
			skipped = append(skipped, d)
			continue
		}
		pkgs = append(pkgs, pkg{dir: d, tool: t, tests: tests[d]})
	}
	if len(skipped) > 0 {
		note = fmt.Sprintf("not built after the rename, because they did not build before it: %s", strings.Join(skipped, ", "))
	}
	if len(pkgs) == 0 {
		_ = os.RemoveAll(scratch)
		return nil, note
	}
	return func(ctx stdctx.Context) error {
		defer func() { _ = os.RemoveAll(scratch) }()
		for _, p := range pkgs {
			ok, diag, err := p.tool.build(ctx, p.tests, "", scratch)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("%s in %s failed after the rename:\n%s", buildCommand(p.tests), p.dir, diag)
			}
		}
		return nil
	}, note
}
