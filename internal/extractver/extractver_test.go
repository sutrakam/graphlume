package extractver

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// TestBuildIdentityIsTheGolden: the identity a build reports is the golden
// the guard test keeps current, plus the probe salt of a probe build.
func TestBuildIdentityIsTheGolden(t *testing.T) {
	want, err := os.ReadFile("sources.golden")
	if err != nil {
		t.Fatal(err)
	}
	if got := BuildIdentity(); got != string(want)+probeSalt {
		t.Errorf("BuildIdentity() = %q, want the golden %q", got, want)
	}
	if !strings.Contains(BuildIdentity(), Describe()) {
		t.Error("BuildIdentity() does not carry the per-language versions")
	}
}

func TestOfIsSharedPlusLanguage(t *testing.T) {
	if got := Of("go"); !strings.HasPrefix(got, Shared+".") {
		t.Errorf("Of(go) = %q, want it to start with %q", got, Shared+".")
	}
	if Of("go") == Of("python") && perLanguage["go"] != perLanguage["python"] {
		t.Error("two languages with different versions share one")
	}
	if got := Of("no-such-language"); got != Shared+".0" {
		t.Errorf("Of(unknown) = %q, want %q", got, Shared+".0")
	}
}

// extractorDirs are the packages whose code decides what a file's rows are.
var extractorDirs = []string{
	"internal/parse", "internal/analyze", "internal/security", "internal/langdetect",
}

func repoRoot(t *testing.T) string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// sourcesHash hashes every non-test .go file under the extractor packages,
// and the go.mod line that pins the grammars.
func sourcesHash(t *testing.T) string {
	root := repoRoot(t)
	var files []string
	for _, d := range extractorDirs {
		err := filepath.WalkDir(filepath.Join(root, d), func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" {
				return filepath.SkipDir
			}
			if !e.IsDir() && strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				files = append(files, p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(files)
	h := sha256.New()
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		rel, _ := filepath.Rel(root, f)
		h.Write([]byte(filepath.ToSlash(rel) + "\x00"))
		h.Write(b)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(mod), "\n") {
		if strings.Contains(line, "gotreesitter") {
			h.Write([]byte(strings.TrimSpace(line)))
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestVersionsMoveWithTheExtractors fails when extractor source changed and
// the golden was not updated. Updating it is a decision: if the change can
// alter any file's rows, bump Shared or that language's perLanguage entry in
// the same commit. Then regenerate the golden with
// GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/.
func TestVersionsMoveWithTheExtractors(t *testing.T) {
	got := sourcesHash(t) + "\n" + Describe() + "\n"
	// The golden sits beside the package, not in testdata: it is also what
	// the build embeds as its extractor identity (identity.go).
	golden := "sources.golden"
	if os.Getenv("GRAPHLUME_UPDATE_EXTRACTVER") == "1" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (generate it: GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/)", err)
	}
	if string(want) != got {
		t.Fatalf("extractor sources or versions changed.\n"+
			"If the change can alter what any file extracts, bump extractver.Shared or the language's entry.\n"+
			"Then: GRAPHLUME_UPDATE_EXTRACTVER=1 go test ./internal/extractver/\nwant:\n%s\ngot:\n%s", want, got)
	}
}

// A file of no language is versioned by its format when it is read by one (a
// gettext catalogue), and by the build's rules for naming files otherwise: one
// an earlier build could not name is read again once.
func TestForFileVersionsCataloguesByFormat(t *testing.T) {
	if ForFile("", "locale/de/messages.PO") != Of("gettext") || ForFile("", "po/app.pot") != Of("gettext") {
		t.Errorf("a catalogue is not versioned by its format")
	}
	if ForFile("go", "a.go") != Of("go") || ForFile("", "notes.txt") != Of("") || ForFile("", "dir.po/notes") != Of("") {
		t.Errorf("ForFile moved a version it does not own")
	}
	if !Stale(Of(""), "", "po/de.po") || Stale(Of("gettext"), "", "po/de.po") {
		t.Errorf("a catalogue's staleness is not decided by its format's version")
	}
	if !Stale("15.0", "", "notes.txt") || Stale(Of(""), "", "notes.txt") || !Stale("0.0", "go", "a.go") {
		t.Errorf("Stale is not decided by the version recorded with a file")
	}
}
