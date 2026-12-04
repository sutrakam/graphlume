//go:build darwin

package hashcache

import (
	"os"
	"syscall"
)

func keyOf(fi os.FileInfo) key {
	k := key{size: fi.Size(), mtimeNS: fi.ModTime().UnixNano()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		k.dev, k.ino = uint64(st.Dev), uint64(st.Ino)                    //nolint:unconvert,gosec // differs by GOARCH; G115: Dev is an identity compared for equality only, and sign extension is injective
		k.ctime = int64(st.Ctimespec.Sec)*1e9 + int64(st.Ctimespec.Nsec) //nolint:unconvert // differs by GOARCH
	}
	return k
}
