package indexer

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/sutrakam/graphlume/internal/security"
)

// mavenOffline adds `-o` to the arguments Maven reads from .mvn/maven.config,
// in the disposable copy of the repository at root. Maven looks in the nearest
// directory with a .mvn, from the project's own upwards; with none, the
// project gets one.
func mavenOffline(root, rel string) error {
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()
	at := path.Clean(filepath.ToSlash(rel))
	for dir := at; ; dir = path.Dir(dir) {
		if fi, err := r.Stat(path.Join(dir, ".mvn")); err == nil && fi.IsDir() {
			at = dir
			break
		}
		if dir == "." {
			break
		}
	}
	if err := r.MkdirAll(path.Join(at, ".mvn"), 0o750); err != nil {
		return err
	}
	name := path.Join(at, ".mvn", "maven.config")
	var args []byte
	if _, err := r.Stat(name); err == nil {
		if args, _, err = security.ReadFileContained(root, name, security.WithMaxBytes(maxBuildFileBytes)); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if len(args) > 0 && args[len(args)-1] != '\n' {
		args = append(args, '\n')
	}
	return r.WriteFile(name, append(args, "-o\n"...), 0o600)
}
