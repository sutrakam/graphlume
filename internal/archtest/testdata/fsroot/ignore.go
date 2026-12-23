package fsroot

import "os"

func ignore(dir string) {
	_, _ = os.Lstat(dir) // want
}
