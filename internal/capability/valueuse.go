package capability

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

// A function used as a value is invisible to a call graph.
//
// `.then(handleResponse)`, `register("x", handler)`, a table of callbacks and a
// method reference are all uses of the function and none is a call, so no edge
// records them. The answer an index gives for such a function is silently
// short: koa's `respond` is reached by its whole test suite through a function
// passed by name, and the index reported one caller, no test and certainty high.
//
// The graph cannot see this. The text can, because the identifier is still
// there. The dead-code report already uses that evidence (its "name appears
// elsewhere" reason); this applies it to the questions about callers, impact
// and tests. It is a SIGNAL OF DOUBT and never a finding: a name that occurs
// outside its definition and its recorded references MAY be passed as a value,
// or may be an unrelated symbol that shares the name. The answer says "may".

// TextReader is the read surface the check needs. Like BindingReader it is not
// part of Registry: a registry that does not offer it yields an empty ValueUse,
// which every consumer reads as "not measured" and never as "nothing found".
type TextReader interface {
	UnrecordedMentions(ctx context.Context, runID int64, name string, defs []registry.DefSpan) (registry.UnrecordedMentions, error)
	IncomingEdgeCounts(ctx context.Context, runID int64, ids []int64) (map[int64]int, error)
}

var _ TextReader = (*registry.Registry)(nil)

const (
	// MaxPathChecks bounds how many symbols ON THE PATH are text-checked besides
	// the target. The check reads the stored text of up to a dozen files per
	// name, so it is bounded by a small fixed number and not by the size of the
	// answer: on a hub with a thousand callers it costs the same as on a leaf.
	MaxPathChecks = 4

	// fewCallers is how many recorded incoming relationships a path symbol may
	// have and still be checked. A symbol with many callers is not one whose
	// only route in is a value.
	fewCallers = 2

	// maxPathCandidates is how many reached symbols are looked at to find the
	// ones with few callers, strongest path first.
	maxPathCandidates = 200

	// maxNameDefs is how many definitions of a name are read to learn where the
	// name is defined.
	maxNameDefs = 500

	// TextBudget is the time the whole check may take. Each name costs a read of
	// up to a dozen files from the full-text index, which measured about 90ms a
	// name when those files are 2,000 lines long (tests/scale), so five names are
	// near half a second. A check that has used its budget stops and says how
	// many names it reached: an answer that is late is worth less than one that
	// says it looked at fewer. It is the user's latency, so a slow test machine
	// is answered in the test, which accepts a check that stopped on time.
	TextBudget = 600 * time.Millisecond
)

// NameUse is the finding for one symbol.
type NameUse struct {
	SymbolID int64  `json:"symbol_id"`
	Name     string `json:"name"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"line,omitempty"`

	// OnPath is false for the target itself and true for a symbol the answer
	// reaches the target through.
	OnPath bool `json:"on_path,omitempty"`

	// Kind is the target's kind when it is not a function: a field, a constant,
	// a variable or a type. Places are then lines that use the name more often
	// than the index recorded there.
	Kind string `json:"kind,omitempty"`

	// Write is set when the question was who assigns to the target. Places are
	// then lines that assign to its name with no write recorded there.
	Write bool `json:"write,omitempty"`

	// Places is how many places hold the name outside every definition of it and
	// every reference the index recorded. A lower bound when LowerBound.
	Places     int  `json:"places"`
	LowerBound bool `json:"count_is_lower_bound,omitempty"`

	// Sites are the first few of them.
	Sites []registry.Place `json:"sites,omitempty"`
}

// ValueUse is what the text check found for one answer.
type ValueUse struct {
	// Checked is how many symbols' text was checked, the target included.
	Checked int `json:"checked"`

	// PathCandidates is how many symbols on the path had few enough callers to
	// be worth checking; Checked can be smaller than 1 + PathCandidates when
	// the bound was reached.
	PathCandidates int `json:"path_candidates,omitempty"`

	// OutOfTime is true when the check stopped at TextBudget with names left.
	OutOfTime bool `json:"out_of_time,omitempty"`

	// Unchecked is the target's name when whether uses of it are missing is not
	// known: a field, constant, variable or type whose text could not all be
	// read, or a function (UncheckedFunction) the check ran out of time for.
	Unchecked string `json:"unchecked,omitempty"`

	// UncheckedFunction is set with Unchecked when the target is a function or
	// a method, for a reader that explains it.
	UncheckedFunction bool `json:"unchecked_function,omitempty"`

	// TooCommon are the names too many files hold to read them all, and Late the
	// names on the path the check did not reach in time. Nothing was found for
	// either, and nothing was shown to be absent.
	TooCommon []string `json:"too_common,omitempty"`
	Late      []string `json:"late,omitempty"`

	// SameLine is how many uses of the target have no row of their own because
	// another use on their line does. No doubt about the list: every line is in it.
	SameLine int `json:"same_line,omitempty"`

	// Uses are the symbols whose name occurs elsewhere, the target first.
	Uses []NameUse `json:"uses,omitempty"`
}

// Any reports whether a name was found outside its recorded references, or
// could not be looked for: either way the answer is not known to be complete.
func (v ValueUse) Any() bool { return len(v.Uses) > 0 || v.Unchecked != "" }

// OfData reports whether the doubt is about a target that is not a function,
// for a reader that explains it: such a target is not "passed as a value".
func (v ValueUse) OfData() bool {
	u, ok := v.OnTarget()
	return v.Unchecked != "" && !v.UncheckedFunction || ok && u.Kind != ""
}

// Unfinished reports whether the target is a function whose name was not
// looked for in time: nothing was found, and nothing was shown to be absent.
func (v ValueUse) Unfinished() bool { return v.Unchecked != "" && v.UncheckedFunction }

// Settled reports whether an answer that lists nothing may say so as a fact:
// no name was found elsewhere, and every name looked for was answered about.
func (v ValueUse) Settled() bool { return !v.Any() && len(v.TooCommon) == 0 && len(v.Late) == 0 }

// UnreadNote says which names could not be answered about. Empty when none.
func (v ValueUse) UnreadNote() string {
	var parts []string
	if len(v.TooCommon) > 0 {
		parts = append(parts, someNames(v.TooCommon)+" (too many files hold the name to read them all)")
	}
	if len(v.Late) > 0 {
		parts = append(parts, someNames(v.Late)+", on the path to it (the search stopped at its time limit)")
	}
	if len(parts) == 0 {
		return ""
	}
	return "Not checked for uses that are not recorded as calls: " + strings.Join(parts, "; ") + "."
}

func someNames(names []string) string {
	out := strings.Join(names[:min(len(names), 3)], ", ")
	if n := len(names) - 3; n > 0 {
		out += fmt.Sprintf(" and %d more", n)
	}
	return out
}

// OnTarget is the finding for the target itself, if there is one.
func (v ValueUse) OnTarget() (NameUse, bool) {
	for _, u := range v.Uses {
		if !u.OnPath {
			return u, true
		}
	}
	return NameUse{}, false
}

// Places is the sum over every symbol with a finding.
func (v ValueUse) Places() int {
	n := 0
	for _, u := range v.Uses {
		n += u.Places
	}
	return n
}

func placesWord(u NameUse) string {
	if u.LowerBound {
		return fmt.Sprintf("at least %d other place(s)", u.Places)
	}
	return fmt.Sprintf("%d other place(s)", u.Places)
}

// Lead is the clause a first line opens with. Empty when nothing was found.
//
// The wording is fixed because an agent reads it and a test holds it: the name,
// how many places, that they are not recorded as calls, and the consequence.
func (v ValueUse) Lead() string {
	var parts []string
	if v.Unfinished() {
		parts = append(parts, fmt.Sprintf("%s: the search for uses of it that are not recorded as calls stopped at its "+
			"time limit, so some may be missing", v.Unchecked))
	} else if v.Unchecked != "" {
		parts = append(parts, fmt.Sprintf("%s: not all the code that may use it could be checked, so uses of it may be missing", v.Unchecked))
	}
	if u, ok := v.OnTarget(); ok && u.Kind != "" {
		more := ""
		if u.LowerBound {
			more = "at least "
		}
		what := "line(s) use its name with no recorded reference, so uses of it may be missing"
		if u.Write {
			what = "line(s) assign to its name with no recorded write, so writers of it may be missing"
		}
		parts = append(parts, fmt.Sprintf("%s: %s%d %s", u.Name, more, u.Places, what))
	} else if ok {
		parts = append(parts, fmt.Sprintf("%s: its name appears in %s that are not recorded as calls: "+
			"it may be passed as a value", u.Name, placesWord(u)))
	}
	var path []NameUse
	for _, u := range v.Uses {
		if u.OnPath {
			path = append(path, u)
		}
	}
	switch len(path) {
	case 0:
	case 1:
		parts = append(parts, fmt.Sprintf("%s, on the path to it, is named in %s not recorded as calls "+
			"(it may be passed as a value), so what reaches %s is not listed",
			path[0].Name, placesWord(path[0]), path[0].Name))
	default:
		names := make([]string, 0, 3)
		for i, u := range path {
			if i == 3 {
				break
			}
			names = append(names, u.Name)
		}
		more := ""
		if len(path) > 3 {
			more = fmt.Sprintf(" and %d more", len(path)-3)
		}
		parts = append(parts, fmt.Sprintf("%d symbols on the path to it (%s%s) are named in %d other place(s) not "+
			"recorded as calls (they may be passed as values), so what reaches them is not listed",
			len(path), strings.Join(names, ", "), more, sumPlaces(path)))
	}
	return strings.Join(parts, "; ")
}

func sumPlaces(us []NameUse) int {
	n := 0
	for _, u := range us {
		n += u.Places
	}
	return n
}

// Detail is the full-length account, with the sites, for a note.
func (v ValueUse) Detail() string {
	if !v.Any() {
		return ""
	}
	var b strings.Builder
	functions := 0
	if v.Unfinished() {
		fmt.Fprintf(&b, "The search for uses of %s that are not recorded as calls (passed as a value, registered by name) "+
			"stopped at its time limit before it had read the code. Ask again, or search for the name, before concluding "+
			"that nothing reaches it. ", v.Unchecked)
	} else if v.Unchecked != "" {
		fmt.Fprintf(&b, "Too many files hold the name %s, or it has too many recorded references, to check them all for uses "+
			"that are not recorded. Search for the name before treating the list as complete.", v.Unchecked)
	}
	for _, u := range v.Uses {
		if u.Kind != "" {
			b.WriteString(u.unconfirmed())
			continue
		}
		functions++
		who := "the target"
		if u.OnPath {
			who = fmt.Sprintf("%s (%s:%d), which the answer reaches the target through,", u.Name, u.Path, u.Line)
		}
		fmt.Fprintf(&b, "The name of %s occurs in %s that are neither a definition of it nor a reference the index "+
			"recorded", who, placesWord(u))
		if len(u.Sites) > 0 {
			sites := make([]string, 0, len(u.Sites))
			for _, s := range u.Sites {
				sites = append(sites, fmt.Sprintf("%s:%d", s.Path, s.Line))
			}
			fmt.Fprintf(&b, " (for example %s)", strings.Join(sites, ", "))
		}
		b.WriteString(". ")
	}
	if functions == 0 {
		return strings.TrimSpace(b.String())
	}
	// Once, however many names there are: it is the same for each.
	b.WriteString("A function passed as a value, registered by name or named in a table is used without being " +
		"called, and leaves no call edge; this may be one. Search for the name before concluding that nothing reaches it. ")
	fmt.Fprintf(&b, "Checked %d symbol(s) for this", v.Checked)
	if v.OutOfTime {
		b.WriteString(", and stopped at its time budget")
	}
	if v.PathCandidates > v.Checked-1 && v.Checked > 0 {
		fmt.Fprintf(&b, "; %d other symbol(s) on the path have few callers and were not checked", v.PathCandidates-(v.Checked-1))
	}
	b.WriteString(".")
	return b.String()
}

// unconfirmed is the account of a field, constant, variable or type.
func (u NameUse) unconfirmed() string {
	sites := make([]string, 0, len(u.Sites))
	for _, s := range u.Sites {
		sites = append(sites, fmt.Sprintf("%s:%d", s.Path, s.Line))
	}
	more := ""
	if n := u.Places - len(sites); n > 0 {
		more = fmt.Sprintf(" and %d more", n)
	}
	if u.LowerBound {
		more += " (not every file was read)"
	}
	uses := "uses"
	if u.Write {
		uses = "writes"
	}
	return fmt.Sprintf("Unconfirmed "+uses+", found by text and not by the index: %s%s. Any of them may be something else "+
		"of the same name: read them before treating the list as complete. ", strings.Join(sites, ", "), more)
}

// callable reports whether a kind can be passed around as a value.
func callable(kind string) bool { return kind == "function" || kind == "method" }

// dataKind reports whether a kind is a field, constant, variable or type:
// something used by naming it, where many uses have no reference row.
func dataKind(kind string) bool {
	switch model.EntityKind(kind) {
	case model.KindField, model.KindConstant, model.KindVariable, model.KindClass, model.KindInterface, model.KindTypeAlias:
		return true
	}
	return false
}

// UseReader is the read surface SymbolUse adds. Not part of TextReader, for
// the reason TextReader is not part of Registry.
type UseReader interface {
	UnrecordedUses(ctx context.Context, runID int64, name, kind, lang string, defs []registry.DefSpan) (registry.UnrecordedMentions, error)
	UnrecordedWrites(ctx context.Context, runID int64, name, kind, lang string, defs []registry.DefSpan) (registry.UnrecordedMentions, error)
}

var _ UseReader = (*registry.Registry)(nil)

// SymbolUse is ValueUse for an answer about every use of the target and not
// only its calls: a target that is a field, a constant, a variable or a type
// is checked too. It has its own TextBudget, and a check that could not be
// finished is reported (Unchecked) and not passed over.
func (d Deps) SymbolUse(ctx context.Context, runID int64, tgt Target, idx *SymbolIndex, reached []int64) (ValueUse, error) {
	out, err := d.ValueUse(ctx, runID, tgt, idx, reached)
	reader, ok := d.Registry.(UseReader)
	if err != nil || !ok || tgt.SymbolID == 0 || !dataKind(tgt.Kind) {
		return out, err
	}
	return d.dataUse(ctx, runID, tgt, out, false, reader.UnrecordedUses)
}

// WriteUse is SymbolUse for an answer about what assigns to the target: a
// field, a constant or a variable.
func (d Deps) WriteUse(ctx context.Context, runID int64, tgt Target, _ *SymbolIndex, _ []int64) (ValueUse, error) {
	reader, ok := d.Registry.(UseReader)
	if !ok || tgt.SymbolID == 0 || !dataKind(tgt.Kind) {
		return ValueUse{}, nil
	}
	return d.dataUse(ctx, runID, tgt, ValueUse{}, true, reader.UnrecordedWrites)
}

// dataUse adds to out what read finds for tgt within TextBudget.
func (d Deps) dataUse(ctx context.Context, runID int64, tgt Target, out ValueUse, write bool,
	read func(ctx context.Context, runID int64, name, kind, lang string, defs []registry.DefSpan) (registry.UnrecordedMentions, error)) (ValueUse, error) {
	defs, err := d.Registry.FindSymbolsByName(ctx, runID, tgt.Name, "", maxNameDefs)
	if err != nil {
		return out, fmt.Errorf("capability: definitions of %q: %w", tgt.Name, err)
	}
	if len(defs) >= maxNameDefs {
		// The places the name is defined are not all known, and one that is
		// missing would be reported as a use.
		out.Unchecked = tgt.Name
		return out, nil
	}
	spans := make([]registry.DefSpan, 0, len(defs))
	for _, h := range defs {
		spans = append(spans, registry.DefSpan{Path: h.FilePath, From: h.StartLine, To: max(h.EndLine, h.StartLine)})
	}
	tctx, cancel := context.WithTimeout(ctx, TextBudget)
	defer cancel()
	m, err := read(tctx, runID, tgt.Name, tgt.Kind, tgt.Language, spans)
	switch {
	case err != nil && ctx.Err() == nil && tctx.Err() != nil:
		out.OutOfTime = true
		out.Unchecked = tgt.Name
		return out, nil
	case err != nil:
		return out, err
	case !m.Known:
		out.Unchecked = tgt.Name
		return out, nil
	}
	out.Checked++
	out.SameLine = m.SameLine
	if m.Total > 0 {
		own := NameUse{SymbolID: tgt.SymbolID, Name: tgt.Name, Path: tgt.FilePath, Line: tgt.Line, Kind: tgt.Kind, Write: write,
			Places: m.Total, LowerBound: !m.Complete, Sites: m.Sample}
		out.Uses = append([]NameUse{own}, out.Uses...)
	}
	return out, nil
}

// constructorLike reports whether a qualified name ends in the same word twice,
// `LoggerConfiguration.LoggerConfiguration`: a constructor, whose name is the
// name of its type and so occurs wherever the type is written. It is never
// passed as a value, and counting its mentions would count every use of the type.
func constructorLike(fqn string) bool {
	rest := fqn
	if i := strings.Index(fqn, ":"); i >= 0 {
		rest = fqn[i+1:]
	}
	segs := strings.Split(rest, ".")
	n := len(segs)
	return n >= 2 && segs[n-1] == segs[n-2]
}

// ValueUse checks tgt, and the few symbols on its path that have few recorded
// callers, for a name that occurs in code the index does not record as a
// reference. reached is the symbols the answer walked through, strongest path
// first.
//
// Bounded: at most 1 + MaxPathChecks names are looked up in the text index,
// whatever the size of reached.
func (d Deps) ValueUse(ctx context.Context, runID int64, tgt Target, idx *SymbolIndex, reached []int64) (ValueUse, error) {
	reader, ok := d.Registry.(TextReader)
	if !ok || tgt.SymbolID == 0 {
		return ValueUse{}, nil
	}
	var out ValueUse
	done := map[string]bool{}

	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, TextBudget)
	defer cancel()
	// expired is whether err is this check's own deadline and not the caller's
	// cancellation: the first returns what was found, the second is an error.
	expired := func(err error) bool {
		if parent.Err() != nil {
			return false
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return true
		}
		if err != nil && (strings.Contains(err.Error(), "interrupted") || strings.Contains(err.Error(), "context deadline exceeded")) {
			return true
		}
		return false
	}

	check := func(id int64, name, path string, line int, onPath bool) error {
		done[name] = true
		defs, err := d.Registry.FindSymbolsByName(ctx, runID, name, "", maxNameDefs)
		if err != nil {
			return fmt.Errorf("capability: definitions of %q: %w", name, err)
		}
		spans := make([]registry.DefSpan, 0, len(defs))
		for _, h := range defs {
			// A function spelled like a type is a constructor or a return type
			// read as a definition. The name occurs wherever the type is written,
			// and counting those would count every use of the type.
			if h.Kind == "class" || h.Kind == "interface" || h.Kind == "type_alias" {
				return nil
			}
			spans = append(spans, registry.DefSpan{Path: h.FilePath, From: h.StartLine, To: max(h.EndLine, h.StartLine)})
			if h.ID == id && line == 0 {
				line = h.StartLine
			}
		}
		m, err := reader.UnrecordedMentions(ctx, runID, name, spans)
		if err != nil {
			return err
		}
		if !m.Known {
			out.TooCommon = append(out.TooCommon, name)
			return nil
		}
		out.Checked++
		if m.Total == 0 {
			return nil
		}
		out.Uses = append(out.Uses, NameUse{
			SymbolID: id, Name: name, Path: path, Line: line, OnPath: onPath,
			Places: m.Total, LowerBound: !m.Complete, Sites: m.Sample,
		})
		return nil
	}

	if callable(tgt.Kind) && !constructorLike(tgt.FQN) {
		if err := check(tgt.SymbolID, tgt.Name, tgt.FilePath, tgt.Line, false); err != nil {
			if expired(err) {
				out.OutOfTime = true
				out.Unchecked, out.UncheckedFunction = tgt.Name, true
				return out, nil
			}
			return out, err
		}
	}

	// The path symbols with few callers, strongest path first. Tests are left
	// out: a test is the end of a path, and its not being called is its normal
	// state.
	var cands []Symbol
	if idx == nil {
		reached = nil
	}
	for _, id := range reached {
		if len(cands) >= maxPathCandidates {
			break
		}
		sym, ok := idx.Lookup(id)
		if !ok || id == tgt.SymbolID || !callable(sym.Kind) || constructorLike(sym.FQN) ||
			IsTestSymbol(sym.Kind, sym.Name, sym.FilePath) {
			continue
		}
		cands = append(cands, sym)
	}
	if len(cands) == 0 {
		return out, nil
	}
	ids := make([]int64, len(cands))
	for i, c := range cands {
		ids[i] = c.ID
	}
	counts, err := reader.IncomingEdgeCounts(ctx, runID, ids)
	// late records the candidates from i on that the check would have looked at.
	late := func(i int) {
		for _, c := range cands[i:] {
			if len(out.Late) < MaxPathChecks && counts[c.ID] <= fewCallers && !slices.Contains(out.Late, c.Name) &&
				(!done[c.Name] || c.ID == cands[i].ID) {
				out.Late = append(out.Late, c.Name)
			}
		}
	}
	if err != nil {
		if expired(err) {
			out.OutOfTime = true
			late(0)
			return out, nil
		}
		return out, err
	}
	checked := 0
	for i, c := range cands {
		if counts[c.ID] > fewCallers {
			continue
		}
		// Several definitions share a name and the text check is by name, so one
		// look serves them all.
		if done[c.Name] {
			continue
		}
		out.PathCandidates++
		if checked >= MaxPathChecks {
			continue
		}
		checked++
		if err := check(c.ID, c.Name, c.FilePath, 0, true); err != nil {
			if expired(err) {
				out.OutOfTime = true
				late(i)
				return out, nil
			}
			return out, err
		}
		if err := ctx.Err(); err != nil {
			if expired(err) {
				out.OutOfTime = true
				if checked < MaxPathChecks {
					late(i + 1)
				}
				return out, nil
			}
			return out, err
		}
	}
	return out, nil
}
