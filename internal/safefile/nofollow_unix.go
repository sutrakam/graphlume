//go:build !windows

package safefile

import (
	"errors"

	"golang.org/x/sys/unix"
)

// NoFollow is added to an open's flags so the open fails on a link.
const NoFollow = unix.O_NOFOLLOW

// isLinkErr reports the error an open with O_NOFOLLOW gives on a link.
func isLinkErr(err error) bool { return errors.Is(err, unix.ELOOP) }
