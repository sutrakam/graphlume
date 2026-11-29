package indexer

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMaxJDKForGradle(t *testing.T) {
	for _, tc := range []struct{ major, minor, want int }{
		{8, 0, 19}, {8, 5, 21}, {8, 14, 24}, {9, 1, 25}, {7, 3, 17}, {4, 10, 0},
	} {
		if got := maxJDKForGradle(tc.major, tc.minor); got != tc.want {
			t.Errorf("Gradle %d.%d: %d, want %d", tc.major, tc.minor, got, tc.want)
		}
	}
}

// Gradle 8.0 on JDK 25 runs on the newest installed JDK it supports (19),
// and a JDK it already supports is left alone.
func TestGradleJDKHomePicksTheNewestSupported(t *testing.T) {
	root := t.TempDir()
	jdk := func(name, version string) string {
		home := filepath.Join(root, name)
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, "release"), []byte("JAVA_VERSION=\""+version+"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return home
	}
	j8, j17, j19, j21, j25 := jdk("8", "1.8.0_202"), jdk("17", "17.0.12"), jdk("19", "19.0.2"), jdk("21", "21.0.5"), jdk("25", "25.0.2")
	proj := filepath.Join(root, "proj", "gradle", "wrapper")
	if err := os.MkdirAll(proj, 0o700); err != nil {
		t.Fatal(err)
	}
	props := "distributionUrl=https\\://services.gradle.org/distributions/gradle-8.0.2-bin.zip\n"
	if err := os.WriteFile(filepath.Join(proj, "gradle-wrapper.properties"), []byte(props), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "proj")
	homes := []string{j8, j17, j19, j21, j25}
	if got, gradle, max := gradleJDKHome(dir, j25, homes); got != j19 || gradle != "8.0" || max != 19 {
		t.Errorf("on JDK 25: %q %q %d", got, gradle, max)
	}
	if got, _, _ := gradleJDKHome(dir, j17, homes); got != "" {
		t.Errorf("JDK 17 suits Gradle 8.0, but %q was chosen", got)
	}
	if jdkMajor(j8) != 8 {
		t.Errorf("1.8 read as %d", jdkMajor(j8))
	}
}

// The Ruby pin has a URL exactly when it has a digest, and on Apple Silicon
// it has one even for an amd64 build, which runs under Rosetta.
func TestRubyPinFollowsTheHostCPU(t *testing.T) {
	if (rubyReleaseURL() == "") != (rubyReleaseSHA256() == "") {
		t.Fatalf("url %q and digest %q disagree", rubyReleaseURL(), rubyReleaseSHA256())
	}
	if hostArch() == "arm64" && runtime.GOOS == "darwin" && rubyReleaseURL() == "" {
		t.Error("Apple Silicon has a scip-ruby release but none was chosen")
	}
}
