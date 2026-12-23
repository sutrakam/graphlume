package security

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestLoadMachineKeyCreatesOnceAndKeeps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "index-trust.key")
	k1, created, err := LoadMachineKey(path)
	if err != nil || !created || len(k1) != MachineKeyBytes {
		t.Fatalf("first load: %d bytes, created %v, %v", len(k1), created, err)
	}
	if runtime.GOOS != "windows" {
		fi, _ := os.Stat(path)
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("key mode %v; want 0600", fi.Mode().Perm())
		}
		di, _ := os.Stat(filepath.Dir(path))
		if di.Mode().Perm() != 0o700 {
			t.Errorf("key directory mode %v; want 0700", di.Mode().Perm())
		}
	}
	k2, created, err := LoadMachineKey(path)
	if err != nil || created || !bytes.Equal(k1, k2) {
		t.Fatalf("second load: created %v, same %v, %v", created, bytes.Equal(k1, k2), err)
	}
}

// TestLoadMachineKeyRace: processes starting together agree on one key.
func TestLoadMachineKeyRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index-trust.key")
	keys := make([][]byte, 16)
	var wg sync.WaitGroup
	for i := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k, _, err := LoadMachineKey(path)
			if err != nil {
				t.Error(err)
			}
			keys[i] = k
		}()
	}
	wg.Wait()
	for _, k := range keys[1:] {
		if !bytes.Equal(k, keys[0]) {
			t.Fatal("two callers got different keys")
		}
	}
}

func TestLoadMachineKeyRefusesWhatItDidNotMake(t *testing.T) {
	dir := t.TempDir()
	short := filepath.Join(dir, "short")
	if err := os.WriteFile(short, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadMachineKey(short); err == nil {
		t.Error("a 1-byte key file was accepted")
	}
	if runtime.GOOS == "windows" {
		return
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, bytes.Repeat([]byte{1}, MachineKeyBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadMachineKey(link); err == nil {
		t.Error("a key reached through a symbolic link was accepted")
	}
}
