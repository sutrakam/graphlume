// Package archive unpacks a verified archive into a directory GraphLume owns,
// refusing anything an archive could use to write elsewhere: absolute names,
// "..", symbolic and hard links, devices, and more entries or bytes than a
// pinned toolchain has. Every write goes through an os.Root, so a name that
// slips past the checks still cannot leave the directory.
//
// The archive must already have been verified against its pin. These checks
// are the second line, not the first.
package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Options bounds and filters an extraction.
type Options struct {
	// Select maps an archive name (slash-separated, as stored) to the
	// slash-separated path to write it at under the destination, or reports
	// false to skip it. Nil keeps every name as it is.
	Select func(name string) (string, bool)
	// MaxEntries bounds the entries read (default 20000).
	MaxEntries int
	// MaxFileBytes bounds one file (default 256 MiB).
	MaxFileBytes int64
	// MaxTotalBytes bounds every file together (default 1 GiB).
	MaxTotalBytes int64
}

func (o Options) withDefaults() Options {
	if o.MaxEntries <= 0 {
		o.MaxEntries = 20000
	}
	if o.MaxFileBytes <= 0 {
		o.MaxFileBytes = 256 << 20
	}
	if o.MaxTotalBytes <= 0 {
		o.MaxTotalBytes = 1 << 30
	}
	if o.Select == nil {
		o.Select = func(n string) (string, bool) { return n, true }
	}
	return o
}

// ErrUnsafe is returned for an entry that could write outside the
// destination or create something other than a regular file.
var ErrUnsafe = errors.New("archive: unsafe entry")

// safeName returns name cleaned, or false when it is absolute, climbs out, or
// is otherwise not a plain relative path.
func safeName(name string) (string, bool) {
	n := strings.ReplaceAll(name, "\\", "/")
	if n == "" || strings.HasPrefix(n, "/") || strings.ContainsRune(n, 0) || (len(n) >= 2 && n[1] == ':') {
		return "", false
	}
	c := path.Clean(n)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	for _, part := range strings.Split(c, "/") {
		if part == ".." {
			return "", false
		}
	}
	return c, true
}

type writer struct {
	root    *os.Root
	opts    Options
	total   int64
	entries int
	written []string
}

func (w *writer) file(name string, mode fs.FileMode, r io.Reader) error {
	src, ok := safeName(name)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnsafe, name)
	}
	dst, keep := w.opts.Select(src)
	if !keep {
		return nil
	}
	dst, ok = safeName(dst)
	if !ok {
		return fmt.Errorf("%w: select mapped %q to %q", ErrUnsafe, name, dst)
	}
	if dir := path.Dir(dst); dir != "." {
		if err := w.root.MkdirAll(filepath.FromSlash(dir), 0o750); err != nil {
			return err
		}
	}
	perm := fs.FileMode(0o644)
	if mode&0o111 != 0 {
		perm = 0o755
	}
	f, err := w.root.OpenFile(filepath.FromSlash(dst), os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, w.opts.MaxFileBytes+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > w.opts.MaxFileBytes {
		err = fmt.Errorf("%w: %q is larger than %d bytes", ErrUnsafe, name, w.opts.MaxFileBytes)
	}
	if err != nil {
		// Not yet in w.written, so cleanup would miss it: a truncated or
		// oversize file is removed here.
		_ = w.root.Remove(filepath.FromSlash(dst))
		return err
	}
	// Recorded before the total is checked, so cleanup removes the file that
	// tips the archive past MaxTotalBytes too.
	w.written = append(w.written, dst)
	w.total += n
	if w.total > w.opts.MaxTotalBytes {
		return fmt.Errorf("%w: archive expands past %d bytes", ErrUnsafe, w.opts.MaxTotalBytes)
	}
	return nil
}

// unselected reports whether an entry that is not a regular file can be
// passed over: its name is safe and Select does not keep it, so it is never
// written. Links and devices that would be written stay refused.
func (w *writer) unselected(name string) bool {
	src, ok := safeName(name)
	if !ok {
		return false
	}
	_, keep := w.opts.Select(src)
	return !keep
}

func (w *writer) count() error {
	w.entries++
	if w.entries > w.opts.MaxEntries {
		return fmt.Errorf("%w: more than %d entries", ErrUnsafe, w.opts.MaxEntries)
	}
	return nil
}

// cleanup removes what an extraction that failed part way wrote.
func (w *writer) cleanup(dest string) {
	for i := len(w.written) - 1; i >= 0; i-- {
		_ = w.root.Remove(filepath.FromSlash(w.written[i]))
	}
	pruneEmptyDirs(dest)
}

func pruneEmptyDirs(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() {
			sub := filepath.Join(dir, e.Name())
			pruneEmptyDirs(sub)
			_ = os.Remove(sub) // only succeeds when empty
		}
	}
}

func open(dest string, opts Options) (*writer, error) {
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return nil, err
	}
	return &writer{root: root, opts: opts.withDefaults()}, nil
}

// ExtractTarGz unpacks the gzip-compressed tar at src into dest and returns
// the destination paths written (slash-separated, relative to dest). On any
// error nothing it wrote is left behind.
func ExtractTarGz(src, dest string, opts Options) (written []string, err error) {
	f, err := os.Open(src) //nolint:gosec // G304: a verified archive GraphLume downloaded
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	w, err := open(dest, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = w.root.Close() }()
	defer func() {
		if err != nil {
			w.cleanup(dest)
			written = nil
		}
	}()
	tr := tar.NewReader(gz)
	for {
		h, nerr := tr.Next()
		if errors.Is(nerr, io.EOF) {
			return w.written, nil
		}
		if nerr != nil {
			return nil, nerr
		}
		if err = w.count(); err != nil {
			return nil, err
		}
		switch h.Typeflag {
		case tar.TypeReg:
			if err = w.file(h.Name, fs.FileMode(uint32(h.Mode&math.MaxUint32)), tr); err != nil {
				return nil, err
			}
		case tar.TypeDir, tar.TypeXGlobalHeader, tar.TypeXHeader:
			if _, ok := safeName(h.Name); !ok && h.Typeflag == tar.TypeDir {
				return nil, fmt.Errorf("%w: %q", ErrUnsafe, h.Name)
			}
		default:
			if w.unselected(h.Name) {
				continue
			}
			return nil, fmt.Errorf("%w: %q has type %q", ErrUnsafe, h.Name, string(h.Typeflag))
		}
	}
}

// ExtractGz decompresses the single gzip-compressed file at src to name
// (slash-separated) under dest: a release that ships one binary as <file>.gz.
// mode's executable bits decide 0755 or 0644. It returns the destination
// paths written; on any error nothing it wrote is left behind.
func ExtractGz(src, dest, name string, mode fs.FileMode, opts Options) (written []string, err error) {
	f, err := os.Open(src) //nolint:gosec // G304: a verified archive GraphLume downloaded
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	w, err := open(dest, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = w.root.Close() }()
	defer func() {
		if err != nil {
			w.cleanup(dest)
			written = nil
		}
	}()
	if err = w.count(); err != nil {
		return nil, err
	}
	if err = w.file(name, mode, gz); err != nil {
		return nil, err
	}
	return w.written, nil
}

// ExtractZip unpacks the zip at src into dest, as ExtractTarGz.
func ExtractZip(src, dest string, opts Options) (written []string, err error) {
	zr, err := zip.OpenReader(src)
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	w, err := open(dest, opts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = w.root.Close() }()
	defer func() {
		if err != nil {
			w.cleanup(dest)
			written = nil
		}
	}()
	for _, zf := range zr.File {
		if err = w.count(); err != nil {
			return nil, err
		}
		mode := zf.Mode()
		switch {
		case mode.IsDir():
			if _, ok := safeName(zf.Name); !ok {
				return nil, fmt.Errorf("%w: %q", ErrUnsafe, zf.Name)
			}
			continue
		case !mode.IsRegular():
			if w.unselected(zf.Name) {
				continue
			}
			return nil, fmt.Errorf("%w: %q is not a regular file", ErrUnsafe, zf.Name)
		}
		rc, oerr := zf.Open()
		if oerr != nil {
			return nil, oerr
		}
		err = w.file(zf.Name, mode, rc)
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
	}
	return w.written, nil
}
