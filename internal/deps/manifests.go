package deps

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	manifest "github.com/satyendrakumarsingh/graphlume/internal/analyze/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/capability/supplychain"
	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// maxManifestBytes bounds a manifest or lockfile read from the repository,
// which arrives with the clone. A lockfile of a large application is a few
// megabytes; one larger than this is not read.
const maxManifestBytes = 16 << 20

// repoReader reads repository files for the lockfile resolver, contained in
// the repository root and bounded in size.
func repoReader(repoRoot string) supplychain.FileReader {
	return func(rel string) ([]byte, error) {
		b, _, err := security.ReadFileContained(repoRoot, filepath.FromSlash(rel), security.WithMaxBytes(maxManifestBytes))
		return b, err
	}
}

// readManifest parses one manifest at the repository root. ok is false when
// the file does not exist or declares nothing.
func readManifest(repoRoot, name string) (manifest.Manifest, bool, error) {
	src, err := repoReader(repoRoot)(name)
	if errors.Is(err, fs.ErrNotExist) {
		return manifest.Manifest{}, false, nil
	}
	if err != nil {
		return manifest.Manifest{}, false, fmt.Errorf("read %s: %w", name, err)
	}
	m, ok := manifest.Parse(name, src)
	return m, ok, nil
}

// pinnedVersion is the one exact version a manifest's declaration resolves
// to, through its lockfile where it states a range, or why there is none.
func pinnedVersion(r *supplychain.Resolver, d manifest.Dependency, manifestPath string) (version, source, why string) {
	c := r.Resolve(supplychain.Declared{
		Name: d.Name, Ecosystem: d.Ecosystem, Version: d.Version,
		Scope: string(d.Scope), Manifest: manifestPath, Line: d.Line, Indirect: d.Indirect,
	})
	if !c.State.Concrete() {
		return "", "", c.Note
	}
	return c.Version, c.VersionSource, ""
}
