package indexer

import "testing"

func TestPlatformProofNote(t *testing.T) {
	for platform, want := range map[string]string{
		"darwin/arm64":     "",
		"linux/amd64":      "",
		"linux/arm64":      "no C++/Ruby proof on linux/arm64",
		"windows/amd64":    "no C++/Ruby proof on windows/amd64",
		"linux-musl/amd64": "no C++/Ruby proof on linux-musl/amd64",
	} {
		if got := PlatformProofNote(platform); got != want {
			t.Errorf("PlatformProofNote(%q) = %q, want %q", platform, got, want)
		}
	}
}
