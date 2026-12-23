// Package instrfile reads and writes the instruction files coding agents load
// from a repository: AGENTS.md, CLAUDE.md, .cursorrules, rule directories.
//
// These files belong to the user and arrive with the repository, so every
// operation is defensive. A file is written only when it is a regular, singly
// linked, writable file of bounded size inside the project, reached through
// real directories. Anything else is a *Refusal, which callers report and
// skip; it never aborts a command. Nothing here interprets what the files say
// as configuration or policy.
package instrfile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// MaxFileBytes is the largest instruction file read or written. Appending to a
// file GraphLume cannot read back makes `agent --check` report the block missing.
const MaxFileBytes = 256 << 10

// Reason names why a file was refused.
type Reason string

const (
	ReasonSymlink     Reason = "symlink"
	ReasonLinkedDir   Reason = "symlinked directory"
	ReasonHardlink    Reason = "hard-linked"
	ReasonDirectory   Reason = "directory"
	ReasonIrregular   Reason = "not a regular file"
	ReasonOversized   Reason = "oversized"
	ReasonReadOnly    Reason = "read-only"
	ReasonReadOnlyDir Reason = "read-only directory"
	ReasonOutside     Reason = "outside the project"
	ReasonChanged     Reason = "changed while being read"
)

// Refusal is a file GraphLume decided not to touch. It is a decision, not a failure.
type Refusal struct {
	Rel    string
	Reason Reason
}

func (r *Refusal) Error() string { return r.Rel + " (" + string(r.Reason) + "): " + r.Advice() }

// Advice says what the refusal protects and what the user can do about it.
func (r *Refusal) Advice() string {
	switch r.Reason {
	case ReasonSymlink, ReasonLinkedDir:
		return "GraphLume never writes through a link, which can lead outside this project; " +
			"a link to another instruction file here is updated under that file's own name"
	case ReasonHardlink:
		return "the same file has another name, possibly outside this project, so GraphLume leaves it alone"
	case ReasonReadOnly, ReasonReadOnlyDir:
		return "it is write-protected; make it writable and run the command again to include it"
	case ReasonOversized:
		return fmt.Sprintf("it is larger than %d KiB, so GraphLume neither reads nor writes it", MaxFileBytes>>10)
	case ReasonDirectory, ReasonIrregular:
		return "only regular files are read or written"
	case ReasonChanged:
		return "it changed while GraphLume was working on it; run the command again"
	default:
		return "only paths inside the project are touched"
	}
}

// IsRefusal reports whether err is a *Refusal and returns it.
func IsRefusal(err error) (*Refusal, bool) {
	var r *Refusal
	ok := errors.As(err, &r)
	return r, ok
}

// Tree is a project directory opened for instruction-file IO. Paths are
// slash-separated and relative to it. os.Root keeps every operation inside the
// directory even if a component is swapped for a link after it was checked.
type Tree struct{ root *os.Root }

// OpenTree opens dir.
func OpenTree(dir string) (*Tree, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dir, err)
	}
	return &Tree{root: r}, nil
}

// Close releases the directory handle.
func (t *Tree) Close() error { return t.root.Close() }

// File is an instruction file as it was read, with what Write needs to put it back.
type File struct {
	Rel  string
	Data []byte
	Mode fs.FileMode
	info fs.FileInfo
}

// Read returns rel's content. A missing file is fs.ErrNotExist; a link, a
// non-regular or an oversized file is a *Refusal. Reading a hard-linked or
// read-only file is allowed; writing it is not.
func (t *Tree) Read(rel string) (File, error) {
	fi, err := t.inspect(rel)
	if err != nil {
		return File{}, err
	}
	f, err := t.root.Open(rel)
	if err != nil {
		return File{}, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil {
		return File{}, err
	}
	if !os.SameFile(fi, st) {
		return File{}, &Refusal{Rel: rel, Reason: ReasonChanged}
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return File{}, err
	}
	if len(data) > MaxFileBytes {
		return File{}, &Refusal{Rel: rel, Reason: ReasonOversized}
	}
	return File{Rel: rel, Data: data, Mode: fi.Mode().Perm(), info: fi}, nil
}

// Writable reports, as a *Refusal, why f could not be written or removed now.
func (t *Tree) Writable(f File) error {
	fi, err := t.inspect(f.Rel)
	if err != nil {
		return err
	}
	if !os.SameFile(fi, f.info) {
		return &Refusal{Rel: f.Rel, Reason: ReasonChanged}
	}
	multi, err := multiLinked(t.root, f.Rel, fi)
	if err != nil {
		return err
	}
	if multi {
		return &Refusal{Rel: f.Rel, Reason: ReasonHardlink}
	}
	if fi.Mode().Perm()&0o200 == 0 {
		return &Refusal{Rel: f.Rel, Reason: ReasonReadOnly}
	}
	// The permission bits do not tell everything (ACLs, another owner, the
	// Windows read-only attribute); opening for writing without truncating
	// asks the operating system and changes nothing.
	w, err := t.root.OpenFile(f.Rel, os.O_WRONLY, 0)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return &Refusal{Rel: f.Rel, Reason: ReasonReadOnly}
		}
		return err
	}
	return w.Close()
}

// Write replaces f's file with data, atomically and with f's mode, after
// checking that it is still the file that was read.
func (t *Tree) Write(f File, data []byte) error {
	if err := t.Writable(f); err != nil {
		return err
	}
	if len(data) > MaxFileBytes {
		return &Refusal{Rel: f.Rel, Reason: ReasonOversized}
	}
	return t.replace(f.Rel, data, f.Mode)
}

// Remove deletes f's file under the same conditions as Write.
func (t *Tree) Remove(f File) error {
	if err := t.Writable(f); err != nil {
		return err
	}
	return t.root.Remove(f.Rel)
}

// Create writes a new file at rel, creating its directories. It never replaces
// anything: an existing entry, even a dangling link, is an error.
func (t *Tree) Create(rel string, data []byte) error {
	if err := t.realDirs(rel); err != nil {
		return err
	}
	if dir := path.Dir(rel); dir != "." {
		if err := t.root.MkdirAll(dir, 0o750); err != nil {
			return err
		}
	}
	f, err := t.root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return &Refusal{Rel: rel, Reason: ReasonReadOnlyDir}
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = t.root.Remove(rel)
		return err
	}
	return f.Close()
}

// IsDir reports whether rel is a real directory. A link to one is a *Refusal.
func (t *Tree) IsDir(rel string) (bool, error) {
	if err := t.realDirs(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	fi, err := t.root.Lstat(rel)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	case fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0:
		return false, &Refusal{Rel: rel, Reason: ReasonLinkedDir}
	}
	return fi.IsDir(), nil
}

// inspect applies the checks that hold for reading and writing alike.
func (t *Tree) inspect(rel string) (fs.FileInfo, error) {
	if err := t.realDirs(rel); err != nil {
		return nil, err
	}
	fi, err := t.root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	switch mode := fi.Mode(); {
	case mode&fs.ModeSymlink != 0:
		return fi, &Refusal{Rel: rel, Reason: ReasonSymlink}
	case mode.IsDir():
		return fi, &Refusal{Rel: rel, Reason: ReasonDirectory}
	case !mode.IsRegular():
		return fi, &Refusal{Rel: rel, Reason: ReasonIrregular}
	case fi.Size() > MaxFileBytes:
		return fi, &Refusal{Rel: rel, Reason: ReasonOversized}
	}
	return fi, nil
}

// realDirs checks rel's name, and that every directory above it that exists is
// a real directory. On Windows a junction is ModeIrregular, not ModeSymlink, so
// both are refused.
func (t *Tree) realDirs(rel string) error {
	if err := validRel(rel); err != nil {
		return err
	}
	parts := strings.Split(rel, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		fi, err := t.root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return &Refusal{Rel: rel, Reason: ReasonLinkedDir}
		}
		if !fi.IsDir() {
			return &fs.PathError{Op: "open", Path: rel, Err: fs.ErrNotExist}
		}
	}
	return nil
}

// validRel accepts only plain relative slash paths: no "..", no absolute or
// volume paths, no backslashes, and no colon. The colon rules out a Windows
// drive letter and an NTFS alternate data stream.
func validRel(rel string) error {
	if rel == "" || path.IsAbs(rel) || strings.ContainsAny(rel, "\\:\x00") {
		return &Refusal{Rel: rel, Reason: ReasonOutside}
	}
	for _, p := range strings.Split(rel, "/") {
		if p == "" || p == "." || p == ".." {
			return &Refusal{Rel: rel, Reason: ReasonOutside}
		}
	}
	return nil
}

// replace writes data to a temporary file beside rel and renames it over rel,
// so a reader never sees half a file.
func (t *Tree) replace(rel string, data []byte, mode fs.FileMode) error {
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	dir, base := path.Split(rel)
	tmp := dir + "." + base + ".graphlume-" + hex.EncodeToString(suffix[:])
	f, err := t.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return &Refusal{Rel: rel, Reason: ReasonReadOnlyDir}
		}
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = t.root.Remove(tmp)
		}
	}()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Chmod(mode)
	}
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	if err := t.root.Rename(tmp, rel); err != nil {
		return err
	}
	renamed = true
	return nil
}
