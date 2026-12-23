package security

import (
	"strings"
	"testing"
)

const me = "S-1-5-21-1-2-3-1001"

func TestCheckSecretSDDL(t *testing.T) {
	cases := []struct {
		name, sddl, wantErr string
	}{
		{"owner only", "O:" + me + "D:P(A;;FA;;;" + me + ")", ""},
		{"owner plus system and admins", "O:" + me + "D:P(A;;FA;;;" + me + ")(A;;FA;;;SY)(A;;FA;;;BA)", ""},
		{"someone else owns it", "O:S-1-5-21-9-9-9-500D:P(A;;FA;;;" + me + ")", "owned by"},
		{"users can read it", "O:" + me + "D:P(A;;FA;;;" + me + ")(A;;FR;;;BU)", "BU may read it"},
		{"everyone can read it", "O:" + me + "D:(A;;0x1;;;WD)", "WD may read it"},
		{"no DACL", "O:" + me, "no access list"},
		{"inherit-only entry is ignored", "O:" + me + "D:P(A;;FA;;;" + me + ")(A;IO;FR;;;BU)", ""},
	}
	for _, c := range cases {
		err := checkSecretSDDL(c.sddl, me)
		switch {
		case c.wantErr == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.name, err)
		case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
			t.Errorf("%s: err = %v, want one containing %q", c.name, err, c.wantErr)
		}
	}
}
