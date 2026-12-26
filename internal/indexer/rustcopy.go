package indexer

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// copyRustTree copies to dst what rust-analyzer needs to read the crates of
// the repository at src: the .rs files, the manifests and the lock files.
//
// A run nobody agreed to a build for must not start code the repository
// chooses, and switching build scripts and macros off does not see to that.
// What stands beside the sources can name programs and libraries as well:
//
//   - .cargo/config.toml: the compiler, wrappers around it, and variables such
//     as DYLD_INSERT_LIBRARIES for each process cargo starts;
//   - rust-project.json: a sysroot, and libraries to load as macros;
//   - rust-analyzer.toml: commands to run in place of cargo's;
//   - a rust-toolchain file that names a directory: the whole toolchain, cargo included.
//
// None of it is in the copy, so none of it is found, and what cargo writes (a
// Cargo.lock, target/) stays out of the repository. The release a toolchain
// file names is kept, since it says which language the crates are written in.
//
// Links are not followed and not copied: one can lead out of the repository.
// Left out as well are directories whose name starts with a dot, node_modules,
// and a target/ beside a Cargo.toml.
func copyRustTree(src, dst string) error {
	src, dst = filepath.Clean(src), filepath.Clean(dst)
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != src {
				return fs.SkipDir // unreadable: its crates are not indexed
			}
			return err
		}
		if d.IsDir() {
			if p == dst {
				return fs.SkipDir
			}
			name := d.Name()
			if p != src && (strings.HasPrefix(name, ".") || name == "node_modules" ||
				(name == "target" && isRegularFile(filepath.Join(filepath.Dir(p), "Cargo.toml")))) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		return copyRustFile(p, filepath.Join(dst, rel))
	})
}

// copyRustFile copies p to target if it is one of the files copyRustTree is for.
func copyRustFile(p, target string) error {
	switch name := filepath.Base(p); {
	case name == "rust-toolchain" || name == "rust-toolchain.toml":
		release := toolchainRelease(p)
		if release == "" {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, []byte("[toolchain]\nchannel = \""+release+"\"\n"), 0o600)
	case name == "Cargo.toml" || name == "Cargo.lock" || filepath.Ext(name) == ".rs":
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return copyRegularFile(p, target, 0o600)
	}
	return nil
}

var (
	releaseName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	releaseChannel = regexp.MustCompile(`(?m)^[ \t]*channel[ \t]*=[ \t]*["']([A-Za-z0-9][A-Za-z0-9._-]*)["']`)
)

// toolchainRelease is the release a toolchain file names, or "". The file can
// name a directory instead, as `path` or as the whole of a file in the old
// format, and rustup would run the cargo it finds there. So the file is not
// copied: a new one is written that holds this name and nothing else.
func toolchainRelease(file string) string {
	b, ok := readLimited(file, maxWorkspaceFile)
	if !ok {
		return ""
	}
	if name := strings.TrimSpace(string(b)); releaseName.MatchString(name) {
		return name
	}
	if m := releaseChannel.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}
