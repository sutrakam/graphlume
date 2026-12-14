package parse

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"testing"
)

// retryCorpusEnv names directories of real source, joined by the OS list
// separator (":" on Unix), to count second-route parses over.
const retryCorpusEnv = "GRAPHLUME_RETRY_CORPUS"

// TestMeasureAlternateRetries parses every file under GRAPHLUME_RETRY_CORPUS,
// and this repository's C fixtures, whose grammar has a second recovery
// route, and logs per grammar how many files were read, how many needed the
// second route, and how many kept its tree. It asserts nothing: it is the
// measurement the deletion decision rests on (STATUS.md, F16a).
func TestMeasureAlternateRetries(t *testing.T) {
	dirs := filepath.SplitList(os.Getenv(retryCorpusEnv))
	if len(dirs) == 0 {
		t.Skipf("set %s to directories of real source (redis, sqlite, curl, ...) to count second-route parses", retryCorpusEnv)
	}
	if os.Getenv(cRecoveryEnv) != "" {
		t.Skipf("%s is set, which overrides the route under test", cRecoveryEnv)
	}
	dirs = append(dirs,
		filepath.Join("..", "..", "fixtures", "langs", "c"),
		filepath.Join("..", "..", "fixtures", "receivers", "c"),
		filepath.Join("..", "..", "fixtures", "receivers", "mixed"))

	var mu sync.Mutex
	files, attempts, kept := map[string]int{}, map[string]int{}, map[string]int{}
	hook := func(grammar string, k bool) {
		mu.Lock()
		defer mu.Unlock()
		attempts[grammar]++
		if k {
			kept[grammar]++
		}
	}
	altRetryHook.Store(&hook)
	t.Cleanup(func() { altRetryHook.Store(nil) })

	reg := NewRegistry()
	ctx := context.Background()
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			gp, ok := reg.ForFile(path).(*genericParser)
			if !ok || gp.alternate() == nil {
				return nil // no second route for this grammar
			}
			src, err := os.ReadFile(path) // #nosec G304 -- the operator names the corpus
			if err != nil {
				return err
			}
			files[gp.entry.Name]++
			if _, err := gp.Parse(ctx, path, src); err != nil {
				t.Errorf("%s: %v", path, err)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	grammars := make([]string, 0, len(files))
	for g := range files {
		grammars = append(grammars, g)
	}
	sort.Strings(grammars)
	totalA, totalK := 0, 0
	for _, g := range grammars {
		t.Logf("RETRY %-12s files=%d second-route=%d kept=%d", g, files[g], attempts[g], kept[g])
		totalA += attempts[g]
		totalK += kept[g]
	}
	t.Logf("RETRY TOTAL second-route=%d kept=%d over %v", totalA, totalK, dirs)
}

// TestListGrammarsWithASecondRoute logs every grammar the alternate route
// can serve, so the corpora cover each of them, not only C.
func TestListGrammarsWithASecondRoute(t *testing.T) {
	if os.Getenv(retryCorpusEnv) == "" {
		t.Skipf("set %s to run the retry measurement", retryCorpusEnv)
	}
	reg := NewRegistry()
	var with []string
	for _, lang := range PureGoBackend().Languages() {
		gp, ok := reg.ForLanguage(lang).(*genericParser)
		if ok && gp.lang != nil && gp.lang.CRecoveryCostCompetitionCapable && gp.lang.CRecoveryCostCompetitionEnabledByDefault {
			with = append(with, lang)
		}
	}
	t.Logf("SECOND-ROUTE GRAMMARS %v", with)
}
