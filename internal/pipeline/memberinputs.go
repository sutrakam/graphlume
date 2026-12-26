package pipeline

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// memberInputs maps a language to the rule for the build files of the members
// of its builds: the modules of a Maven or Gradle build, the projects of a
// solution, the crates of a Cargo workspace, the packages of an npm, pnpm or
// yarn one. The languages left out need none. Go is type-checked without a
// cached index, scip-python and scip-clang read their settings from the
// project's directory and those above it, and Ruby's build files are Ruby
// source, which the key has already.
var memberInputs = map[indexer.Language]func(name string) bool{
	indexer.LangJava: func(n string) bool {
		switch n {
		case "pom.xml", "gradle.properties", "BUILD", "BUILD.bazel", "MODULE.bazel", "WORKSPACE", "WORKSPACE.bazel",
			"scip-java.json", "lsif-java.json":
			return true
		}
		return hasAnySuffix(n, ".gradle", ".gradle.kts", ".versions.toml", ".bzl")
	},
	indexer.LangCSharp: func(n string) bool {
		switch strings.ToLower(n) {
		case "global.json", "nuget.config", "packages.config", "packages.lock.json":
			return true
		}
		if hasAnySuffix(n, ".g.props", ".g.targets") {
			return false // written into obj/ by the restore itself
		}
		return hasAnySuffix(n, ".csproj", ".vbproj", ".fsproj", ".sln", ".slnx", ".props", ".targets")
	},
	indexer.LangRust: func(n string) bool { return n == "Cargo.toml" },
	indexer.LangTypeScript: func(n string) bool {
		return n == "package.json" || (strings.HasPrefix(n, "tsconfig") && strings.HasSuffix(n, ".json"))
	},
}

// memberFiles picks from the files of the index those some language's rule in
// memberInputs takes. A pass does it once, so that a step for each of a
// thousand packages does not go through every file of the repository again.
func memberFiles(files []model.File) []model.File {
	var out []model.File
	for _, f := range files {
		name := path.Base(f.Path)
		for _, isInput := range memberInputs {
			if isInput(name) {
				out = append(out, f)
				break
			}
		}
	}
	return out
}

func hasAnySuffix(s string, suffixes ...string) bool {
	return slices.ContainsFunc(suffixes, func(x string) bool { return strings.HasSuffix(s, x) })
}

// memberInputLines lists, with their content hashes, the build files of the
// members of the build p belongs to. Those of p and of the directories above
// it are read from disk by buildInputLines; a member's lies below p, or beside
// it: changing the package.json of one workspace package changes what an
// import in another one means, with no source file edited.
//
// The build is taken to start at the topmost directory above p that has a
// build file of the language, and for TypeScript at the one that declares the
// workspace, since a package.json at the root of a repository is often there
// for its tools alone.
//
// files are memberFiles of the index run, with its hashes, as the sources'
// are: no directory is walked and no build file read here, and what the index
// leaves out (node_modules, vendor, build output, lock files) is left out.
func memberInputLines(root string, p indexer.Project, files []model.File) []string {
	isInput := memberInputs[p.Language]
	if isInput == nil {
		return nil
	}
	type input struct{ dir, line string }
	var inputs []input
	for _, f := range files {
		if dir, name := path.Split(f.Path); isInput(name) {
			inputs = append(inputs, input{dir, f.Path + "\x00" + f.ContentHash})
		}
	}
	// Directories are "" for the root and end in a slash otherwise.
	base := ""
	if p.Dir != "." && p.Dir != "" {
		base = p.Dir + "/"
	}
	top := base
	if p.Language == indexer.LangTypeScript {
		if ws, ok := indexer.WorkspaceRoot(root, filepath.Join(root, filepath.FromSlash(p.Dir))); ok {
			if rel, err := filepath.Rel(root, ws); err == nil && rel == "." {
				top = ""
			} else if err == nil {
				top = filepath.ToSlash(rel) + "/"
			}
		}
	} else {
		for _, in := range inputs {
			if len(in.dir) < len(top) && strings.HasPrefix(base, in.dir) {
				top = in.dir
			}
		}
	}
	var lines []string
	for _, in := range inputs {
		if strings.HasPrefix(in.dir, top) {
			lines = append(lines, in.line)
		}
	}
	slices.Sort(lines)
	return lines
}
