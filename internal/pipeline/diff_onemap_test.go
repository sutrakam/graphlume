package pipeline

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/acquire/fs"
	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/extractver"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// diffAgainstMaps is diffAgainst as it was before its per-file facts were
// folded into one map: five maps keyed by path plus a seen set. The oracle
// the folded form must agree with, row for row.
func diffAgainstMaps(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker, verifiedUnix int64) ([]FileChange, error) {
	indexed, err := reg.Files(ctx, runID)
	if err != nil {
		return nil, err
	}
	prior := make(map[string]string, len(indexed))
	var trust *fs.Trust
	if verifiedUnix > 0 {
		trust = &fs.Trust{Files: make(map[string]fs.Known, len(indexed)), VerifiedUnix: verifiedUnix}
	}
	stat := make(map[string]registry.FileStat, len(indexed))
	unhashed := map[string]skipRecord{}
	detected := make(map[string][2]string, len(indexed))
	for _, f := range indexed {
		detected[f.Path] = [2]string{f.Language, f.DetectedBy}
		if f.ContentHash == "" {
			unhashed[f.Path] = skipRecord{reason: f.ParseError, size: f.SizeBytes}
		}
		if f.Language != "" && f.ExtractorVersion != extractver.Of(f.Language) || model.ParseErrorDependsOnRun(f.ParseError) {
			prior[f.Path] = ""
			continue
		}
		prior[f.Path] = f.ContentHash
		stat[f.Path] = registry.FileStat{Path: f.Path, SizeBytes: f.SizeBytes, ModTimeUnix: f.ModTimeUnix}
		if trust != nil {
			known := fs.Known{SizeBytes: f.SizeBytes, ModTimeUnix: f.ModTimeUnix, ContentHash: f.ContentHash,
				Language: f.Language, DetectedBy: f.DetectedBy}
			if f.ContentHash == "" {
				known.SkipReason = f.ParseError
			}
			trust.Files[f.Path] = known
		}
	}
	current, err := walker.WalkTrusting(ctx, trust)
	if err != nil {
		return nil, err
	}
	var changes []FileChange
	seen := make(map[string]struct{}, len(current))
	for _, d := range current {
		seen[d.Path] = struct{}{}
		oldHash, existed := prior[d.Path]
		switch {
		case !existed:
			changes = append(changes, FileChange{Path: d.Path, Kind: ChangeAdded, SkipReason: skipReason(d)})
		case oldHash != d.ContentHash, oldHash == "" && d.Skipped && unhashed[d.Path] != recordOfSkip(d, walker.MaxFileSize()),
			placedElsewhere(detected[d.Path], d):
			changes = append(changes, FileChange{Path: d.Path, Kind: ChangeModified, SkipReason: skipReason(d)})
		default:
			ch := FileChange{Path: d.Path, Kind: ChangeSame}
			if was, ok := stat[d.Path]; ok && !d.Unread && (!d.Skipped || d.SkipReason == fs.SkipBinary) &&
				(was.SizeBytes != d.SizeBytes || was.ModTimeUnix != d.ModTimeUnix) {
				ch.Touched, ch.SizeBytes, ch.ModTimeUnix = true, d.SizeBytes, d.ModTimeUnix
			}
			changes = append(changes, ch)
		}
	}
	for path := range prior {
		if _, still := seen[path]; !still {
			changes = append(changes, FileChange{Path: path, Kind: ChangeDeleted})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes, nil
}

// TestDiffOneMapMatchesFiveMaps: with every kind of change on disk at once —
// added, modified, deleted, unchanged, unchanged but touched (new mtime), a
// skipped file (too large) whose size changed, a binary file, and a header
// whose language its neighbours decide — diffAgainst returns exactly the
// rows the five-map form did, trusting the walk and rehashing.
func TestDiffOneMapMatchesFiveMaps(t *testing.T) {
	big := strings.Repeat("x", 1500)
	h := newHarnessWithConfig(t, map[string]string{
		"a/same.go":      "package a\n\nfunc Same() {}\n",
		"a/touched.go":   "package a\n\nfunc Touched() {}\n",
		"a/changed.go":   "package a\n\nfunc Changed() {}\n",
		"a/gone.go":      "package a\n\nfunc Gone() {}\n",
		"b/big.txt":      big,
		"b/data.bin":     "\x00\x01\x02binary",
		"c/api.h":        "int api(void);\n",
		"c/api.c":        "#include \"api.h\"\nint api(void) { return 0; }\n",
		"d/script.py":    "def run():\n    pass\n",
		"d/unchanged.md": "# title\n",
	}, func(c *config.Config) { c.MaxFileBytes = 1 << 10 })

	h.write("a/changed.go", "package a\n\nfunc Changed() { _ = 1 }\n")
	h.remove("a/gone.go")
	h.write("a/added.go", "package a\n\nfunc Added() {}\n")
	h.write("b/big.txt", big+big)
	h.remove("c/api.c")
	h.write("c/api.cc", "#include \"api.h\"\nclass Api {};\n")
	later := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(filepath.Join(h.root, "a", "touched.go"), later, later); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	run, err := h.reg.Run(ctx, h.runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, verified := range []int64{0, run.StartedUnix} {
		want, err := diffAgainstMaps(ctx, h.reg, h.runID, h.walker, verified)
		if err != nil {
			t.Fatal(err)
		}
		got, err := diffAgainst(ctx, h.reg, h.runID, h.walker, harnessBuild, harnessBuild, verified)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("verified=%d:\n got %+v\nwant %+v", verified, got, want)
		}
		kinds := map[ChangeKind]int{}
		for _, c := range want {
			kinds[c.Kind]++
		}
		if kinds[ChangeAdded] == 0 || kinds[ChangeModified] == 0 || kinds[ChangeDeleted] == 0 || kinds[ChangeSame] == 0 {
			t.Errorf("verified=%d: the fixture does not produce every kind of change: %v", verified, kinds)
		}
	}
}
