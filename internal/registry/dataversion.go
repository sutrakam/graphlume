package registry

import (
	"context"
)

// DataVersion reports SQLite's PRAGMA data_version read on one connection the
// registry keeps for the purpose: the number changes whenever another
// connection (the writer pool, another process) commits to the file, so two
// equal readings mean nothing was written in between.
//
// ok is false when the store has no separate writer (an in-memory or
// single-connection store): there the pragma does not move for the
// connection's own writes, so a caller must not trust it as a change signal.
func (r *Registry) DataVersion(ctx context.Context) (version int64, ok bool) {
	if r == nil || r.db == nil || !r.db.SeparateWriter() {
		return 0, false
	}
	r.dvMu.Lock()
	defer r.dvMu.Unlock()
	if r.dvConn == nil {
		c, err := r.db.DB.Conn(ctx)
		if err != nil {
			return 0, false
		}
		r.dvConn = c
	}
	if err := r.dvConn.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&version); err != nil {
		_ = r.dvConn.Close()
		r.dvConn = nil
		return 0, false
	}
	return version, true
}
