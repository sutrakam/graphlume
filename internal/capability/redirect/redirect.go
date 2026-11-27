// Package redirect turns a lookup that lands on a generated file into a
// pointer at the file a person edits: the .proto behind a .pb.go, the query
// file behind sqlc's output, the interface behind a mock.
//
// # Where the facts come from
//
// Indexing records each generated file's header (migration 0003): the
// generator, the marker line, and every "source:" path the header names,
// exactly as written. Which indexed file a source names is settled here, at
// lookup time, so a source added after its generated file is found without
// re-indexing the generated one.
//
// # How a source is tied to a file
//
// A generator writes the source relative to its own include path, which the
// header does not say. In order:
//
//  1. the path as written, if the index holds that file;
//  2. the path relative to the generated file's directory (mockgen writes
//     "Source: service.go" beside the mock);
//  3. the indexed files whose trailing path components are the whole source
//     path ("user/v1/user.proto" in proto/user/v1/user.proto, where protoc
//     ran with -I proto).
//
// One match is the source. Several are ambiguous: the redirect lists them
// and picks none. None leaves the source unresolved, kept as written: a
// source outside the repository, or excluded from the index, is still the
// file to edit, and the index not holding it is not proof it is absent.
//
// # Confidence
//
// The header is the generator's own statement, but a path match is not a
// compiler's proof, so nothing here is exact. The path as written, the path
// beside the generated file, or a unique indexed file ending with every
// component of a source that names a directory is high. A unique match on a
// bare file name ("user.proto") is medium: the header said less.
package redirect

import (
	"context"
	"path"
	"sort"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Registry is the read surface redirects need. Nothing here writes.
type Registry interface {
	GeneratedFromFor(ctx context.Context, runID int64, paths []string) (map[string][]registry.GeneratedFrom, error)
	IndexedPaths(ctx context.Context, runID int64, paths []string) (map[string]bool, error)
	FilesEndingWith(ctx context.Context, runID int64, suffix string, limit int) ([]string, int, error)
}

var _ Registry = (*registry.Registry)(nil)

// Status says what became of the source a header names.
type Status string

const (
	// StatusResolved is a source tied to one indexed file: To.
	StatusResolved Status = "resolved"
	// StatusAmbiguous is a source several indexed files match equally well.
	// Candidates lists them; none is chosen.
	StatusAmbiguous Status = "ambiguous"
	// StatusUnresolved is a source no indexed file matches. It may be outside
	// the repository or excluded from the index.
	StatusUnresolved Status = "unresolved"
	// StatusUnnamed is a generated file whose header names no source.
	StatusUnnamed Status = "unnamed"
)

// Match says how a resolved source was tied to its file.
type Match string

const (
	// MatchAsWritten: the source path is an indexed path as it stands.
	MatchAsWritten Match = "as_written"
	// MatchBesideGenerated: the source path, read from the generated file's
	// directory, is an indexed path.
	MatchBesideGenerated Match = "beside_generated"
	// MatchSuffix: exactly one indexed path ends with the whole source path.
	MatchSuffix Match = "path_suffix"
)

// maxCandidates bounds the candidates an ambiguous redirect lists.
const maxCandidates = 5

// Redirect is one source of one generated file.
type Redirect struct {
	// From is the generated file the lookup landed on.
	From string `json:"from"`
	// Generator is the tool the marker names; empty when it names none.
	Generator string `json:"generator,omitempty"`
	// MarkerLine is the line of the generated-code marker in From.
	MarkerLine int `json:"marker_line"`

	// Source is the path the header names, as written, and SourceLine the
	// line it is on. Both empty for StatusUnnamed. Repository content:
	// untrusted.
	Source     string `json:"source,omitempty"`
	SourceLine int    `json:"source_line,omitempty"`

	Status Status `json:"status"`
	Match  Match  `json:"match,omitempty"`

	// To is the indexed file a resolved source names.
	To string `json:"to,omitempty"`
	// Candidates are the indexed files an ambiguous source matched, sorted,
	// at most maxCandidates of CandidateCount.
	Candidates     []string `json:"candidates,omitempty"`
	CandidateCount int      `json:"candidate_count,omitempty"`

	// Confidence grades the tie from source to To. Set for resolved
	// redirects only; never exact.
	Confidence model.Confidence `json:"confidence,omitempty"`
}

// For returns the redirects of every generated file among paths, ordered by
// generated file then by the header's order. A hand-written file, or a path
// the index does not hold, contributes nothing.
func For(ctx context.Context, reg Registry, runID int64, paths []string) ([]Redirect, error) {
	rows, err := reg.GeneratedFromFor(ctx, runID, paths)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	from := make([]string, 0, len(rows))
	for p := range rows {
		from = append(from, p)
	}
	sort.Strings(from)

	// Steps 1 and 2 for every source at once: one read for all the exact
	// paths the redirects could name.
	var direct []string
	for _, p := range from {
		for _, g := range rows[p] {
			if g.SourcePath == "" {
				continue
			}
			if as, ok := asWritten(g.SourcePath); ok {
				direct = append(direct, as)
			}
			if beside, ok := besideGenerated(p, g.SourcePath); ok {
				direct = append(direct, beside)
			}
		}
	}
	indexed, err := reg.IndexedPaths(ctx, runID, direct)
	if err != nil {
		return nil, err
	}

	var out []Redirect
	for _, p := range from {
		for _, g := range rows[p] {
			r := Redirect{From: p, Generator: g.Generator, MarkerLine: g.MarkerLine,
				Source: g.SourcePath, SourceLine: g.SourceLine}
			if g.SourcePath == "" {
				r.Status = StatusUnnamed
				out = append(out, r)
				continue
			}
			if err := resolve(ctx, reg, runID, &r, indexed); err != nil {
				return nil, err
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func resolve(ctx context.Context, reg Registry, runID int64, r *Redirect, indexed map[string]bool) error {
	if as, ok := asWritten(r.Source); ok && indexed[as] {
		r.Status, r.Match, r.To, r.Confidence = StatusResolved, MatchAsWritten, as, model.ConfidenceHigh
		return nil
	}
	if beside, ok := besideGenerated(r.From, r.Source); ok && indexed[beside] {
		r.Status, r.Match, r.To, r.Confidence = StatusResolved, MatchBesideGenerated, beside, model.ConfidenceHigh
		return nil
	}
	suffix, ok := asWritten(r.Source)
	if !ok {
		// An absolute path or one climbing out of the include path: the
		// trailing components are all that can be compared.
		suffix = trailing(r.Source)
	}
	if suffix == "" {
		r.Status = StatusUnresolved
		return nil
	}
	cands, total, err := reg.FilesEndingWith(ctx, runID, suffix, maxCandidates)
	if err != nil {
		return err
	}
	switch total {
	case 0:
		r.Status = StatusUnresolved
	case 1:
		conf := model.ConfidenceHigh
		if !strings.Contains(suffix, "/") {
			conf = model.ConfidenceMedium
		}
		r.Status, r.Match, r.To, r.Confidence = StatusResolved, MatchSuffix, cands[0], conf
	default:
		r.Status, r.Candidates, r.CandidateCount = StatusAmbiguous, cands, total
	}
	return nil
}

// asWritten is a source path as a repository-relative path, when it is one:
// forward slashes, clean, not absolute and not climbing out of the root.
func asWritten(src string) (string, bool) {
	p := strings.ReplaceAll(src, `\`, "/")
	if p == "" || strings.HasPrefix(p, "/") || hasDrive(p) {
		return "", false
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

// besideGenerated is the source path read relative to the generated file's
// directory, when that stays inside the repository.
func besideGenerated(generatedPath, src string) (string, bool) {
	p := strings.ReplaceAll(src, `\`, "/")
	if p == "" || strings.HasPrefix(p, "/") || hasDrive(p) {
		return "", false
	}
	joined := path.Join(path.Dir(generatedPath), p)
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") {
		return "", false
	}
	return joined, true
}

// trailing is the part of a path after its last "..", or after its root:
// what can still be compared against indexed paths.
func trailing(src string) string {
	p := strings.ReplaceAll(src, `\`, "/")
	if hasDrive(p) {
		p = p[2:]
	}
	var keep []string
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".":
		case "..":
			keep = keep[:0]
		default:
			keep = append(keep, seg)
		}
	}
	return strings.Join(keep, "/")
}

func hasDrive(p string) bool {
	return len(p) >= 2 && p[1] == ':' &&
		(('a' <= p[0] && p[0] <= 'z') || ('A' <= p[0] && p[0] <= 'Z'))
}
