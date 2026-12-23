package store

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
)

// An index stamp tells an index this machine built, or checked and accepted,
// from one it did not (migration 0022). The stamp is a random nonce and
// HMAC-SHA256(key, stampDomain || nonce) under a key only this machine holds,
// so a database written anywhere else (a repository's committed
// .graphlume/index.db, a copy from another machine) carries no stamp that
// verifies here, and one cannot be made for it without the key.

// stampDomain separates the stamp's MAC from any other use of the key.
const stampDomain = "graphlume index stamp v1\x00"

// stampKey supplies the machine key. Nil leaves new databases unstamped: the
// store package and its tests never read a key, and only a program that sets
// one (internal/cli) stamps.
var stampKey atomic.Pointer[func() ([]byte, error)]

// SetStampKey makes Migrate stamp every database it creates with the key f
// returns. f is called only when a database is created.
func SetStampKey(f func() ([]byte, error)) {
	if f == nil {
		stampKey.Store(nil)
		return
	}
	stampKey.Store(&f)
}

func stampMAC(key []byte, nonce string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(stampDomain))
	m.Write([]byte(nonce))
	return hex.EncodeToString(m.Sum(nil))
}

// StampState is what an index's stamp says about it.
type StampState int

const (
	// StampValid: the stamp verifies under this machine's key.
	StampValid StampState = iota
	// StampMissing: no stamp row, or no index_stamp table (an index older
	// than migration 0022, or one whose stamp was dropped by an export).
	StampMissing
	// StampInvalid: a stamp that does not verify under this machine's key.
	StampInvalid
)

// ReadStamp checks db's stamp against key.
func ReadStamp(ctx context.Context, db *sql.DB, key []byte) (StampState, error) {
	var nonce, mac string
	err := db.QueryRowContext(ctx, `SELECT nonce, mac FROM index_stamp WHERE id = 1`).Scan(&nonce, &mac)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return StampMissing, nil
	case err != nil && strings.Contains(err.Error(), "no such table"):
		return StampMissing, nil
	case err != nil:
		return StampMissing, err
	}
	if len(key) == 0 || !hmac.Equal([]byte(mac), []byte(stampMAC(key, nonce))) {
		return StampInvalid, nil
	}
	return StampValid, nil
}

// WriteStamp gives db a new stamp under key, replacing any it had. db must be
// at schema 0022 or later. It writes on the store's writer connection.
func WriteStamp(ctx context.Context, db *sql.DB, key []byte) error {
	return writeStamp(ctx, writerOf(db), key)
}

// execer is a *sql.DB or a *sql.Tx.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// writeStamp writes a new stamp under key through ex.
func writeStamp(ctx context.Context, ex execer, key []byte) error {
	if len(key) == 0 {
		return errors.New("stamp the index: no machine key")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Errorf("stamp the index: %w", err)
	}
	nonce := hex.EncodeToString(raw[:])
	if _, err := ex.ExecContext(ctx,
		`INSERT INTO index_stamp(id, nonce, mac) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET nonce = excluded.nonce, mac = excluded.mac`,
		nonce, stampMAC(key, nonce)); err != nil {
		return fmt.Errorf("stamp the index: %w", err)
	}
	return nil
}

// ClearStamp removes db's stamp, for a copy of the index that leaves the
// machine (a snapshot, an exported artifact): the stamp is valid only here,
// and a copy carrying it could be put back in place of the index by someone
// who has seen the copy.
func ClearStamp(ctx context.Context, db *sql.DB) error {
	_, err := writerOf(db).ExecContext(ctx, `DELETE FROM index_stamp`)
	if err != nil && strings.Contains(err.Error(), "no such table") {
		return nil
	}
	return err
}

// isEmptyDatabase reports whether db has no schema at all: a database being
// created, which the caller may stamp once it is migrated.
func isEmptyDatabase(ctx context.Context, db interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}) (bool, error) {
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master`).Scan(&n); err != nil {
		return false, err
	}
	return n == 0, nil
}

// onDisk reports whether db's main database is a file, not in memory.
func onDisk(ctx context.Context, db *sql.DB) bool {
	var file string
	if err := db.QueryRowContext(ctx, `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&file); err != nil {
		return false
	}
	return file != ""
}

// createdStampKey is the key to stamp a database Migrate is creating with:
// nil when no key is set or the database is not a file.
func createdStampKey(ctx context.Context, w *sql.DB) ([]byte, error) {
	f := stampKey.Load()
	if f == nil || !onDisk(ctx, w) {
		return nil, nil
	}
	key, err := (*f)()
	if err != nil {
		return nil, fmt.Errorf("stamp the new index: %w", err)
	}
	if len(key) == 0 {
		return nil, errors.New("stamp the new index: no machine key")
	}
	return key, nil
}
