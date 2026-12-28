package store

import (
	"context"
	"errors"
	"fmt"

	"modernc.org/sqlite"
)

// CopyTo writes a consistent copy of the database to the new file dst, page by
// page in one read transaction: other processes may go on writing the
// database, and what they commit meanwhile is not in the copy. VACUUM INTO
// gives the same rows and builds every table and index anew to do it, about
// three times the work on an index of 240 MB.
func (d *DB) CopyTo(ctx context.Context, dst string) error {
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	return conn.Raw(func(dc any) error {
		if c, ok := dc.(*passConn); ok {
			dc = c.base
		}
		c, ok := dc.(interface {
			NewBackup(dstURI string) (*sqlite.Backup, error)
		})
		if !ok {
			return fmt.Errorf("store: a %T cannot copy its database", dc)
		}
		b, err := c.NewBackup("file:" + uriPath(dst))
		if err != nil {
			return err
		}
		more, err := b.Step(-1)
		if err == nil && more {
			err = errors.New("the copy stopped before the last page")
		}
		return errors.Join(err, b.Finish())
	})
}
