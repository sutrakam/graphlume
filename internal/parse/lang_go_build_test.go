package parse

import (
	"go/build"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// TestGoBuildFlags: which files the default build leaves out, whatever machine
// reads them.
func TestGoBuildFlags(t *testing.T) {
	const some, never = model.SymbolFlagConditional, model.SymbolFlagConditional | model.SymbolFlagOptIn
	for _, c := range []struct {
		name, src string
		want      int
	}{
		{"a.go", "package a\n", 0},
		{"a.go", "//go:build trace\n\npackage a\n", never},
		{"a.go", "// Copyright.\n\n/* A\nlicence. */\n//go:build trace && linux\n\npackage a\n", never},
		{"a.go", "//go:build ignore\n\npackage main\n", never},
		{"a.go", "//go:build linux || trace\n\npackage a\n", some},
		{"a.go", "//go:build !windows\n\npackage a\n", some},
		{"a.go", "//go:build cgo\n\npackage a\n", some},
		{"a_linux.go", "package a\n", some},
		{"a_windows_test.go", "package a\n", some},
		{"a_linux.go", "//go:build trace\n\npackage a\n", never},
		{"b_windows.go", "//go:build !trace\n\npackage a\n", some},
		// The older form, where there is no //go:build line.
		{"a.go", "// +build trace\n\npackage a\n", never},
		{"a.go", "// +build linux darwin\n// +build trace\n\npackage a\n", never},
		{"a.go", "// +build linux darwin\n\npackage a\n", some},
		{"a.go", "// +build !trace\n\npackage a\n", 0},
		{"a.go", "//go:build !trace\n// +build trace\n\npackage a\n", 0},
		{"a.go", "// +build trace\npackage a\n", 0}, // the package's own comment
		// Held by the default build on every platform.
		{"a.go", "//go:build !trace\n\npackage a\n", 0},
		{"a.go", "//go:build go1.21 && gc\n\npackage a\n", 0},
		// Not a constraint: a name with no platform, a line after the package
		// clause, and one that does not parse.
		{"linux.go", "package a\n", 0},
		{"a_linux_helpers.go", "package a\n", 0},
		{"a.go", "package a\n\n//go:build trace\n", 0},
		{"a.go", "//go:build (trace\n\npackage a\n", 0},
	} {
		if got := goBuildFlags("dir/"+c.name, []byte(c.src)); got != c.want {
			t.Errorf("%s %q: flags %d, want %d", c.name, c.src, got, c.want)
		}
	}
}

// TestGoPlatformsMatchGoBuild checks the lists of platforms against go/build,
// which has them and does not export them.
func TestGoPlatformsMatchGoBuild(t *testing.T) {
	ctxt := build.Default
	ctxt.GOOS, ctxt.GOARCH = "noos", "noarch"
	ctxt.OpenFile = func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("package p\n")), nil
	}
	ctxt.ReadDir = func(string) ([]fs.FileInfo, error) { return nil, nil }
	for _, list := range []map[string]bool{goKnownOS, goKnownArch} {
		for name := range list {
			if ok, err := ctxt.MatchFile("", "x_"+name+".go"); err != nil || ok {
				t.Errorf("go/build does not take x_%s.go for one platform's file (%v)", name, err)
			}
		}
	}
	if !goKnownOS[build.Default.GOOS] || !goKnownArch[build.Default.GOARCH] {
		t.Errorf("the running platform %s/%s is missing", build.Default.GOOS, build.Default.GOARCH)
	}
}
