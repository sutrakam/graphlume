//go:build windows

package config

// dirInode is 0 on Windows: os.Stat exposes no file index, so the identity
// there rests on the root commit and origin.
func dirInode(string) uint64 { return 0 }
