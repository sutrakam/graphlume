package fs

import (
	"bytes"
	"io"
	"os"
)

// Git LFS pointers (G6). With the LFS filter not run, a tracked large file is
// checked out as a short text file naming the real content. It is not that
// content, so it is not indexed as if it were.

// lfsPointerPrefix opens every LFS pointer file.
const lfsPointerPrefix = "version https://git-lfs.github.com/spec/v1"

// lfsPointerHeadLen is how much of a file is looked at.
const lfsPointerHeadLen = 200

// lfsPointerMaxSize bounds a pointer: the spec caps one at 1024 bytes.
const lfsPointerMaxSize = 1024

func isLFSPointer(head []byte) bool {
	if len(head) > lfsPointerHeadLen {
		head = head[:lfsPointerHeadLen]
	}
	return bytes.HasPrefix(head, []byte(lfsPointerPrefix))
}

// lfsPointerHead reports whether the file rel, read through root, opens like
// an LFS pointer. A file that cannot be read is not called one.
func lfsPointerHead(root *os.Root, rel string) bool {
	f, err := openRegular(root, osRel(rel))
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, lfsPointerHeadLen)
	n, _ := io.ReadFull(f, buf)
	return isLFSPointer(buf[:n])
}
