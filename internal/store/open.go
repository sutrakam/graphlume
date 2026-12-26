package store

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/safefile"
)

// RebuildingFile is the record, inside the .graphlume directory, that the
// index was found damaged, was set aside and is being built again. It is what
// status and the first line of an answer read while the new index is empty or
// part way built.
const RebuildingFile = "index-rebuilding.status"

// SetAsideStamp is the UTC time in the name of a set-aside index:
// index.db.damaged-20261210T120000Z.
const SetAsideStamp = "20060102T150405Z"

// SetAside moves the index at path, with its -wal and -shm files, to
// <path>.<kind>-<stamp> beside it and returns that name. Nothing is deleted.
// It is the one set-aside every caller (the open check, init, the trust
// check) uses, so their copies are named alike and pruned alike.
func SetAside(path, kind string, now time.Time) (string, error) {
	backup := path + "." + kind + "-" + now.UTC().Format(SetAsideStamp)
	if err := os.Rename(path, backup); err != nil {
		return "", err
	}
	for _, ext := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(path + ext); err == nil {
			_ = os.Rename(path+ext, backup+ext)
		}
	}
	return backup, nil
}

var sqliteHeader = []byte("SQLite format 3\x00")

// Rebuilding says that the index was damaged and a new one is being built.
type Rebuilding struct {
	// At is when the damaged file was set aside, RFC3339.
	At string `json:"at"`
	// Backup is the base name of the damaged file's new name.
	Backup string `json:"backup"`
	// Detail is what SQLite's quick check said.
	Detail string `json:"detail"`
}

// Verdict is the outcome of CheckIndexFile.
type Verdict int

const (
	// IndexAbsent: there is no file at the path.
	IndexAbsent Verdict = iota
	// IndexHealthy: the file passed quick_check.
	IndexHealthy
	// IndexSetAside: the file was damaged and was moved aside.
	IndexSetAside
	// IndexForeign: the file is a SQLite database that is not a GraphLume
	// index. It is left exactly where it is.
	IndexForeign
)

// CheckIndexFile runs PRAGMA quick_check on the index file at path before it
// is used. A damaged GraphLume index is moved, with its WAL and shared-memory
// files, to a dated backup beside it (nothing is deleted) and a Rebuilding
// record is written for status and answers; the caller then builds a new
// index. A healthy file, a missing file and a SQLite file that GraphLume did
// not write are not touched. The returned backup is the set-aside path.
func CheckIndexFile(ctx context.Context, path string, now time.Time) (Verdict, string, error) {
	fi, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return IndexAbsent, "", nil
	}
	if err != nil {
		return IndexAbsent, "", fmt.Errorf("check the index at %s: %w", path, err)
	}
	if !fi.Mode().IsRegular() {
		return IndexForeign, "", nil
	}
	detail, err := quickCheckFile(ctx, path, fi.Size())
	if err != nil {
		return IndexAbsent, "", err
	}
	if detail == "" {
		return IndexHealthy, "", nil
	}
	if isForeignSQLite(ctx, path) {
		return IndexForeign, "", nil
	}
	backup, err := SetAside(path, "damaged", now)
	if err != nil {
		return IndexAbsent, "", fmt.Errorf("move the damaged index aside: %w", err)
	}
	body := fmt.Sprintf("timestamp=%s\nbackup=%s\ndetail=%s\n", now.UTC().Format(time.RFC3339),
		filepath.Base(backup), strings.ReplaceAll(detail, "\n", " "))
	_ = safefile.WriteAtomic(filepath.Join(filepath.Dir(path), RebuildingFile), []byte(body), 0o600)
	return IndexSetAside, backup, nil
}

// HeaderSuspect is an O(1) look at the index file: its SQLite header, page
// size and length. It says whether the file is suspect, and why, so a caller
// on a hot path (a server starting) runs the full quick check (O(index size))
// at once only when this finds something, and otherwise later or not at all.
// A file it passes may still hold a damaged page; one it flags may still be
// sound (a crash left a journal to replay), which the quick check decides.
func HeaderSuspect(path string) (bool, string) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return true, err.Error()
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return true, err.Error()
	}
	head := make([]byte, 100)
	if _, err := io.ReadFull(f, head); err != nil {
		return true, "the file is shorter than a SQLite header"
	}
	if !bytes.Equal(head[:len(sqliteHeader)], sqliteHeader) {
		return true, "the file does not start with a SQLite header"
	}
	pageSize := int64(binary.BigEndian.Uint16(head[16:18]))
	if pageSize == 1 {
		pageSize = 65536
	}
	if pageSize < 512 || pageSize > 65536 || pageSize&(pageSize-1) != 0 {
		return true, fmt.Sprintf("the header names an invalid page size %d", pageSize)
	}
	size := fi.Size()
	if size%pageSize != 0 {
		return true, fmt.Sprintf("the file's %d bytes are not a whole number of %d-byte pages", size, pageSize)
	}
	pages := int64(binary.BigEndian.Uint32(head[28:32]))
	counter, validFor := binary.BigEndian.Uint32(head[24:28]), binary.BigEndian.Uint32(head[92:96])
	if pages > 0 && counter == validFor && !nonEmptyFile(path+"-wal") && pages*pageSize != size {
		return true, fmt.Sprintf("the header counts %d pages, the file holds %d", pages, size/pageSize)
	}
	return false, ""
}

func nonEmptyFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Size() > 0
}

// quickCheckFile returns "" when the file reads and passes quick_check, and
// what is wrong with it when it does not. An error is a reason the check
// could not be made (not damage): the file is left alone.
func quickCheckFile(ctx context.Context, path string, size int64) (string, error) {
	if size == 0 {
		return "the file is empty", nil
	}
	db, err := Open(ctx, Options{Path: path, ReadOnly: true})
	if err != nil {
		if IsCorrupt(err) {
			return err.Error(), nil
		}
		return "", fmt.Errorf("open the index at %s to check it: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	var verdict string
	err = db.DB.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&verdict)
	switch {
	case err != nil && IsCorrupt(err):
		return err.Error(), nil
	case err != nil:
		return "", fmt.Errorf("check the index at %s: %w", path, err)
	case verdict != "ok":
		return verdict, nil
	}
	return "", nil
}

// isForeignSQLite reports whether path is a readable SQLite database that has
// no GraphLume schema. A file whose header is not SQLite's, or whose schema
// cannot be read, is damage, not a foreign database.
func isForeignSQLite(ctx context.Context, path string) bool {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return false
	}
	head := make([]byte, len(sqliteHeader))
	_, err = io.ReadFull(f, head)
	_ = f.Close()
	if err != nil || !bytes.Equal(head, sqliteHeader) {
		return false
	}
	db, err := Open(ctx, Options{Path: path, ReadOnly: true})
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.DB.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name='schema_migrations'`).Scan(&n); err != nil {
		return false
	}
	return n == 0
}

// ReadRebuilding returns the record of an index being built again after it
// was set aside, or nil when there is none.
func ReadRebuilding(metaDir string) *Rebuilding {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(metaDir, RebuildingFile)))
	if err != nil {
		return nil
	}
	var r Rebuilding
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		switch k {
		case "timestamp":
			r.At = v
		case "backup":
			r.Backup = v
		case "detail":
			r.Detail = v
		}
	}
	if r.At == "" {
		return nil
	}
	return &r
}

// ClearRebuilding removes the record once the new index is complete.
func ClearRebuilding(metaDir string) {
	_ = os.Remove(filepath.Join(metaDir, RebuildingFile))
}

// RebuildingLead is the clause an answer's first line carries while the index
// is being built again; the answer opens with UNRELIABLE and this clause.
const RebuildingLead = "index rebuilding"
