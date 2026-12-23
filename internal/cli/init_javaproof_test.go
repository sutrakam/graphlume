package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitNamesJavaProofCommand(t *testing.T) {
	parallelTest(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "build.gradle"), []byte("plugins { id 'java' }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	if !writeJavaProofNote(&sb, t.Context(), dir) {
		t.Fatalf("no note for a Gradle project")
	}
	got := sb.String()
	for _, want := range []string{"--allow-repo-build", "Docker"} {
		if !strings.Contains(got, want) {
			t.Errorf("note lacks %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "stay graded") {
		t.Errorf("a Gradle project was told its Kotlin stays graded:\n%s", got)
	}

	maven := t.TempDir()
	if err := os.WriteFile(filepath.Join(maven, "pom.xml"), []byte("<project/>\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sb.Reset()
	if !writeJavaProofNote(&sb, t.Context(), maven) {
		t.Fatalf("no note for a Maven project")
	}
	if !strings.Contains(sb.String(), "under Maven they stay graded") {
		t.Errorf("the Maven note lacks the Kotlin sentence:\n%s", sb.String())
	}

	empty := t.TempDir()
	sb.Reset()
	if writeJavaProofNote(&sb, t.Context(), empty) || sb.Len() != 0 {
		t.Errorf("a repository without Java got a note: %q", sb.String())
	}
}
