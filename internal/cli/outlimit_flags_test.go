package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// TestOutAndLimitFlagsConsistent: one vocabulary for "where to write" and "how
// many". Every command's output-file flag is --out/-o and every row cap is
// --limit/-n, and the commands that used another spelling still accept it as a
// hidden deprecated alias.
func TestOutAndLimitFlagsConsistent(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		c.LocalFlags().VisitAll(func(f *pflag.Flag) {
			switch f.Name {
			case "out":
				if f.Shorthand != "o" {
					t.Errorf("%s --out has shorthand %q, want -o", c.CommandPath(), f.Shorthand)
				}
			case "limit":
				if f.Shorthand != "n" {
					t.Errorf("%s --limit has shorthand %q, want -n", c.CommandPath(), f.Shorthand)
				}
			case "lines", "bundle-out", "contract-out":
				if !f.Hidden || f.Deprecated == "" {
					t.Errorf("%s --%s should be a hidden deprecated alias", c.CommandPath(), f.Name)
				}
			}
		})
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	root := NewRoot()
	walk(root)

	for _, path := range [][]string{{"bundle"}, {"doctor"}, {"export"}, {"rename"}, {"logs"}, {"scip", "import"}} {
		c, _, err := root.Find(path)
		if err != nil {
			t.Fatalf("find %v: %v", path, err)
		}
		switch strings.Join(path, " ") {
		case "logs":
			if c.Flags().Lookup("limit") == nil {
				t.Errorf("logs has no --limit")
			}
		case "scip import":
		default:
			if c.Flags().Lookup("out") == nil {
				t.Errorf("%s has no --out", c.CommandPath())
			}
		}
	}
}

// TestMaxBytesOffMeansNoCap: --max-bytes 0 and off remove the cap, a number
// is a cap, unset is the default, and a negative value is refused.
func TestMaxBytesOffMeansNoCap(t *testing.T) {
	for _, tc := range []struct {
		in      string
		want    int64
		wantErr bool
	}{
		{"", 0, false},
		{"0", -1, false},
		{"off", -1, false},
		{"OFF", -1, false},
		{"1048576", 1048576, false},
		{"-1", 0, true},
		{"-5", 0, true},
		{"lots", 0, true},
	} {
		got, err := parseMaxBytes(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("parseMaxBytes(%q) err = %v, wantErr %v", tc.in, err, tc.wantErr)
			continue
		}
		if err == nil && got != tc.want {
			t.Errorf("parseMaxBytes(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
}
