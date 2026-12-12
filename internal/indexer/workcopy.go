package indexer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/janitor"
)

// workCopySkip are directories a build regenerates or never reads; copying
// them would only cost time and hand the container more than it needs.
var workCopySkip = map[string]bool{".git": true, "target": true, "build": true, ".gradle": true, "node_modules": true, ".graphlume": true}

// maxWorkCopyBytes bounds a work copy. A repository bigger than this is
// refused rather than filling the temp disk.
const maxWorkCopyBytes = 8 << 30

// makeWorkCopy copies the repository at src into a new temporary directory
// for one containerised build, and returns it with the function that removes
// it. The build can write anything there; nothing reaches the checkout.
//
// Regular files are copied; a symbolic link is kept only when it is
// relative and stays inside the repository; anything else (a device, a
// socket, a link out) is left out.
func makeWorkCopy(src string) (string, func(), error) {
	dst, cleanup, err := janitor.MkdirTemp("", "graphlume-work-")
	if err != nil {
		return "", nil, err
	}
	// Links are created through a root on dst, so a name cannot resolve
	// outside the new directory.
	dstRoot, err := os.OpenRoot(dst)
	if err != nil {
		cleanup()
		return "", nil, err
	}
	var total int64
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return nil //nolint:nilerr // an unreadable entry is left out
		}
		rel, rerr := filepath.Rel(src, p)
		if rerr != nil || rel == "." || rel == janitor.OwnerFile {
			return nil //nolint:nilerr // the root itself, or a file that would replace the owner file
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if workCopySkip[d.Name()] {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o750)
		case d.Type()&fs.ModeSymlink != 0:
			link, lerr := os.Readlink(p)
			if lerr != nil || filepath.IsAbs(link) {
				return nil //nolint:nilerr // an absolute link is left out
			}
			resolved := filepath.Join(filepath.Dir(p), link)
			if r, e := filepath.Rel(src, resolved); e != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				return nil //nolint:nilerr // a link that escapes the checkout (or cannot be related to it) is left out, not fatal
			}
			return dstRoot.Symlink(link, rel)
		case d.Type().IsRegular():
			fi, ierr := d.Info()
			if ierr != nil {
				return nil //nolint:nilerr // vanished
			}
			total += fi.Size()
			if total > maxWorkCopyBytes {
				return fmt.Errorf("repository is larger than %d bytes; set container_workcopy: false to build on the checkout", int64(maxWorkCopyBytes))
			}
			return copyRegularFile(p, target, fi.Mode().Perm())
		}
		return nil
	})
	_ = dstRoot.Close()
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return dst, cleanup, nil
}

// isPodman reports whether the "docker" command is Podman (a podman-docker
// shim, or an alias), whose volumes support the :O overlay.
func isPodman(r Runner, docker string) bool {
	res, err := r.Run(context.Background(), probeCommand(docker, []string{"--version"}))
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(res.Stdout)+string(res.Stderr)), "podman")
}

// JVMHomeDir is the persistent home a containerised Java build gets with
// container_workcopy: Maven, Gradle and coursier caches, kept between runs,
// owned by the invoking user. Beside the toolchains, in the user cache.
func JVMHomeDir() string {
	tc := ToolchainsDir()
	if tc == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(tc), "jvm-home")
}

var errNoJVMHome = errors.New("no user cache directory for the JVM home")

// jvmWarmedMarker, in JVMHomeDir, records that one containerised Java build
// completed online with this home, so its caches hold a JDK and the
// dependencies of at least one build.
const jvmWarmedMarker = ".graphlume-warmed"

// JVMHomeWarmed reports whether the JVM home has been warmed.
func JVMHomeWarmed() bool {
	h := JVMHomeDir()
	if h == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(h, jvmWarmedMarker))
	return err == nil
}

// MarkJVMHomeWarmed records a successful online build.
func MarkJVMHomeWarmed() error {
	h := JVMHomeDir()
	if h == "" {
		return errNoJVMHome
	}
	return os.WriteFile(filepath.Join(h, jvmWarmedMarker), nil, 0o600)
}
