package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// refreshStampName is the file a writer touches after it brought the index
// up to date with the working tree: the edit check, the auto-index pass and
// the writer-lease leader write it. A reader that left a hint waits for a
// stamp newer than its hint.
const refreshStampName = "refresh.stamp"

// writeRefreshStamp records that the index matched the tree as of at.
func writeRefreshStamp(metaDir string, at time.Time) error {
	tmp := filepath.Join(metaDir, refreshStampName+".tmp")
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(at.UnixNano(), 10)+"\n"), 0o600); err != nil { //nolint:gosec // G703: built from the project's own .graphlume directory or index path
		return err
	}
	return os.Rename(tmp, filepath.Join(metaDir, refreshStampName)) //nolint:gosec // G703: built from the project's own .graphlume directory or index path
}

// readRefreshStamp is the time the last writer recorded.
func readRefreshStamp(metaDir string) (time.Time, error) {
	b, err := os.ReadFile(filepath.Clean(filepath.Join(metaDir, refreshStampName))) //nolint:gosec // G703: built from the project's own .graphlume directory or index path
	if err != nil {
		return time.Time{}, err
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return time.Time{}, errors.New("refresh stamp unreadable")
	}
	return time.Unix(0, n), nil
}
