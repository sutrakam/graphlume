//go:build !linux && !darwin

package hashcache

import "os"

// keyOf has no device, inode or change time here; size and mtime only, and
// trusted() treats a zero ctime as absent.
func keyOf(fi os.FileInfo) key { return key{size: fi.Size(), mtimeNS: fi.ModTime().UnixNano()} }
