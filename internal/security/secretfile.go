package security

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// CheckSecretFile reports whether path is fit to hold a secret the process
// will trust: a regular file, not a symbolic link, owned by the current user,
// and readable by nobody else. The rule differs from the policy file's (owned
// by an administrator, writable by nobody else): a secret's risk is being
// read.
func CheckSecretFile(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return errors.New("it is a symbolic link; a token file must be the file itself")
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("it is not a regular file (mode %v)", fi.Mode())
	}
	return checkSecretOwnership(path, fi)
}

// readRights are the access rights that let a holder read a file's contents.
const readRights uint32 = 0x1 | // FILE_READ_DATA
	0x2000000 | 0x10000000 | 0x80000000 // MAXIMUM_ALLOWED, GENERIC_ALL, GENERIC_READ

// checkSecretSDDL applies the secret-file rule to a security descriptor in
// SDDL: the owner is user (a SID string), and no allow entry that applies to
// the file gives read access to anyone but the owner, SYSTEM or
// Administrators. Plain string work, so it is tested on every system.
func checkSecretSDDL(sddl, user string) error {
	parts, err := sddlParts(sddl)
	if err != nil {
		return err
	}
	owner, ok := parts['O']
	if !ok {
		return errors.New("its owner cannot be read")
	}
	if !strings.EqualFold(strings.TrimSpace(owner), user) {
		return fmt.Errorf("owned by %s, not the current user %s", owner, user)
	}
	dacl, ok := parts['D']
	if !ok || strings.Contains(dacl, "NO_ACCESS_CONTROL") {
		return errors.New("it has no access list, so anyone may read it")
	}
	for _, ace := range sddlACEs(dacl) {
		f := strings.Split(ace, ";")
		if len(f) < 6 {
			return fmt.Errorf("an access entry %q cannot be read", ace)
		}
		typ, flags, rights, sid := f[0], f[1], f[2], f[5]
		if typ != "A" && typ != "OA" {
			continue
		}
		if strings.Contains(flags, "IO") {
			continue
		}
		mask, err := sddlRights(rights)
		if err != nil {
			return err
		}
		s := strings.ToUpper(strings.TrimSpace(sid))
		if mask&readRights != 0 && s != strings.ToUpper(user) && s != "OW" && !adminSID(s) {
			return fmt.Errorf("%s may read it (rights %s)", sid, rights)
		}
	}
	return nil
}
