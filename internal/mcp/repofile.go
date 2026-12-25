package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sutrakam/graphlume/internal/config"
	"github.com/sutrakam/graphlume/internal/security"
)

// ---------------------------------------------------------- repository files
//
// The one door through which a tool reads a file an agent named.
//
// A path argument is untrusted: an agent's arguments derive from content it
// read (an issue, a README, a comment in a cloned repository), and over
// `serve --http` the caller is anyone holding a token. So a named file is read
// only when it lies inside the repository (no absolute path outside it, no
// "..", no Windows drive or UNC path, no symlink that leads out), is a regular
// file, and is no larger than index.max_file_bytes. The read itself goes
// through os.Root (security.ReadFileContained), so a component swapped for a
// symlink between the check and the open cannot escape either.
//
// Refusals never quote the server's own repository path back: the caller
// learns what was wrong with its argument, not where the server keeps its
// checkout.

// errRepoFileRefused marks a path this door will not read. Its message is safe
// to show the caller.
var errRepoFileRefused = errors.New("refused")

// repoFile is a file read through readRepoFile.
type repoFile struct {
	// Rel is the path relative to the repository root, slash-separated.
	Rel string
	// ResolvedRel is where the file really is, symlinks resolved, relative
	// to the resolved root. Only for classifying the file.
	ResolvedRel string
	Src         []byte
}

// repoRelative turns a caller's path into one relative to the repository
// root. An absolute path inside the root is rebased, which keeps clients that
// echo back the paths the index reports working; anything else absolute is
// left as is for ValidatePath to refuse.
func repoRelative(root, requested string) string {
	p := strings.TrimSpace(requested)
	if filepath.IsAbs(p) && root != "" {
		for _, r := range []string{root, evalOrSelf(root)} {
			if rel, err := filepath.Rel(r, p); err == nil && rel != ".." &&
				!strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				return filepath.ToSlash(rel)
			}
		}
	}
	return p
}

func evalOrSelf(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// maxServedFileBytes is the most of one file a tool reads for a caller:
// index.max_file_bytes, which is also the largest file the index holds.
func (s *Server) maxServedFileBytes() int64 {
	if n := s.deps.Config.MaxFileBytes; n > 0 {
		return n
	}
	return config.DefaultMaxFileBytes
}

// readRepoFile reads requested for a caller, contained to the repository and
// capped in size. Credential files are NOT refused here, because outline
// answers them with a notice rather than an error; a tool that serves content
// must also check isSecretBearing.
func (s *Server) readRepoFile(requested string) (repoFile, error) {
	root := s.deps.Config.RepoRoot
	if root == "" {
		return repoFile{}, fmt.Errorf("%w: the server has no repository root to read files from", errRepoFileRefused)
	}
	rel := repoRelative(root, requested)
	// Refused before the read, so a refusal says nothing about whether the
	// file exists.
	if inStateDir(rel) {
		return repoFile{}, errStateDir
	}
	limit := s.maxServedFileBytes()
	src, resolved, err := security.ReadFileContained(root, rel, security.WithMaxBytes(limit))
	if err != nil {
		return repoFile{}, repoFileError(err, limit)
	}
	f := repoFile{Rel: filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel))), Src: src}
	if r, err := filepath.Rel(evalOrSelf(root), resolved); err == nil {
		f.ResolvedRel = filepath.ToSlash(r)
	}
	// A link with an innocent name that leads into one is refused too.
	if f.ResolvedRel != "" && inStateDir(f.ResolvedRel) {
		return repoFile{}, errStateDir
	}
	return f, nil
}

// stateDirs are directories inside a checkout that hold tool state rather
// than the repository's files: GraphLume's own (.graphlume: the index, the
// configuration and, as the docs suggest, the audit log, which maps what
// every session is working on) and git's (.git, at any depth: config can
// hold a remote URL with credentials). No tool serves a file under them.
var stateDirs = []string{".graphlume", ".git"}

var errStateDir = fmt.Errorf("%w: files under .graphlume/ and .git/ hold tool state, not repository files, and are never served", errRepoFileRefused)

// inStateDir reports a path with a stateDirs component, compared without
// case (case-insensitive file systems open .GIT/config as .git/config).
func inStateDir(rel string) bool {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.ReplaceAll(rel, `\`, "/"))))
	for _, part := range strings.Split(clean, "/") {
		for _, d := range stateDirs {
			if strings.EqualFold(part, d) {
				return true
			}
		}
	}
	return false
}

// repoFileError restates a containment failure without the server's paths.
// A missing file keeps os.ErrNotExist so callers can answer not_found.
func repoFileError(err error, limit int64) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("no such file in the repository: %w", os.ErrNotExist)
	case errors.Is(err, security.ErrEmptyPath):
		return fmt.Errorf("%w: the path is empty", errRepoFileRefused)
	case errors.Is(err, security.ErrAbsolutePath):
		return fmt.Errorf("%w: the path must be relative to the repository root (absolute, drive and UNC paths outside it are not read)", errRepoFileRefused)
	case errors.Is(err, security.ErrAmbiguousPath):
		return fmt.Errorf("%w: the path names a data stream (':') or a short name ('~' and a digit); use the file's own name", errRepoFileRefused)
	case errors.Is(err, security.ErrOutsideRoot):
		return fmt.Errorf("%w: the path leaves the repository (through '..' or a symlink)", errRepoFileRefused)
	case errors.Is(err, security.ErrTooLarge):
		return fmt.Errorf("%w: the file is larger than the %d-byte limit (index.max_file_bytes)", errRepoFileRefused, limit)
	case errors.Is(err, security.ErrNotRegular):
		return fmt.Errorf("%w: not a regular file", errRepoFileRefused)
	}
	// os.Root refuses an escaping component with its own error, which names
	// the root; say what happened instead.
	return fmt.Errorf("%w: the path cannot be read inside the repository", errRepoFileRefused)
}

// isSecretBearing reports a file that must never be served: by the name the
// caller used, or by where it really is (a link called notes.txt that points
// at .env is still a .env).
func (f repoFile) isSecretBearing() bool {
	return security.IsSecretBearingPath(f.Rel) ||
		(f.ResolvedRel != "" && security.IsSecretBearingPath(f.ResolvedRel))
}

// redacted is text of this file as the index would hold it: values masked and
// credentials replaced, by what the file's format says of them. It has the
// file's lines, so a definition's range cuts the same definition from it.
// Redacting the piece instead would miss a credential whose context is
// outside it: a Secret's entry without the line that says it is one.
func (f repoFile) redacted(text string) string {
	out, _ := security.RedactExcerpt(f.Rel, text)
	if f.ResolvedRel != "" && f.ResolvedRel != f.Rel {
		out, _ = security.RedactExcerpt(f.ResolvedRel, out)
	}
	return out
}

// maskValues masks the value literals of text served from this file
// (security.MaskValues). Both names are tried, so a link named notes.txt that
// leads to a .tf file is masked as Terraform.
func (f repoFile) maskValues(text string) string {
	out, _ := security.MaskValues(f.Rel, text)
	if f.ResolvedRel != "" && f.ResolvedRel != f.Rel {
		out, _ = security.MaskValues(f.ResolvedRel, out)
	}
	return out
}
