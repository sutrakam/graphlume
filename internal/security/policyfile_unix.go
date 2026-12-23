//go:build unix

package security

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// unixOwnership says this build checks a policy file by Unix owner and mode.
const unixOwnership = true

// PolicyPath is where the administrator's policy file lives on this system.
func PolicyPath() string { return "/etc/graphlume/policy.json" }

// checkOwnership accepts a policy file owned by root that neither its group
// nor others can write, in a directory with the same properties.
func checkOwnership(path string, fi os.FileInfo) error {
	return ownedBy(path, fi, 0)
}

// ownedBy is checkOwnership for owner uid, so a test can stand in for root.
func ownedBy(path string, fi os.FileInfo, uid uint32) error {
	if err := tightUnix(fi, uid); err != nil {
		return err
	}
	// Whoever can write the directory can replace the file.
	dir := filepath.Dir(path)
	di, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if err := tightUnix(di, uid); err != nil {
		return fmt.Errorf("its directory %s: %w", dir, err)
	}
	return nil
}

func tightUnix(fi os.FileInfo, uid uint32) error {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("its owner cannot be read")
	}
	if st.Uid != uid {
		want := "root"
		if uid != 0 {
			want = fmt.Sprintf("uid %d", uid)
		}
		return fmt.Errorf("owned by uid %d, not %s: only an administrator may write the policy", st.Uid, want)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("group- or world-writable (mode %04o): only an administrator may write the policy", fi.Mode().Perm())
	}
	return nil
}
