//go:build windows

package safefile

// NoFollow is 0: Windows has no O_NOFOLLOW, and OpenNoFollow's Lstat is the
// guard there.
const NoFollow = 0

func isLinkErr(error) bool { return false }
