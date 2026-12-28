package parse

import (
	"bytes"
	"cmp"
	"go/build/constraint"
	"path"
	"strings"

	"github.com/sutrakam/graphlume/pkg/model"
)

// # Which Go files the default build leaves out
//
// `trace_on.go` under `//go:build trace` and `trace_off.go` under
// `//go:build !trace` define the same names, and one build holds one of them.
// The default build is the one with no tags passed, so a constraint that is
// false whatever the platform is says the file is not in it: the flags are
// model.SymbolFlagConditional and SymbolFlagOptIn. A constraint a platform
// decides (`linux`, a file named x_windows.go) is SymbolFlagConditional alone,
// because an index does not depend on the machine that wrote it.

// goBuildFlags is the model.SymbolFlag bits every definition of a Go file has
// from its build constraint, or 0.
func goBuildFlags(file string, src []byte) int {
	platform := goNameHasPlatform(path.Base(file))
	expr := goBuildExpr(src)
	if expr == nil {
		if platform {
			return model.SymbolFlagConditional
		}
		return 0
	}
	switch goConstraintHolds(expr) {
	case goNever:
		return model.SymbolFlagConditional | model.SymbolFlagOptIn
	case goAlways:
		if !platform {
			return 0
		}
	}
	return model.SymbolFlagConditional
}

// goBuildExpr is the file's //go:build expression: the first such line before
// the package clause. nil when there is none or it does not parse.
func goBuildExpr(src []byte) constraint.Expr {
	if !bytes.Contains(src, []byte("//go:build")) && !bytes.Contains(src, []byte("+build")) {
		return nil
	}
	// The older `// +build` lines count where no //go:build line does: all of
	// them must hold, and only those a blank line parts from the package clause.
	var plus, block constraint.Expr
	and := func(x, y constraint.Expr) constraint.Expr {
		if x == nil || y == nil {
			return cmp.Or(x, y)
		}
		return &constraint.AndExpr{X: x, Y: y}
	}
	comment := false
	for len(src) > 0 {
		line, rest, _ := bytes.Cut(src, []byte("\n"))
		src = rest
		text := strings.TrimSpace(string(line))
		switch {
		case comment:
			_, after, closed := strings.Cut(text, "*/")
			comment = !closed
			if closed && strings.TrimSpace(after) != "" {
				return plus
			}
		case strings.HasPrefix(text, "/*"):
			_, after, closed := strings.Cut(text[2:], "*/")
			comment = !closed
			if closed && strings.TrimSpace(after) != "" {
				return plus
			}
		case constraint.IsGoBuild(text):
			expr, err := constraint.Parse(text)
			if err != nil {
				return nil
			}
			return expr
		case text == "":
			plus, block = and(plus, block), nil
		case constraint.IsPlusBuild(text):
			if expr, err := constraint.Parse(text); err == nil {
				block = and(block, expr)
			}
		case strings.HasPrefix(text, "//"):
		default:
			return plus
		}
	}
	return plus
}

type goHolds int

const (
	goDepends goHolds = iota // on the platform or the toolchain
	goAlways
	goNever
)

// goConstraintHolds evaluates a constraint with no tag passed.
func goConstraintHolds(x constraint.Expr) goHolds {
	switch x := x.(type) {
	case *constraint.TagExpr:
		switch {
		case goKnownOS[x.Tag] || goKnownArch[x.Tag] || x.Tag == "unix" || x.Tag == "cgo":
			return goDepends
		case x.Tag == "gc" || strings.HasPrefix(x.Tag, "go1."):
			return goAlways
		case strings.Contains(x.Tag, "."):
			// goexperiment.x and amd64.v3: set by the toolchain.
			return goDepends
		}
		return goNever
	case *constraint.NotExpr:
		switch goConstraintHolds(x.X) {
		case goAlways:
			return goNever
		case goNever:
			return goAlways
		}
	case *constraint.AndExpr:
		a, b := goConstraintHolds(x.X), goConstraintHolds(x.Y)
		switch {
		case a == goNever || b == goNever:
			return goNever
		case a == goAlways && b == goAlways:
			return goAlways
		}
	case *constraint.OrExpr:
		a, b := goConstraintHolds(x.X), goConstraintHolds(x.Y)
		switch {
		case a == goAlways || b == goAlways:
			return goAlways
		case a == goNever && b == goNever:
			return goNever
		}
	}
	return goDepends
}

// goNameHasPlatform reports whether a file's name restricts it to an operating
// system or an architecture, as go/build reads one: what follows the first
// underscore, less a final _test, ends in one.
func goNameHasPlatform(base string) bool {
	name, _, _ := strings.Cut(base, ".")
	i := strings.IndexByte(name, '_')
	if i < 0 {
		return false
	}
	parts := strings.Split(name[i:], "_")
	if n := len(parts); parts[n-1] == "test" {
		parts = parts[:n-1]
	}
	last := parts[len(parts)-1]
	return goKnownOS[last] || goKnownArch[last]
}

// goKnownOS and goKnownArch are go/build's lists, which it does not export
// (TestGoPlatformsMatchGoBuild).
var goKnownOS = map[string]bool{
	"aix": true, "android": true, "darwin": true, "dragonfly": true, "freebsd": true, "hurd": true,
	"illumos": true, "ios": true, "js": true, "linux": true, "nacl": true, "netbsd": true, "openbsd": true,
	"plan9": true, "solaris": true, "wasip1": true, "windows": true, "zos": true,
}

var goKnownArch = map[string]bool{
	"386": true, "amd64": true, "amd64p32": true, "arm": true, "armbe": true, "arm64": true, "arm64be": true,
	"loong64": true, "mips": true, "mipsle": true, "mips64": true, "mips64le": true, "mips64p32": true,
	"mips64p32le": true, "ppc": true, "ppc64": true, "ppc64le": true, "riscv": true, "riscv64": true,
	"s390": true, "s390x": true, "sparc": true, "sparc64": true, "wasm": true,
}
