//go:build !darwin && !linux

package cli

import "os"

// statKey is what a stat says of a file or directory, to tell whether it
// changed since. This platform gives no inode change time through a stat, so
// size and modification time decide.
type statKey struct {
	size, mtime int64
	mode        os.FileMode
}

func statKeyOf(fi os.FileInfo) statKey {
	return statKey{size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode()}
}

// when is the time a write last stamped.
func (k statKey) when() int64 { return k.mtime }
