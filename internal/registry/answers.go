package registry

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/sutrakam/graphlume/internal/store"
	"github.com/sutrakam/graphlume/pkg/model"
)

// This file holds the reads an ANSWER needs beyond the rows it lists: which
// definition a name means, and how much of the evidence about that definition
// the index actually holds.
//
// They exist because the answer layer was publishing verdicts it had no input
// for. "0 callers, risk low" was printed for a method with 792 references
// spelled like it, every one of them recorded as ambiguous, because nothing
// read those 792 rows back. Each query here is one indexed read of rows the
// index already stores.

// SymbolCandidate is one definition a name could mean, with everything the
// index holds that tells it apart from the others.
//
// It is wider than SymbolHit on purpose. Overloads share one qualified name
// (`<file>:<name>`), so the qualified name cannot select between them; the
// line, the parameter count and the enclosing type can.
type SymbolCandidate struct {
	SymbolHit

	// Language is the defining file's language as the index recorded it.
	Language string

	// ParamCount is the number of declared parameters, or model.ArityUnknown.
	ParamCount model.Arity

	// Owner is the innermost type whose body encloses the definition, when the
	// index recorded one. Empty for a top-level definition and for a language
	// that declares methods outside the type (a Go receiver is not lexically
	// enclosing), which is why it is a hint and never the only discriminator.
	Owner     string
	OwnerKind string
}

// codeKinds are the definition kinds that are code: something that can call
// or be called, extend or be extended.
const codeKinds = `'function','method','class','interface','type_alias'`

// ownerKinds are the definition kinds that can own a member.
const ownerKinds = `'class','interface','type_alias'`

// symbolCandidateSelect is the shared projection, so the by-name and by-fqn
// reads cannot drift into returning differently shaped rows.
const symbolCandidateSelect = `
	SELECT s.id, s.name, s.fqn, s.kind, f.path, s.start_line, s.end_line,
	       s.confidence, s.source, s.exported, f.language, s.param_count,
	       COALESCE((SELECT o.name FROM symbols o
	                  WHERE o.file_id = s.file_id AND o.id <> s.id
	                    AND o.kind IN (` + ownerKinds + `)
	                    AND o.start_line <= s.start_line AND o.end_line >= s.end_line
	                    AND (o.start_line < s.start_line OR o.end_line > s.end_line)
	                  ORDER BY (o.end_line - o.start_line), o.id LIMIT 1), ''),
	       COALESCE((SELECT o.kind FROM symbols o
	                  WHERE o.file_id = s.file_id AND o.id <> s.id
	                    AND o.kind IN (` + ownerKinds + `)
	                    AND o.start_line <= s.start_line AND o.end_line >= s.end_line
	                    AND (o.start_line < s.start_line OR o.end_line > s.end_line)
	                  ORDER BY (o.end_line - o.start_line), o.id LIMIT 1), '')
	  FROM symbols s
	  JOIN files f ON f.id = s.file_id`

// SymbolCandidates returns the definitions named exactly name, and how many
// exist in total.
//
// The total is separate from the rows because the rows are capped: a caller
// that reports "matches 14 definitions" from len(rows) reports the cap, not
// the count, the moment a name is common.
//
// Ordered by path, line and id. Deliberately NOT exported-first, which is how
// FindSymbolsByName orders: the exported flag follows a capitalised first
// letter in every language (see capability.ExportedKnown), so ordering by it
// ranks a Java class's public methods below its constants for a reason that
// has nothing to do with either.
func (r *Registry) SymbolCandidates(ctx context.Context, runID int64, name string, limit int) ([]SymbolCandidate, int, error) {
	return r.symbolCandidates(ctx, runID, "s.name", name, "", limit)
}

// SymbolCandidatesIn is SymbolCandidates narrowed to files whose path contains
// pathPart, and its total counts only those.
//
// The narrowing happens in SQL, before the LIMIT. A caller that fetched the
// first rows by name and then looked among them for a path was choosing among
// whichever definitions happened to sort first: with five rows fetched and
// fifteen definitions named New, a path naming the eleventh matched nothing
// and the first was answered for instead.
func (r *Registry) SymbolCandidatesIn(ctx context.Context, runID int64, name, pathPart string, limit int) ([]SymbolCandidate, int, error) {
	return r.symbolCandidates(ctx, runID, "s.name", name, pathPart, limit)
}

// SymbolCandidatesByFQN is SymbolCandidates keyed on the qualified name.
//
// It returns SEVERAL rows for one qualified name whenever overloads exist,
// which is the case this exists for: a caller that was told to "re-ask with a
// fully-qualified name" and did so must not be handed the first overload as if
// the name had been unique.
func (r *Registry) SymbolCandidatesByFQN(ctx context.Context, runID int64, fqn string, limit int) ([]SymbolCandidate, int, error) {
	return r.symbolCandidates(ctx, runID, "s.fqn", fqn, "", limit)
}

// FileSymbolCandidates is the top-level node of each file named name, by its
// whole path or its last segments (`generate-client.sh`,
// `scripts/generate-client.sh`): what a CI step, a Dockerfile command or a
// file's own top-level code is recorded against. A file has one only when an
// edge starts or ends at it.
func (r *Registry) FileSymbolCandidates(ctx context.Context, runID int64, name string, limit int) ([]SymbolCandidate, int, error) {
	name = strings.TrimPrefix(strings.TrimSpace(name), "./")
	if name == "" {
		return nil, 0, nil
	}
	where := `s.index_run_id = ? AND s.kind = 'file' AND (f.path = ? OR substr(f.path, -length(?) - 1) = '/' || ?)`
	return r.symbolCandidatesWhere(ctx, name, where, []any{runID, name, name, name}, limit)
}

func (r *Registry) symbolCandidates(ctx context.Context, runID int64, column, value, pathPart string, limit int) ([]SymbolCandidate, int, error) {
	where := `s.index_run_id = ? AND s.kind <> 'file' AND ` + column + ` = ?`
	args := []any{runID, value}
	if pathPart != "" {
		// instr, not LIKE: a path holds '_' and '%' as ordinary characters.
		where += ` AND instr(f.path, ?) > 0`
		args = append(args, pathPart)
	}
	return r.symbolCandidatesWhere(ctx, value, where, args, limit)
}

// symbolCandidatesWhere is the shared read: the rows matching where, their
// count, and the same projection whichever way they were selected, production
// definitions before tests, fakes and fixtures, then by path. value is what the
// caller asked for, for the error messages.
func (r *Registry) symbolCandidatesWhere(ctx context.Context, value, where string, args []any, limit int) ([]SymbolCandidate, int, error) {
	if limit <= 0 {
		limit = 50
	}

	var total int
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM symbols s JOIN files f ON f.id = s.file_id WHERE `+where,
		args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("registry: count definitions of %q: %w", value, err)
	}
	if total == 0 {
		return nil, 0, nil
	}

	rows, err := r.db.QueryContext(ctx, symbolCandidateSelect+`
		 WHERE `+where+`
		 ORDER BY `+nonProductionSQL("f.path", "s.fqn")+`, f.path, s.start_line, s.id
		 LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, 0, fmt.Errorf("registry: definitions of %q: %w", value, err)
	}
	defer rows.Close()

	out := make([]SymbolCandidate, 0, min(total, limit))
	for rows.Next() {
		var c SymbolCandidate
		var exported, params int
		if err := rows.Scan(&c.ID, &c.Name, &c.FQN, &c.Kind, &c.FilePath, &c.StartLine, &c.EndLine,
			&c.Confidence, &c.Source, &exported, &c.Language, &params, &c.Owner, &c.OwnerKind); err != nil {
			return nil, 0, fmt.Errorf("registry: definitions of %q: scan: %w", value, err)
		}
		c.Exported = exported == 1
		c.ParamCount = model.Arity(params)
		out = append(out, c)
	}
	return out, total, rows.Err()
}

// NameBinding is what resolution did with every reference spelled like one
// definition's name.
//
// The run-wide rate says how well the index resolved the repository. This says
// how well it resolved THE SYMBOL BEING ASKED ABOUT, which is the number an
// answer about that symbol rests on: a repository can bind 90% of its
// references and none of the ones naming this method.
type NameBinding struct {
	// Language is the language of the file that defines the symbol asked
	// about, as the index recorded it. It is read here because every caller
	// that asks how a name was bound next asks how that language was.
	Language string

	// References is every reference row spelled exactly like the name.
	References int64

	// BoundHere were bound to the definition asked about. BoundElsewhere were
	// bound to another definition of the same name.
	BoundHere      int64
	BoundElsewhere int64

	// Ambiguous matched several definitions and none was chosen. Unresolved
	// matched none. Pending have not been through resolution. Any of the three
	// may be a use of the definition asked about.
	Ambiguous  int64
	Unresolved int64
	Pending    int64

	// ProvenOther were left unbound by the resolver but a compiler has shown
	// each to be a use of something else, while the definition asked about is
	// in a file that compiler read. For Go, the type check read the reference's
	// file: had it been a use of this definition the checker would have proven
	// it and written an exact edge (measured: every call pair of three
	// repositories, none missed in a checked file). For a language with a
	// compiler indexer, the indexer resolved that very position to a symbol
	// outside this repository (see scipimport.Proof): json.Valid beside a Valid
	// method. They are taken out of Ambiguous, Unresolved and Pending, so an
	// answer does not tell an agent to search for callers the compiler has ruled
	// out.
	ProvenOther int64

	// Definitions is how many definitions are spelled like the name in files a
	// call of the symbol's language can reach (its family: see
	// ReferencingLanguages). Zero when it was not counted. It is what "several
	// definitions share the name" must be checked against: overloads and
	// `@overload` stubs the extractor folds into one are one definition.
	Definitions int64

	// InstalledCopy is how many of the unbound references (Ambiguous,
	// Unresolved, Pending: they are still counted there) sit where a compiler
	// resolved this repository's own package to an installed copy of it instead
	// of this checkout. See ResolutionSourceInstalled.
	InstalledCopy int64

	// WithoutEdge counts distinct sites bound to the definition asked about
	// that produced no relationship row, because the reference sits outside
	// every extracted definition: at module top level, or inside an anonymous
	// function. They are uses the index recognised and no relationship tool
	// lists.
	WithoutEdge int64
}

// Unbound is the references that name this symbol's spelling and are bound to
// nothing.
func (b NameBinding) Unbound() int64 { return b.Ambiguous + b.Unresolved + b.Pending }

// NameBinding reads the binding outcomes for the references spelled name, as
// seen from the definition symbolID.
//
// Both statements are index reads: idx_refs_name_binding covers (index_run_id, name, resolution,
// resolved_symbol_id), idx_refs_resolved_fk the bound rows and idx_edges_dst the edges they
// are compared with.
func (r *Registry) NameBinding(ctx context.Context, runID, symbolID int64, name string) (NameBinding, error) {
	var b NameBinding
	if err := r.db.QueryRowContext(ctx, `
		SELECT f.language FROM symbols s JOIN files f ON f.id = s.file_id
		 WHERE s.id = ? AND s.index_run_id = ?`, symbolID, runID).Scan(&b.Language); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return b, fmt.Errorf("registry: language of symbol %d: %w", symbolID, err)
	}
	b.Language = strings.ToLower(b.Language)

	langs := ReferencingLanguages([]string{b.Language})
	ph := strings.TrimSuffix(strings.Repeat("?,", len(langs)), ",")
	defArgs := []any{runID, name}
	for _, l := range langs {
		defArgs = append(defArgs, l)
	}
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		  FROM symbols s INDEXED BY idx_symbols_name
		  JOIN files f ON f.id = s.file_id
		 WHERE s.index_run_id = ? AND s.name = ?
		   AND s.kind IN ('function','method','class','interface','type_alias','variable','constant','field')
		   AND f.language IN (`+ph+`)`, defArgs...).Scan(&b.Definitions); err != nil {
		return b, fmt.Errorf("registry: definitions named %q: %w", name, err)
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.resolution, COALESCE(sr.resolved_symbol_id, 0) = ?, COUNT(*)
		  FROM symbol_references sr INDEXED BY idx_refs_name_binding
		 WHERE sr.index_run_id = ? AND sr.name = ?
		 GROUP BY 1, 2
		 ORDER BY 1, 2`, symbolID, runID, name)
	if err != nil {
		return b, fmt.Errorf("registry: binding of references named %q: %w", name, err)
	}
	defer rows.Close()

	for rows.Next() {
		var resolution string
		var here bool
		var n int64
		if err := rows.Scan(&resolution, &here, &n); err != nil {
			return b, fmt.Errorf("registry: binding of references named %q: scan: %w", name, err)
		}
		b.References += n
		switch Resolution(resolution) {
		case ResolutionResolved:
			if here {
				b.BoundHere += n
			} else {
				b.BoundElsewhere += n
			}
		case ResolutionAmbiguous:
			b.Ambiguous += n
		case ResolutionUnresolved:
			b.Unresolved += n
		case ResolutionPending:
			b.Pending += n
		}
	}
	if err := rows.Err(); err != nil {
		return b, fmt.Errorf("registry: binding of references named %q: %w", name, err)
	}
	if b.Ambiguous+b.Unresolved+b.Pending > 0 {
		var err error
		if b.Language == "go" {
			err = r.settleByGoTypes(ctx, runID, symbolID, name, &b)
		} else {
			err = r.settleByCompilerIndex(ctx, runID, symbolID, name, &b)
		}
		if err != nil {
			return b, err
		}
	}
	if b.BoundHere == 0 {
		return b, nil
	}

	// A set difference rather than NOT EXISTS: the anti-join would probe
	// idx_edges_dst once per bound reference and read every edge of the
	// definition each time, which is quadratic on exactly the definitions with
	// the most callers.
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM (
			SELECT f.path, sr.start_line
			  FROM symbol_references sr
			  JOIN files f ON f.id = sr.file_id
			 WHERE sr.resolved_symbol_id = ? AND sr.index_run_id = ?
			   AND sr.resolution = 'resolved' AND sr.name = ?
			EXCEPT
			SELECT e.evidence_file, e.evidence_line
			  FROM edges_v e
			 WHERE e.index_run_id = ? AND e.dst_id = ?)`,
		symbolID, runID, name, runID, symbolID).Scan(&b.WithoutEdge); err != nil {
		return b, fmt.Errorf("registry: references to %q without a relationship: %w", name, err)
	}
	return b, nil
}

// LanguageBinding is one language's share of a run: what was defined in it and
// what resolution did with the references written in it.
type LanguageBinding struct {
	Language string
	Files    int64

	// Definitions counts the CODE definitions in the language: functions,
	// methods and types. A configuration key or a declared dependency is a
	// symbol too, and counting those would make YAML a language "whose calls
	// are not extracted".
	Definitions int64

	// Relationships counts the edges that START at a definition in this
	// language, containment excluded. A compiler index can record them for a
	// language whose references the parser does not extract, so they are
	// counted beside the references rather than inferred from them.
	Relationships int64

	// Hierarchy is the subset of Relationships that record a type relationship
	// (IMPLEMENTS or EXTENDS). Zero in a language with classes means the index
	// records no inheritance for it, which is a different gap from unbound
	// calls and is invisible in the reference counts.
	Hierarchy int64

	ResolutionStats
}

// ExtractsReferences reports whether anything at all records what this
// language's code uses: a reference row from one of its files, or a
// relationship starting at one of its definitions.
//
// False is the finding that matters. A language whose files hold thousands of
// definitions and not one reference is a language whose calls are not
// extracted, and every "no callers" about it is a statement about the parser.
func (l LanguageBinding) ExtractsReferences() bool { return l.Total > 0 || l.Relationships > 0 }

// LanguageBindings reads LanguageBinding for every language in the run, keyed
// by the language name the index recorded (lower case; "" for files with none).
//
// Four GROUP BYs over the run. Two of them read every reference row and every
// edge, so a caller that needs this per request should memoise it by run id,
// as it does ResolutionStats: a committed run never changes.
func (r *Registry) LanguageBindings(ctx context.Context, runID int64) (map[string]LanguageBinding, error) {
	// The figures depend on the index revision and on nothing the caller asked,
	// so `resolve` stores them when it finishes (runstats.go). An index written
	// by an older build, or changed since it was last summarised, has no valid
	// stored copy and is computed here as it always was.
	if out, ok, err := r.storedLanguageBindings(ctx, runID); err != nil {
		return nil, err
	} else if ok {
		return out, nil
	}
	if out, ok, err := r.sharesLanguageBindings(ctx, runID); err != nil {
		return nil, err
	} else if ok {
		return out, nil
	}
	return r.computeLanguageBindings(ctx, runID)
}

// languageRefsSQL counts a run's references by file and outcome, and how
// many of each a compiler settled, in one scan.
//
// Counted per FILE, over a plain scan of the table, and joined to the language
// second (when the per-file shares are summed). Joined per reference, the planner walked the reference table in
// name order (idx_refs_name_binding) and fetched each row from the table at random:
// 3.8 million random page reads on the Elasticsearch index, 65 s against 8 s
// for the scan, with the same counts.
const languageRefsSQL = `SELECT file_id, resolution, COUNT(*), SUM(resolution_source = 'compiler')
	                  FROM symbol_references NOT INDEXED
	                 WHERE index_run_id = ? GROUP BY file_id, resolution`

// computeLanguageBindings is LanguageBindings read from the tables themselves.
func (r *Registry) computeLanguageBindings(ctx context.Context, runID int64) (map[string]LanguageBinding, error) {
	b, err := r.computeBindingFigures(ctx, runID, false)
	return b.langs, err
}

// bindingFigures are the figures RefreshRunStats stores: the per-language
// bindings and, when asked for, the run-wide compiler and unreferenced counts.
// files holds each file's share of the language figures (runstats_files.go);
// the languages are the sum of those shares.
type bindingFigures struct {
	langs        map[string]LanguageBinding
	files        map[int64]fileFigures
	byCompiler   int64
	unreferenced int64
}

// computeBindingFigures runs the full scans behind the binding figures
// concurrently, each on its own pooled connection (SQLite readers do not
// block each other under WAL). One after another they cost the sum of five
// scans of the run, about 4 s on a 1.6-million-reference index, which an
// edit check paid on every edit. The compiler-settled count is taken in the
// reference scan instead of a second pass over the references.
func (r *Registry) computeBindingFigures(ctx context.Context, runID int64, withRunTotals bool) (bindingFigures, error) {
	return r.computeBindingFiguresOn(ctx, r.db, true, runID, withRunTotals)
}

func (r *Registry) computeBindingFiguresOn(ctx context.Context, q queryer, parallel bool, runID int64, withRunTotals bool) (bindingFigures, error) {
	if fullFigureScanHook != nil {
		fullFigureScanHook()
	}
	var (
		files        map[int64]fileFigures
		unref        int64
		unrefErr     error
		unrefRunning sync.WaitGroup
	)
	if withRunTotals {
		run := func() { unref, unrefErr = r.countUnreferencedOn(ctx, q, runID) }
		if parallel {
			unrefRunning.Add(1)
			go func() { defer unrefRunning.Done(); run() }()
		} else {
			run()
		}
	}
	files, err := scanFileFigures(ctx, q, parallel, runID, nil)
	unrefRunning.Wait()
	if err != nil {
		return bindingFigures{}, err
	}
	if unrefErr != nil {
		return bindingFigures{}, unrefErr
	}
	out := bindingFigures{files: files, unreferenced: unref, langs: sumByLanguage(files)}
	for _, f := range files {
		out.byCompiler += f.ByCompiler
	}
	return out, nil
}

// IncomingSourceCount is how many distinct symbols have an edge to symbolID
// under the filter: the number of callers, where EdgePage's total is the
// number of call sites. One function that calls three times is one caller.
func (r *Registry) IncomingSourceCount(ctx context.Context, runID, symbolID int64, filter EdgeFilter) (int, error) {
	tail, targs := edgeFilterSQL(filter, nil)
	args := append([]any{runID, symbolID}, targs...)
	var n int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT e.src_id) FROM edges e WHERE e.index_run_id = ? AND e.dst_id = ?`+tail, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: count sources for symbol %d: %w", symbolID, err)
	}
	return n, nil
}

// EdgePage returns one page of the relationships at a symbol, and how many
// pass the filter in total.
//
// It differs from IncomingEdges and OutgoingEdges in two ways a paged answer
// needs. The order is TOTAL: confidence, then file, line and edge id, so the
// row at offset 50 is the same row on every call and a second page neither
// repeats nor skips one. And the total is counted, not inferred from a full
// page, so the answer can say "50 of 180" instead of "50, perhaps more".
func (r *Registry) EdgePage(ctx context.Context, runID, symbolID int64, incoming bool, limit, offset int, filter EdgeFilter) ([]EdgeHit, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}

	where := "e.index_run_id = ? AND e.dst_id = ?"
	if !incoming {
		where = "e.index_run_id = ? AND e.src_id = ?"
	}
	tail, targs := edgeFilterSQL(filter, nil)
	where += tail
	args := append([]any{runID, symbolID}, targs...)

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM edges e WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("registry: count edges for symbol %d: %w", symbolID, err)
	}
	if total == 0 || offset >= total {
		return nil, total, nil
	}

	order, oargs, err := testsLastSQL(filter)
	if err != nil {
		return nil, 0, fmt.Errorf("registry: edges for symbol %d: %w", symbolID, err)
	}
	args = append(args, oargs...)
	rows, err := r.db.QueryContext(ctx, `
		SELECT e.src_id, src.name, COALESCE(src.fqn,''), srcf.path, e.dst_id, dst.name,
		       `+store.EdgeKindName("e")+`, e.confidence, `+store.EdgeSourceName("e")+`, COALESCE(e.detail,''),
		       `+store.EdgeEvidenceFile("e")+`, e.evidence_line, e.evidence_col,
		       COALESCE(dst.fqn,''), COALESCE(dstf.path,'')
		  FROM edges e
		  JOIN symbols src  ON src.id = e.src_id
		  JOIN files   srcf ON srcf.id = src.file_id
		  JOIN symbols dst  ON dst.id = e.dst_id
		  LEFT JOIN files dstf ON dstf.id = dst.file_id
		 WHERE `+where+`
		 ORDER BY `+order+fmt.Sprintf(confidenceRankCase, "e.confidence")+` DESC,
		          srcf.path, e.evidence_line, e.id
		 LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("registry: edges for symbol %d: %w", symbolID, err)
	}
	defer rows.Close()

	out := make([]EdgeHit, 0, min(limit, total-offset))
	for rows.Next() {
		var e EdgeHit
		var fqn, dstFQN, dstPath string
		if err := rows.Scan(&e.SrcID, &e.SrcName, &fqn, &e.SrcPath, &e.DstID, &e.DstName,
			&e.Kind, &e.Confidence, &e.Source, &e.Detail,
			&e.EvidenceFile, &e.EvidenceLine, &e.EvidenceCol, &dstFQN, &dstPath); err != nil {
			return nil, 0, fmt.Errorf("registry: edges for symbol %d: scan: %w", symbolID, err)
		}
		e.SrcQualified = qualifiedName(e.SrcName, fqn, e.SrcPath)
		e.DstQualified = qualifiedName(e.DstName, dstFQN, dstPath)
		out = append(out, e)
	}
	return out, total, rows.Err()
}

// BoundSite is one reference bound to a definition, with the qualifier it was
// written with: `errors` in `errors.New(...)`, empty for a bare `New(...)`.
type BoundSite struct {
	Path      string
	Line      int
	Qualifier string

	// ReceiverKind is what the call was made on, one of the model.Receiver*
	// constants: a bare call, a name, a path, the enclosing instance, a
	// stated type, a value whose type nothing states, or an expression. Empty
	// for a reference that did not record it.
	ReceiverKind string

	// Proven is true when a compiler proved this site: an exact relationship to
	// the same definition is evidenced on its line.
	Proven bool
}

// BoundSites returns the references bound to symbolID, up to limit, ordered by
// file and line.
//
// The qualifier and the receiver kind are the reason this exists. The
// resolver binds a qualified call through what the qualifier names (an
// import, a module, a type), and a call on a value whose type nothing states
// through the member name alone. Reading both back lets an answer show which
// of the two a row is, which the tier alone does not.
//
// Proven is read with the site, one lookup in idx_edges_evidence each, so that
// a count of the unproven ones is over every site and not over a page of rows.
func (r *Registry) BoundSites(ctx context.Context, runID, symbolID int64, limit int) ([]BoundSite, error) {
	if limit <= 0 {
		limit = 1000
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT f.path, sr.start_line, sr.receiver, sr.receiver_kind,
		       EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_evidence
		                WHERE e.evidence_file_id = sr.file_id AND e.evidence_line = sr.start_line
		                  AND e.dst_id = sr.resolved_symbol_id AND e.confidence = 'exact')
		  FROM symbol_references sr INDEXED BY idx_refs_bound_sites
		  JOIN files f ON f.id = sr.file_id
		 WHERE sr.resolved_symbol_id = ? AND sr.index_run_id = ? AND sr.resolution = 'resolved'
		 ORDER BY f.path, sr.start_line, sr.id
		 LIMIT ?`, symbolID, runID, limit)
	if err != nil {
		return nil, fmt.Errorf("registry: references bound to symbol %d: %w", symbolID, err)
	}
	defer rows.Close()

	var out []BoundSite
	for rows.Next() {
		var b BoundSite
		if err := rows.Scan(&b.Path, &b.Line, &b.Qualifier, &b.ReceiverKind, &b.Proven); err != nil {
			return nil, fmt.Errorf("registry: references bound to symbol %d: scan: %w", symbolID, err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// OverloadMarker is the text the resolver puts in an edge's detail when it
// bound a call to one of several overloads by choice, because the call site
// did not say which (infer.overloadedReason; a test there keeps the two equal,
// since this package cannot import that one).
const OverloadMarker = ", overloaded: "

// OverloadChoices counts the call edges bound by that choice to a definition
// sharing fqn: an overload of the one asked about, or that one. Any of them
// may be a call of the other overloads, so an answer about one overload is
// ambiguous while the count is above zero.
func (r *Registry) OverloadChoices(ctx context.Context, runID int64, fqn string) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		  FROM symbols s
		  JOIN edges_v e ON e.dst_id = s.id AND e.index_run_id = ?
		 WHERE s.index_run_id = ? AND s.fqn = ?
		   AND e.kind = 'CALLS' AND instr(COALESCE(e.detail, ''), ?) > 0`,
		runID, runID, fqn, OverloadMarker).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: overload choices for %q: %w", fqn, err)
	}
	return n, nil
}

// checkedArgs are the placeholders of settleByGoTypes' first query: the
// symbol, then the run and the type check's detail for each of its three tests.
func checkedArgs(symbolID, runID int64) []any {
	args := []any{symbolID}
	for i := 0; i < 3; i++ {
		args = append(args, runID)
		args = append(args, detailArgs(GoTypesDetail)...)
	}
	return args
}

// GoTypesDetail is the detail the built-in Go type check writes on every edge
// it proves (gotypes.Detail; a test there keeps the two equal, since this
// package cannot import that one).
const GoTypesDetail = "go/types (built in)"

// settleByGoTypes moves the unbound references of a Go name that the type
// checker has ruled out into ProvenOther: see NameBinding.ProvenOther. It does
// nothing unless the definition's own file was read by the checker, which is
// known from an exact edge written there or pointing into it.
func (r *Registry) settleByGoTypes(ctx context.Context, runID, symbolID int64, name string, b *NameBinding) error {
	var checked bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM symbols t JOIN files tf ON tf.id = t.file_id
			 WHERE t.id = ? AND (
			   EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_evidence
			            WHERE e.index_run_id = ? AND e.evidence_file_id = tf.id
			              AND e.source_id = 1 AND `+detailIs("e.detail")+`)
			   OR EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_dst
			               CROSS JOIN symbols d ON d.id = e.dst_id
			              WHERE e.index_run_id = ? AND e.dst_id = t.id
			                AND e.source_id = 1 AND `+detailIs("e.detail")+`)
			   OR EXISTS (SELECT 1 FROM symbols d CROSS JOIN edges e INDEXED BY idx_edges_dst
			                ON e.index_run_id = ? AND e.dst_id = d.id
			              WHERE d.file_id = tf.id AND e.source_id = 1 AND `+detailIs("e.detail")+`)))`,
		checkedArgs(symbolID, runID)...).Scan(&checked); err != nil {
		return fmt.Errorf("registry: was the file of symbol %d type-checked: %w", symbolID, err)
	}
	if !checked {
		return nil
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.resolution, COUNT(*)
		  FROM symbol_references sr INDEXED BY idx_refs_name_binding
		  JOIN files f ON f.id = sr.file_id
		 WHERE sr.index_run_id = ? AND sr.name = ?
		   AND sr.resolution IN ('ambiguous','unresolved','pending')
		   AND f.language = 'go'
		   AND EXISTS (SELECT 1 FROM edges e INDEXED BY idx_edges_evidence
		                WHERE e.index_run_id = ? AND e.evidence_file_id = f.id
		                  AND e.source_id = 1 AND `+detailIs("e.detail")+`)
		 GROUP BY 1`, append([]any{runID, name, runID}, detailArgs(GoTypesDetail)...)...)
	if err != nil {
		return fmt.Errorf("registry: references to %q the type check ruled out: %w", name, err)
	}
	defer rows.Close()
	for rows.Next() {
		var resolution string
		var n int64
		if err := rows.Scan(&resolution, &n); err != nil {
			return fmt.Errorf("registry: references to %q the type check ruled out: scan: %w", name, err)
		}
		switch Resolution(resolution) {
		case ResolutionAmbiguous:
			n = min(n, b.Ambiguous)
			b.Ambiguous -= n
		case ResolutionUnresolved:
			n = min(n, b.Unresolved)
			b.Unresolved -= n
		case ResolutionPending:
			n = min(n, b.Pending)
			b.Pending -= n
		default:
			continue
		}
		b.ProvenOther += n
	}
	return rows.Err()
}

// settleByCompilerIndex moves into ProvenOther the unbound references of a name
// that a compiler indexer resolved, at their own position, to something outside
// this repository (they carry resolution_source = ResolutionSourceRuledOut).
//
// It does nothing unless the file defining the symbol is one the indexer read:
// a definition outside its program (excluded by the project's configuration,
// or one the indexer could not load) could be what a reference means while the
// indexer, never having seen it, resolved the position to something else. A
// file counts as read only if it was a document of an index imported from an
// indexer this tool ran (compiler_coverage), never because it was merely
// indexed, and never when the indexer skipped it.
func (r *Registry) settleByCompilerIndex(ctx context.Context, runID, symbolID int64, name string, b *NameBinding) error {
	var covered bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM symbols t
		                JOIN compiler_coverage c ON c.file_id = t.file_id AND c.index_run_id = ?
		               WHERE t.id = ?)`, runID, symbolID).Scan(&covered); err != nil {
		return fmt.Errorf("registry: was the file of symbol %d read by a compiler indexer: %w", symbolID, err)
	}
	if !covered {
		return nil
	}
	if err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM symbol_references sr INDEXED BY idx_refs_name_binding
		 WHERE sr.index_run_id = ? AND sr.name = ?
		   AND sr.resolution IN ('ambiguous','unresolved','pending')
		   AND sr.resolution_source = ?`, runID, name, ResolutionSourceInstalled).Scan(&b.InstalledCopy); err != nil {
		return fmt.Errorf("registry: references to %q seen against an installed copy: %w", name, err)
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT sr.resolution, COUNT(*)
		  FROM symbol_references sr INDEXED BY idx_refs_name_binding
		 WHERE sr.index_run_id = ? AND sr.name = ?
		   AND sr.resolution IN ('ambiguous','unresolved','pending')
		   AND sr.resolution_source = ?
		 GROUP BY 1`, runID, name, ResolutionSourceRuledOut)
	if err != nil {
		return fmt.Errorf("registry: references to %q a compiler indexer ruled out: %w", name, err)
	}
	defer rows.Close()
	for rows.Next() {
		var resolution string
		var n int64
		if err := rows.Scan(&resolution, &n); err != nil {
			return fmt.Errorf("registry: references to %q a compiler indexer ruled out: scan: %w", name, err)
		}
		switch Resolution(resolution) {
		case ResolutionAmbiguous:
			n = min(n, b.Ambiguous)
			b.Ambiguous -= n
		case ResolutionUnresolved:
			n = min(n, b.Unresolved)
			b.Unresolved -= n
		case ResolutionPending:
			n = min(n, b.Pending)
			b.Pending -= n
		default:
			continue
		}
		b.ProvenOther += n
	}
	return rows.Err()
}

// UnresolvedCallCount is how many call sites spelled name bound to nothing in
// the run, not counting calls a compiler showed leave the repository. It reads
// the unresolved_names view; zero means the name is not among them.
func (r *Registry) UnresolvedCallCount(ctx context.Context, runID int64, name string) (int64, error) {
	var n int64
	if err := r.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM unresolved_names WHERE index_run_id = ? AND name = ?`,
		runID, name).Scan(&n); err != nil {
		return 0, fmt.Errorf("registry: unresolved calls named %q: %w", name, err)
	}
	return n, nil
}

// MemberGap is how many calls of one member name the index could not attribute
// to a definition: Unresolved bound to nothing, Ambiguous to more than one
// overload. Both are calls whose caller an exact answer about the name would
// have to list.
type MemberGap struct {
	Name       string
	Unresolved int64
	Ambiguous  int64
}

// Total is every call of the name left unattributed.
func (g MemberGap) Total() int64 { return g.Unresolved + g.Ambiguous }

// maxMemberGapNames bounds one lookup; callers pass a handful of names.
const maxMemberGapNames = 200

// UnresolvedMembers reads the unresolved_members view for the given names. A
// name with no unattributed call is absent from the result, so an empty map
// means every call of those names was attributed.
func (r *Registry) UnresolvedMembers(ctx context.Context, runID int64, names []string) (map[string]MemberGap, error) {
	if len(names) > maxMemberGapNames {
		names = names[:maxMemberGapNames]
	}
	out := map[string]MemberGap{}
	if len(names) == 0 {
		return out, nil
	}
	args := []any{runID}
	marks := make([]string, len(names))
	for i, n := range names {
		marks[i] = "?"
		args = append(args, n)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT name, resolution, COUNT(*) FROM unresolved_members
		  WHERE index_run_id = ? AND name IN (`+strings.Join(marks, ",")+`)
		  GROUP BY name, resolution`, args...)
	if err != nil {
		return nil, fmt.Errorf("registry: unresolved members: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name, res string
		var n int64
		if err := rows.Scan(&name, &res, &n); err != nil {
			return nil, fmt.Errorf("registry: unresolved members: %w", err)
		}
		g := out[name]
		g.Name = name
		if res == "ambiguous" {
			g.Ambiguous += n
		} else {
			g.Unresolved += n
		}
		out[name] = g
	}
	return out, rows.Err()
}
