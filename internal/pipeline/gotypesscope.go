package pipeline

import (
	"path"
	"sort"
)

// GoPackage is what the scope rule needs to know about one Go package
// (one directory) in the index.
type GoPackage struct {
	// Dir is the package directory, repository-relative and slash-separated.
	Dir string
	// ImportPath is the package's import path; "" when no go.mod covers it.
	ImportPath string
	// Files are the package's indexed Go files.
	Files []string
	// Imports are the import paths its files import.
	Imports []string
	// InterfaceMethods are the method names its interfaces declare.
	InterfaceMethods map[string]bool
}

// GoTypesScope returns the Go files to type-check after the files in dirty
// changed, sorted, or nil to check everything. changedMethods are the method
// names added or removed in the dirty files.
//
// See Task 21 of the W3 plan for the four rules. Nil (everything) is returned
// when a dirty file is in no known package: a new package's importers cannot
// be known from the index yet.
func GoTypesScope(pkgs []GoPackage, dirty []string, changedMethods map[string]bool) []string {
	byDir := make(map[string]int, len(pkgs))
	importers := make(map[string][]int, len(pkgs))
	for i, p := range pkgs {
		byDir[p.Dir] = i
		for _, imp := range p.Imports {
			importers[imp] = append(importers[imp], i)
		}
	}

	in := make(map[int]bool)
	var queue []int
	add := func(i int) {
		if !in[i] {
			in[i] = true
			queue = append(queue, i)
		}
	}
	for _, f := range dirty {
		i, ok := byDir[path.Dir(f)]
		if !ok {
			return nil
		}
		add(i)
	}
	if len(changedMethods) > 0 {
		for i, p := range pkgs {
			for m := range p.InterfaceMethods {
				if changedMethods[m] {
					add(i)
					break
				}
			}
		}
	}
	// Reverse importers, transitively, of everything in the set so far.
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		if ip := pkgs[i].ImportPath; ip != "" {
			for _, j := range importers[ip] {
				add(j)
			}
		}
	}

	var files []string
	for i := range in {
		files = append(files, pkgs[i].Files...)
	}
	sort.Strings(files)
	return files
}
