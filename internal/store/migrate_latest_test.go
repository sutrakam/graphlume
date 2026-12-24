package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLatestVersionRefusesAMalformedMigrationSet(t *testing.T) {
	sql := &fstest.MapFile{Data: []byte("SELECT 1;\n")}
	for _, tc := range []struct {
		name    string
		fs      fstest.MapFS
		want    int
		wantErr string
	}{
		{"highest of several", fstest.MapFS{"0002_b.sql": sql, "0010_c.sql": sql, "0001_a.sql": sql}, 10, ""},
		{"none", fstest.MapFS{"README.md": sql}, 0, ""},
		{"duplicate version", fstest.MapFS{"0001_a.sql": sql, "0001_b.sql": sql}, 0, "duplicate migration version 1"},
		{"no version", fstest.MapFS{"init.sql": sql}, 0, "want NNNN_name.sql"},
		{"bad version", fstest.MapFS{"00x1_a.sql": sql}, 0, "bad version"},
	} {
		restore := WithMigrationsForTesting(tc.fs)
		got, err := LatestVersion()
		restore()
		if tc.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: LatestVersion = %d, %v; want an error naming %q", tc.name, got, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: LatestVersion = %d, %v; want %d", tc.name, got, err, tc.want)
		}
	}
}

type codedErr int

func (e codedErr) Error() string { return fmt.Sprintf("sqlite error %d", int(e)) }
func (e codedErr) Code() int     { return int(e) }

func TestIsBusyKnowsBusyAndLockedWithOrWithoutAnExtendedCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{codedErr(5), true},        // SQLITE_BUSY
		{codedErr(6), true},        // SQLITE_LOCKED
		{codedErr(5 | 2<<8), true}, // SQLITE_BUSY_SNAPSHOT
		{codedErr(6 | 1<<8), true}, // SQLITE_LOCKED_SHAREDCACHE
		{fmt.Errorf("checkpoint: %w", codedErr(5)), true},
		{codedErr(1), false},                      // SQLITE_ERROR
		{errors.New("database is locked"), false}, // text is not a code
		{nil, false},
	} {
		if got := IsBusy(tc.err); got != tc.want {
			t.Errorf("IsBusy(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
