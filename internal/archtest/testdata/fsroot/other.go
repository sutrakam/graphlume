package fsroot

import "os"

// other.go is not one of the files the rule covers.
func other(dir string) {
	_, _ = os.ReadFile(dir)
}
