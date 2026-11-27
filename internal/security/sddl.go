package security

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// checkSDDL applies the Windows policy-file rule to a security descriptor in
// SDDL, the form Windows renders one in: the owner must be an administrator
// account, and no allow entry that applies to the file may give anyone else
// a right to change it. It is plain string work, so the rule is tested on
// every system, not only on Windows.
func checkSDDL(sddl string) error {
	parts, err := sddlParts(sddl)
	if err != nil {
		return err
	}
	owner, ok := parts['O']
	if !ok {
		return errors.New("its owner cannot be read")
	}
	if !adminSID(owner) {
		return fmt.Errorf("owned by %s, not Administrators or SYSTEM: only an administrator may write the policy", owner)
	}
	dacl, ok := parts['D']
	if !ok || strings.Contains(dacl, "NO_ACCESS_CONTROL") {
		return errors.New("it has no access list, so anyone may write it")
	}
	for _, ace := range sddlACEs(dacl) {
		f := strings.Split(ace, ";")
		if len(f) < 6 {
			return fmt.Errorf("an access entry %q cannot be read", ace)
		}
		typ, flags, rights, sid := f[0], f[1], f[2], f[5]
		if typ != "A" && typ != "OA" {
			continue // deny and audit entries grant nothing
		}
		if strings.Contains(flags, "IO") {
			continue // inherit-only: it applies to children, not this file
		}
		mask, err := sddlRights(rights)
		if err != nil {
			return err
		}
		if mask&writeRights != 0 && !adminSID(sid) {
			return fmt.Errorf("%s may change it (rights %s): only an administrator may write the policy", sid, rights)
		}
	}
	return nil
}

// sddlParts splits an SDDL string into its O:, G:, D: and S: components.
func sddlParts(s string) (map[byte]string, error) {
	parts := map[byte]string{}
	depth, start := 0, -1
	var key byte
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth == 0 && i+1 < len(s) && s[i+1] == ':' && strings.IndexByte("OGDS", c) >= 0:
			if start >= 0 {
				parts[key] = s[start:i]
			}
			key, start = c, i+2
			i++
		}
	}
	if start < 0 || depth != 0 {
		return nil, fmt.Errorf("its security descriptor %q cannot be read", s)
	}
	parts[key] = s[start:]
	return parts, nil
}

// sddlACEs returns the bodies of the parenthesised entries of a DACL.
func sddlACEs(dacl string) []string {
	var out []string
	for {
		open := strings.IndexByte(dacl, '(')
		if open < 0 {
			return out
		}
		end := strings.IndexByte(dacl[open:], ')')
		if end < 0 {
			return out
		}
		out = append(out, dacl[open+1:open+end])
		dacl = dacl[open+end+1:]
	}
}

// writeRights are the access rights that let a holder change a file, its
// attributes, its access list or its owner, or delete it.
const writeRights uint32 = 0x2 | 0x4 | 0x10 | 0x40 | 0x100 | // write data, append, write EA, delete child, write attributes
	0x10000 | 0x40000 | 0x80000 | // DELETE, WRITE_DAC, WRITE_OWNER
	0x2000000 | 0x10000000 | 0x40000000 // MAXIMUM_ALLOWED, GENERIC_ALL, GENERIC_WRITE

// sddlRightCodes are the two-letter right codes SDDL writes.
var sddlRightCodes = map[string]uint32{
	"GA": 0x10000000, "GR": 0x80000000, "GW": 0x40000000, "GX": 0x20000000,
	"RC": 0x20000, "SD": 0x10000, "WD": 0x40000, "WO": 0x80000,
	"RP": 0x10, "WP": 0x20, "CC": 0x1, "DC": 0x2, "LC": 0x4, "SW": 0x8, "LO": 0x80, "DT": 0x40, "CR": 0x100,
	"FA": 0x1f01ff, "FR": 0x120089, "FW": 0x120116, "FX": 0x1200a0,
	"KA": 0xf003f, "KR": 0x20019, "KW": 0x20006, "KX": 0x20019,
}

// sddlRights decodes an SDDL rights field: a hex mask, or two-letter codes.
func sddlRights(r string) (uint32, error) {
	if strings.HasPrefix(r, "0x") || strings.HasPrefix(r, "0X") {
		v, err := strconv.ParseUint(r[2:], 16, 32)
		if err != nil {
			return 0, fmt.Errorf("access rights %q cannot be read", r)
		}
		return uint32(v), nil
	}
	if len(r)%2 != 0 {
		return 0, fmt.Errorf("access rights %q cannot be read", r)
	}
	var mask uint32
	for i := 0; i < len(r); i += 2 {
		v, ok := sddlRightCodes[r[i:i+2]]
		if !ok {
			return 0, fmt.Errorf("access right %q is not known", r[i:i+2])
		}
		mask |= v
	}
	return mask, nil
}

// adminSID reports a SID, as SDDL writes it, that is an administrator:
// SYSTEM, the Administrators group, or TrustedInstaller.
func adminSID(sid string) bool {
	switch strings.ToUpper(strings.TrimSpace(sid)) {
	case "SY", "BA", "S-1-5-18", "S-1-5-32-544",
		"S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464":
		return true
	}
	return false
}
