package binname

import (
	"runtime"
	"testing"
)

func TestIsOurs(t *testing.T) {
	cases := map[string]bool{
		"graphlume":     true,
		"gl":            true,
		"gl.exe":        true,
		"graphlume.exe": true,
		"git":           false,
		"glow":          false,
		"gl2":           false,
		"":              false,
		"GL":            runtime.GOOS == "windows",
		"GraphLume":     runtime.GOOS == "windows",
	}
	for in, want := range cases {
		if got := IsOurs(in); got != want {
			t.Errorf("IsOurs(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestInvoked(t *testing.T) {
	cases := map[string]string{
		"/opt/homebrew/bin/gl": Short,
		"./gl":                 Short,
		"gl":                   Short,
		"/usr/bin/graphlume":   Canonical,
		"/usr/bin/glow":        Canonical,
		"":                     Canonical,
	}
	if runtime.GOOS == "windows" {
		cases[`C:\x\gl.exe`] = Short
		cases[`C:\x\GL.EXE`] = Short
	}
	for in, want := range cases {
		if got := Invoked(in); got != want {
			t.Errorf("Invoked(%q) = %q, want %q", in, got, want)
		}
	}
}
