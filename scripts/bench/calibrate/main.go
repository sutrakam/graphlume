// Command calibrate measures each resolution rule's precision against
// compiler truth and writes the release's tier table.
//
//	calibrate adjudicate -repo NAME -heuristic H.db -truth C.db -out evidence/NAME.json
//	calibrate table -evidence DIR -corpus corpus.json -out internal/calibration/table_gen.go -changelog FILE -date YYYY-MM-DD
//
// H.db is the clone resolved with --accuracy fast --no-scip (the resolver's
// claims, no compiler upgrade). C.db is a second clone of the same commit
// resolved with --accuracy exact (the compiler's facts). run.sh produces both.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/calibration"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// Corpus is corpus.json.
type Corpus struct {
	// Oracle lists the languages a compiler indexer adjudicates; every other
	// language's cells are capped at medium and marked uncalibrated.
	Oracle []string     `json:"oracle"`
	Repos  []CorpusRepo `json:"repos"`
}

// CorpusRepo is one public repository pinned to a commit.
type CorpusRepo struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	SHA      string `json:"sha"`
	Language string `json:"language"`
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "calibrate:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: calibrate adjudicate|table [flags]")
	}
	switch args[0] {
	case "adjudicate":
		return adjudicateCmd(args[1:], stdout)
	case "table":
		return tableCmd(args[1:], stdout)
	}
	return fmt.Errorf("unknown subcommand %q", args[0])
}

func adjudicateCmd(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("adjudicate", flag.ContinueOnError)
	repo := fs.String("repo", "", "repository name, as in corpus.json")
	hPath := fs.String("heuristic", "", "index.db of the clone resolved with --accuracy fast --no-scip")
	cPath := fs.String("truth", "", "index.db of the clone resolved with --accuracy exact")
	out := fs.String("out", "", "evidence file to write")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *repo == "" || *hPath == "" || *cPath == "" || *out == "" {
		return errors.New("adjudicate needs -repo, -heuristic, -truth and -out")
	}
	ctx := context.Background()
	edges, err := withRun(ctx, *hPath, func(reg *registry.Registry, id int64) (any, error) { return reg.HeuristicCallEdges(ctx, id) })
	if err != nil {
		return err
	}
	truth, err := withRun(ctx, *cPath, func(reg *registry.Registry, id int64) (any, error) { return reg.TruthCallSites(ctx, id) })
	if err != nil {
		return err
	}
	ev := RepoEvidence{Repo: *repo, Edges: edges.([]registry.HeuristicEdge)}
	ev.Verdicts = Adjudicate(ev.Edges, truth.([]registry.TruthCallSite))
	var c, w int
	for _, v := range ev.Verdicts {
		switch v {
		case Correct:
			c++
		case Wrong:
			w++
		}
	}
	fmt.Fprintf(stdout, "%s: %d heuristic edges, %d correct, %d wrong, %d unadjudicable\n", *repo, len(ev.Edges), c, w, len(ev.Edges)-c-w)
	return writeJSON(*out, ev)
}

func withRun(ctx context.Context, path string, f func(*registry.Registry, int64) (any, error)) (any, error) {
	db, err := store.Open(ctx, store.Options{Path: path, ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	reg := registry.New(db)
	r, err := reg.CurrentRun(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s has no committed run: %w", path, err)
	}
	return f(reg, r.ID)
}

func tableCmd(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("table", flag.ContinueOnError)
	dir := fs.String("evidence", "", "directory of evidence files from adjudicate")
	corpusPath := fs.String("corpus", "", "corpus.json")
	out := fs.String("out", "", "table_gen.go to write")
	changelog := fs.String("changelog", "", "file to write the CHANGELOG entry to")
	date := fs.String("date", "", "date of the run, YYYY-MM-DD")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *corpusPath == "" || *out == "" || *changelog == "" || *date == "" {
		return errors.New("table needs -evidence, -corpus, -out, -changelog and -date")
	}
	raw, err := os.ReadFile(*corpusPath)
	if err != nil {
		return err
	}
	var corpus Corpus
	if err := json.Unmarshal(raw, &corpus); err != nil {
		return fmt.Errorf("%s: %w", *corpusPath, err)
	}
	oracle := map[string]bool{}
	for _, l := range corpus.Oracle {
		oracle[l] = true
	}
	files, err := filepath.Glob(filepath.Join(*dir, "*.json"))
	if err != nil {
		return err
	}
	sort.Strings(files)
	var evidence []RepoEvidence
	for _, f := range files {
		b, err := os.ReadFile(filepath.Clean(f))
		if err != nil {
			return err
		}
		var ev RepoEvidence
		if err := json.Unmarshal(b, &ev); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
		if len(ev.Edges) != len(ev.Verdicts) {
			return fmt.Errorf("%s: %d edges but %d verdicts", f, len(ev.Edges), len(ev.Verdicts))
		}
		// edges.detail carries the rule plus qualifiers (type and symbol names);
		// a cell is a rule, so key on the rule's stable name.
		for i := range ev.Edges {
			ev.Edges[i].Reason = infer.ReasonKey(ev.Edges[i].Reason)
		}
		evidence = append(evidence, ev)
	}
	if len(evidence) == 0 {
		return fmt.Errorf("no evidence in %s", *dir)
	}
	hash := CorpusHash(raw)
	rows := calibration.Build(Cells(evidence, oracle), calibration.Table(), calibration.DefaultPolicy())
	src, err := calibration.Generate(rows, hash, *date)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Clean(*out), src, 0o600); err != nil { //nolint:gosec // G703: -out is an operator-supplied flag of a developer tool that regenerates a committed source file
		return err
	}
	entry := calibration.RenderChangelog(calibration.Diff(calibration.Table(), rows), hash)
	if err := os.WriteFile(*changelog, []byte(entry), 0o600); err != nil { //nolint:gosec // G703: -changelog is an operator-supplied flag of a developer tool that appends to a committed file
		return err
	}
	byStatus := map[string]int{}
	for _, r := range rows {
		byStatus[r.Status]++
	}
	fmt.Fprintf(stdout, "corpus %s: %d cells (%d calibrated, %d held, %d uncalibrated), %d tier changes\n",
		hash, len(rows), byStatus[calibration.Calibrated], byStatus[calibration.Held], byStatus[calibration.Uncalibrated],
		strings.Count(entry, "\n  - "))
	return nil
}

// CorpusHash is the first 12 hex digits of the corpus file's SHA-256: the
// table names the exact corpus it was measured on.
func CorpusHash(corpus []byte) string {
	s := sha256.Sum256(corpus)
	return hex.EncodeToString(s[:])[:12]
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}
