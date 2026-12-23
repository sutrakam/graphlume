//go:build windows

package procreg

// ownedByMe: the registry lives under the user's own profile on Windows,
// which other users cannot write.
func ownedByMe(string) bool { return true }
