package registry

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
)

// GoPackageFacts is one Go package directory as the index holds it.
type GoPackageFacts struct {
	Dir              string
	ImportPath       string
	Files            []string
	Imports          []string
	InterfaceMethods map[string]bool
}

// GoPackages groups the run's Go files by directory, with each directory's
// imports and the method names its interfaces declare. modules maps a module
// directory ("" for the root) to its module path; a package's import path is
// the module path joined with its directory relative to the nearest module.
func (r *Registry) GoPackages(ctx context.Context, runID int64, modules map[string]string) ([]GoPackageFacts, error) {
	byDir := map[string]*GoPackageFacts{}
	get := func(dir string) *GoPackageFacts {
		p, ok := byDir[dir]
		if !ok {
			p = &GoPackageFacts{Dir: dir, ImportPath: importPathOf(dir, modules), InterfaceMethods: map[string]bool{}}
			byDir[dir] = p
		}
		return p
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, COALESCE(fi.path, '')
		  FROM files f LEFT JOIN file_imports fi ON fi.file_id = f.id AND fi.index_run_id = f.index_run_id
		 WHERE f.index_run_id = ? AND f.language = 'go'`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: go packages: %w", err)
	}
	seenFile := map[string]bool{}
	seenImport := map[string]map[string]bool{}
	for rows.Next() {
		var file, imp string
		if err := rows.Scan(&file, &imp); err != nil {
			_ = rows.Close()
			return nil, err
		}
		dir := path.Dir(file)
		p := get(dir)
		if !seenFile[file] {
			seenFile[file] = true
			p.Files = append(p.Files, file)
		}
		if imp != "" {
			if seenImport[dir] == nil {
				seenImport[dir] = map[string]bool{}
			}
			if !seenImport[dir][imp] {
				seenImport[dir][imp] = true
				p.Imports = append(p.Imports, imp)
			}
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	rows, err = r.db.QueryContext(ctx, `
		SELECT f.path, m.name
		  FROM symbols m
		  JOIN symbols i ON i.index_run_id = m.index_run_id AND i.file_id = m.file_id
		                AND i.kind = 'interface' AND m.fqn = i.fqn || '.' || m.name
		  JOIN files f ON f.id = m.file_id
		 WHERE m.index_run_id = ? AND m.kind = 'method' AND f.language = 'go'`, runID)
	if err != nil {
		return nil, fmt.Errorf("registry: go interface methods: %w", err)
	}
	for rows.Next() {
		var file, name string
		if err := rows.Scan(&file, &name); err != nil {
			_ = rows.Close()
			return nil, err
		}
		get(path.Dir(file)).InterfaceMethods[name] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	out := make([]GoPackageFacts, 0, len(byDir))
	for _, p := range byDir {
		sort.Strings(p.Files)
		sort.Strings(p.Imports)
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Dir < out[j].Dir })
	return out, nil
}

// importPathOf joins the nearest enclosing module's path with dir's path
// below it, or "" when no module encloses dir.
func importPathOf(dir string, modules map[string]string) string {
	bestDir, bestPath, found := "", "", false
	for mdir, mpath := range modules {
		if mdir == "." {
			mdir = ""
		}
		if mdir != "" && dir != mdir && !strings.HasPrefix(dir, mdir+"/") {
			continue
		}
		if !found || len(mdir) > len(bestDir) {
			bestDir, bestPath, found = mdir, mpath, true
		}
	}
	if !found {
		return ""
	}
	rel := strings.TrimPrefix(strings.TrimPrefix(dir, bestDir), "/")
	if rel == "" || rel == "." {
		return bestPath
	}
	return bestPath + "/" + rel
}
