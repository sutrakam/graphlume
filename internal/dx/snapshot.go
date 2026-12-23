package dx

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// A snapshot is an index artifact (index.db and manifest.json, as
// `graphlume index export` writes them) packed into one gzip-compressed tar
// file, with a SHA-256 of the archive beside it. It is what `graphlume
// snapshot pack` writes and `graphlume snapshot pull --from` reads.
//
// This file is only the container: packing two files and unpacking them
// safely. What the files must contain (the manifest, the schema, the integrity
// check, the graph invariants) and installing the database under the index
// lock are the CLI's, which already verifies a downloaded index artifact the
// same way.
//
// An archive is hostile input. ExtractSnapshot accepts only the entry names it
// is given, each once, as regular files, writes them to names it chooses, and
// enforces every size cap on the bytes actually decompressed: the sizes an
// archive declares are the attacker's to state, and gzip compresses a run of
// zeros a thousandfold.

// ErrSnapshotRefused marks an archive that was refused. Nothing it contained
// has been kept.
var ErrSnapshotRefused = errors.New("snapshot refused")

// ErrSnapshotChecksum marks an archive whose SHA-256 does not match, or that
// was given no checksum to match.
var ErrSnapshotChecksum = errors.New("snapshot checksum")

// ChecksumSuffix is appended to an archive's name for the file that carries
// its SHA-256, in sha256sum's format.
const ChecksumSuffix = ".sha256"

// PackSnapshot writes the files of dir named in names into a gzip-compressed
// tar at out, then writes out+ChecksumSuffix, and returns the archive's
// SHA-256. Both files are written to a temporary name and renamed into place,
// so a reader never sees half an archive; both are readable by the user only.
func PackSnapshot(dir string, names []string, out string) (sum string, err error) {
	if err := os.MkdirAll(filepath.Dir(out), 0o750); err != nil {
		return "", fmt.Errorf("create the output directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(out), ".snapshot-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create the snapshot: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return "", err
	}

	h := sha256.New()
	bw := bufio.NewWriterSize(io.MultiWriter(tmp, h), 1<<16)
	gz := gzip.NewWriter(bw)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		if err := addTarFile(tw, filepath.Join(dir, name), name); err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", fmt.Errorf("finish the snapshot: %w", err)
	}
	if err := gz.Close(); err != nil {
		return "", fmt.Errorf("finish the snapshot: %w", err)
	}
	if err := bw.Flush(); err != nil {
		return "", fmt.Errorf("write the snapshot: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("write the snapshot: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("write the snapshot: %w", err)
	}
	sum = hex.EncodeToString(h.Sum(nil))
	if err := os.Rename(tmpName, out); err != nil {
		return "", fmt.Errorf("place the snapshot: %w", err)
	}
	line := sum + "  " + filepath.Base(out) + "\n"
	if err := writeFileAtomic(out+ChecksumSuffix, []byte(line)); err != nil {
		return "", fmt.Errorf("write the checksum: %w", err)
	}
	return sum, nil
}

func addTarFile(tw *tar.Writer, src, name string) error {
	f, err := os.Open(filepath.Clean(src))
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", name)
	}
	hdr := &tar.Header{
		Typeflag: tar.TypeReg,
		Name:     name,
		Mode:     0o600,
		Size:     fi.Size(),
		ModTime:  fi.ModTime().UTC(),
		Format:   tar.FormatPAX,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	n, err := io.Copy(tw, f)
	if err != nil {
		return fmt.Errorf("pack %s: %w", name, err)
	}
	if n != fi.Size() {
		return fmt.Errorf("pack %s: it changed size while being packed", name)
	}
	return nil
}

func writeFileAtomic(path string, data []byte) (err error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".snapshot-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ReadChecksumFile reads the SHA-256 from a file in sha256sum's format (the
// first field of the first line). It is bounded, since it sits beside an
// archive that came from somewhere else.
func ReadChecksumFile(path string) (string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return "", fmt.Errorf("%w: %s holds no checksum", ErrSnapshotChecksum, filepath.Base(path))
	}
	sum := strings.ToLower(fields[0])
	if !sha256Hex.MatchString(sum) {
		return "", fmt.Errorf("%w: %s does not hold a SHA-256", ErrSnapshotChecksum, filepath.Base(path))
	}
	return sum, nil
}

// VerifySnapshotChecksum hashes the archive and compares it with want, a
// 64-digit hexadecimal SHA-256. The check is not optional: an empty want is
// refused, because an archive nobody vouched for is not unpacked at all.
func VerifySnapshotChecksum(path, want string) error {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		return fmt.Errorf("%w: no SHA-256 to verify the archive against", ErrSnapshotChecksum)
	}
	if !sha256Hex.MatchString(want) {
		return fmt.Errorf("%w: %q is not a SHA-256 (64 hexadecimal digits)", ErrSnapshotChecksum, want)
	}
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("hash the archive: %w", err)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		return fmt.Errorf("%w: the archive's SHA-256 is %s, expected %s; it is corrupt or was altered",
			ErrSnapshotChecksum, got[:12], want[:12])
	}
	return nil
}

// ExtractSnapshot unpacks a gzip-compressed tar from r into dir, which must
// exist and be empty. allowed maps each entry name the archive must contain to
// the most bytes it may decompress to; every one must be present exactly once.
//
// Refused, never sanitised: any other name (an absolute path, a "..", a
// subdirectory, "./index.db"), a link, device or directory entry, a
// duplicate, a declared or actual size over the cap, and data after the tar's
// end. Each file is written to filepath.Join(dir, name) for a name from
// allowed, created with O_EXCL and mode 0600, so nothing the archive says can
// choose where bytes land. On error the caller discards dir.
func ExtractSnapshot(r io.Reader, dir string, allowed map[string]int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("%w: not a gzip file: %w", ErrSnapshotRefused, err)
	}
	defer func() { _ = gz.Close() }()
	gz.Multistream(false)

	tr := tar.NewReader(gz)
	seen := make(map[string]bool, len(allowed))
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: not a valid archive: %w", ErrSnapshotRefused, err)
		}
		limit, ok := allowed[hdr.Name]
		if !ok {
			return fmt.Errorf("%w: unexpected entry %q", ErrSnapshotRefused, clipName(hdr.Name))
		}
		if seen[hdr.Name] {
			return fmt.Errorf("%w: %q appears twice", ErrSnapshotRefused, hdr.Name)
		}
		seen[hdr.Name] = true
		if hdr.Typeflag != tar.TypeReg {
			return fmt.Errorf("%w: %q is not a regular file", ErrSnapshotRefused, hdr.Name)
		}
		if hdr.Size < 0 || hdr.Size > limit {
			return fmt.Errorf("%w: %q declares %d bytes, over the %d-byte cap", ErrSnapshotRefused, hdr.Name, hdr.Size, limit)
		}
		// hdr.Name is a key of allowed, checked above: a fixed name chosen by
		// the caller, so the destination cannot leave dir.
		if err := extractSnapshotEntry(tr, filepath.Join(dir, hdr.Name), hdr.Name, limit); err != nil { //nolint:gosec // G305: see above
			return err
		}
	}
	// Sorted, so a snapshot missing two files names the same one every time.
	missing := make([]string, 0, len(allowed))
	for name := range allowed {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		return fmt.Errorf("%w: it has no %s", ErrSnapshotRefused, strings.Join(missing, " and no "))
	}
	// After the tar's end a snapshot holds at most the zero padding tar
	// writers add to fill a record. Reading it to the end also makes the gzip
	// reader check its CRC and length, so a damaged stream is refused here
	// rather than passing because the damage fell after the last entry.
	tail, err := io.ReadAll(io.LimitReader(gz, maxSnapshotTrailer+1))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSnapshotRefused, err)
	}
	if len(tail) > maxSnapshotTrailer {
		return fmt.Errorf("%w: data after the end of the archive", ErrSnapshotRefused)
	}
	for _, b := range tail {
		if b != 0 {
			return fmt.Errorf("%w: data after the end of the archive", ErrSnapshotRefused)
		}
	}
	return nil
}

// maxSnapshotTrailer bounds the zero padding accepted after a tar's end. tar
// pads to 10 KiB records by default; 64 KiB covers any blocking factor in use.
const maxSnapshotTrailer = 64 << 10

func extractSnapshotEntry(r io.Reader, dst, name string, limit int64) (err error) {
	out, err := os.OpenFile(filepath.Clean(dst), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	// One byte past the cap is read so an over-long entry is detected; the
	// tar reader already stops at the declared size, which was capped above,
	// and this bounds it again on what is actually written.
	n, err := io.Copy(out, io.LimitReader(r, limit+1))
	if err != nil {
		return fmt.Errorf("%w: unpack %s: %w", ErrSnapshotRefused, name, err)
	}
	if n > limit {
		return fmt.Errorf("%w: %s expands past the %d-byte cap", ErrSnapshotRefused, name, limit)
	}
	return nil
}

// clipName bounds an archive-supplied name before it is quoted in an error.
func clipName(s string) string {
	const max = 80
	if len(s) > max {
		return s[:max] + "…"
	}
	return s
}
