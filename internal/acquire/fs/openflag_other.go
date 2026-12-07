//go:build !unix

package fs

import "os"

// openReadFlag is a plain read-only open: off Unix there are no FIFOs in the
// file system namespace to block on.
const openReadFlag = os.O_RDONLY
