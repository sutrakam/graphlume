package verify

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/sutrakam/graphlume/internal/capability/dryrun"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// diffCounts is what the diff checks engaged, for the question summary.
type diffCounts struct {
	readerSupplied bool
	graphSupplied  bool
	policyAsked    bool

	// comparedDefinitions: callable definitions whose two versions were
	// compared (A).
	comparedDefinitions int
	signatureChanges    int
	// reachChecked: changed definitions and edited tests whose reach was
	// checked (B).
	reachChecked int
	// analysedFiles: changed files whose table writes and configuration keys
	// were compared (C).
	analysedFiles int
	// policyAttributed and secretHits: policy violations in a changed file,
	// and changed paths holding credential material (D).
	policyAttributed int
	secretHits       int
	rulesEvaluated   int
}

// sides is one changed file read on both sides.
type sides struct {
	change FileChange
	before SourceFacts
	after  SourceFacts
	// beforeOK and afterOK say the side exists and the reader read it.
	beforeOK, afterOK bool
}

// readSides reads every change through the reader, in path order. A side the
// reader cannot read is left unread (unknown); only cancellation is an error.
func (v *Verifier) readSides(ctx context.Context) ([]sides, error) {
	changes := append([]FileChange(nil), v.changes...)
	sort.SliceStable(changes, func(i, j int) bool { return normalisePath(changes[i].Path) < normalisePath(changes[j].Path) })
	out := make([]sides, len(changes))
	eg, egCtx := errgroup.WithContext(ctx)
	eg.SetLimit(min(readWorkers, runtime.GOMAXPROCS(0)))
	for i, c := range changes {
		eg.Go(func() error {
			c.Path = normalisePath(c.Path)
			c.OldPath = normalisePath(c.OldPath)
			s := &out[i]
			s.change = c
			if c.Status != ChangeAdded && c.BeforeRead {
				f, err := v.reader.Read(egCtx, c.beforePath(), c.Before)
				if egCtx.Err() != nil {
					return egCtx.Err()
				}
				s.before, s.beforeOK = f, err == nil
			}
			if c.Status != ChangeDeleted && c.AfterRead {
				f, err := v.reader.Read(egCtx, c.Path, c.After)
				if egCtx.Err() != nil {
					return egCtx.Err()
				}
				s.after, s.afterOK = f, err == nil
			}
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, fmt.Errorf("verify: %w", err)
	}
	return out, nil
}

// readWorkers is how many changed files are read at once, as guard does: a
// long branch in a fraction of the time, with a few parses in memory.
const readWorkers = 4

// callable reports the definitions whose signature callers depend on.
func callable(d Definition) bool {
	switch model.EntityKind(d.Kind) {
	case model.KindFunction, model.KindMethod, model.KindTest:
		return true
	}
	return false
}

// pairDefinitions pairs each callable definition of before with its
// counterpart in after, by kind and name and then by order among
// same-named ones (overloads). A before definition with no counterpart is
// paired with nil.
func pairDefinitions(before, after []Definition) (pairs [][2]*Definition) {
	key := func(d Definition) string { return d.Kind + "\x00" + d.Name }
	byKey := map[string][]*Definition{}
	for i := range after {
		if callable(after[i]) {
			byKey[key(after[i])] = append(byKey[key(after[i])], &after[i])
		}
	}
	for i := range before {
		d := &before[i]
		if !callable(*d) {
			continue
		}
		var match *Definition
		if cands := byKey[key(*d)]; len(cands) > 0 {
			match = cands[0]
			byKey[key(*d)] = cands[1:]
		}
		pairs = append(pairs, [2]*Definition{d, match})
	}
	return pairs
}

// impactFloor is the confidence floor the diff checks walk callers with:
// medium, as impact's, raised by WithMinConfidence and never lowered.
func (v *Verifier) impactFloor() model.Confidence {
	floor := model.ConfidenceMedium
	if v.minConfidence.Rank() > floor.Rank() {
		floor = v.minConfidence
	}
	return floor
}

// ---------------------------------------------------------- A: callers

// checkBrokenCallers answers A: a definition whose signature changed, or
// that was removed, and a caller of it in a file the change did not touch.
//
// A caller proven at `exact` is a fact: a compiler proved the call, and the
// callee no longer has the signature the call was written against. One at
// `high` or below is a lead, because the call itself may not be real. A
// caller whose own file changed is not reported: it may have been updated
// with the callee, and whether it was is a question for the compiler.
func (v *Verifier) checkBrokenCallers(ctx context.Context, all []sides, changed map[string]struct{}, rep *Report) ([]Finding, error) {
	if v.reader == nil {
		return nil, nil
	}
	floor := v.impactFloor()
	var out []Finding
	unreadable, notIndexed, updated, belowFloor, unlooked := 0, 0, 0, 0, 0
	truncated := false

	for _, s := range all {
		c := s.change
		if c.Status == ChangeAdded {
			continue // nothing called what did not exist
		}
		if !s.beforeOK || !s.before.Parsed || (c.Status != ChangeDeleted && (!s.afterOK || !s.after.Parsed)) {
			unreadable++
			continue
		}
		var after []Definition
		if c.Status != ChangeDeleted {
			after = s.after.Definitions
		}
		pairs := pairDefinitions(s.before.Definitions, after)
		for _, p := range pairs {
			old, cur := p[0], p[1]
			if old.Kind == string(model.KindTest) {
				continue // nothing calls a test
			}
			rep.diff.comparedDefinitions++
			reason := "removed"
			if cur != nil {
				changedSig, why := dryrun.SignatureChanged(old.Params, cur.Params, old.Declaration, cur.Declaration)
				if !changedSig {
					continue
				}
				reason = why
			}
			rep.diff.signatureChanges++
			if v.graph == nil {
				unlooked++
				continue
			}
			cs, err := v.graph.Callers(ctx, c.beforePath(), old.Name, floor)
			if err != nil {
				return nil, fmt.Errorf("verify: callers of %s in %s: %w", old.Name, c.beforePath(), err)
			}
			if !cs.Found {
				notIndexed++
				continue
			}
			belowFloor += cs.BelowFloor
			truncated = truncated || cs.Truncated
			for _, caller := range cs.Callers {
				p := normalisePath(caller.Path)
				if _, ok := changed[p]; ok {
					updated++
					continue
				}
				conf := caller.Confidence
				if v.onBroken != nil {
					v.onBroken(BrokenCaller{Callee: old.Name, CalleeLine: old.Line, Removed: cur == nil, Reason: reason,
						Caller: Caller{Name: caller.Name, Path: p, Line: caller.Line, Confidence: conf}})
				}
				sev := "medium"
				if conf == model.ConfidenceExact {
					sev = "high"
				}
				out = append(out, Finding{
					Kind:   KindBrokenCaller,
					Path:   p,
					Symbol: caller.Name,
					Summary: fmt.Sprintf("%s in %s calls %s, which this change %s, and %s was not changed.",
						caller.Name, p, old.Name, brokenVerb(cur == nil), p),
					Evidence: fmt.Sprintf("%s:%d calls %s (%s confidence); %s at %s:%d: %s",
						p, caller.Line, old.Name, defaultConfidence(string(conf)), old.Name, c.beforePath(), old.Line, reason),
					Confidence: conf,
					Standing:   standingFor(conf),
					Severity:   sev,
				})
			}
		}
	}

	if unreadable > 0 {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d changed file(s) could not be read or parsed on both sides, so whether a signature in them changed is unknown.",
			unreadable))
	}
	if unlooked > 0 {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d changed or removed signature(s) were found, but no index was supplied to look up their callers.", unlooked))
	}
	if notIndexed > 0 {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d changed or removed signature(s) are not in the index (excluded, or the index is older than the file), so their callers are unresolved, not absent.",
			notIndexed))
	}
	if truncated {
		rep.Unknowns = append(rep.Unknowns,
			"A caller lookup was capped, so more callers of a changed signature may exist than are reported.")
	}
	if updated > 0 {
		rep.Excluded = append(rep.Excluded, Exclusion{
			Reason: "callers of a changed signature whose own file is in the change (possibly updated with it; not reported)",
			Count:  updated,
		})
	}
	if belowFloor > 0 {
		rep.Excluded = append(rep.Excluded, Exclusion{
			Reason: fmt.Sprintf("callers of a changed signature reached across edges weaker than the %q floor", string(floor)),
			Count:  belowFloor,
		})
	}
	return out, nil
}

func brokenVerb(removed bool) string {
	if removed {
		return "removed"
	}
	return "changed the signature of"
}

// --------------------------------------------------------- B: test reach

// changedDef is one definition this change added or edited.
type changedDef struct {
	def Definition
	// path is where it is now; indexPath where the index may hold it.
	path, indexPath string
	// isNew: the before side was read and has no definition of this name.
	isNew bool
}

// maxReachLookups bounds the changed definitions whose tests and upstream
// callers are looked up: each is a graph traversal.
const maxReachLookups = 200

// checkTestReach answers B: changed definitions that no test reaches, and
// edited tests that reach none of the changed definitions.
//
// For a test the change did not edit, the index is the evidence: it reaches a
// definition when test discovery finds it covering it, by any signal. For a
// test the change edited, the index describes the version before the edit,
// so its edited text is the evidence instead: it reaches a definition when it
// names it, or names something the index says calls it. Both findings are
// leads: test discovery is never a proof.
func (v *Verifier) checkTestReach(ctx context.Context, all []sides, rep *Report) ([]Finding, error) {
	if v.reader == nil {
		return nil, nil
	}
	code, tests, unknownSides := changedDefinitions(all)
	if unknownSides > 0 {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d changed file(s) could not be read or parsed on both sides, so which definitions in them changed, and which tests reach them, is unknown.",
			unknownSides))
	}
	if len(code) > maxReachLookups {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d definitions changed; the tests reaching the %d past the first %d were not looked up.",
			len(code), len(code)-maxReachLookups, maxReachLookups))
		code = code[:maxReachLookups]
	}

	edited := map[string]bool{}
	for _, t := range tests {
		edited[t.path+"\x00"+t.def.Name] = true
		edited[t.indexPath+"\x00"+t.def.Name] = true
	}
	reachesNow := func(t changedDef, targets map[string]bool) bool {
		for _, r := range t.def.References {
			if targets[r] {
				return true
			}
		}
		return false
	}

	var out []Finding
	reachedTests := map[int]bool{}
	unresolved := 0
	for _, cd := range code {
		rep.diff.reachChecked++
		targets := map[string]bool{cd.def.Name: true}
		var ts TestSet
		if v.graph != nil && !cd.isNew {
			var err error
			if ts, err = v.graph.Tests(ctx, cd.indexPath, cd.def.Name); err != nil {
				return nil, fmt.Errorf("verify: tests of %s in %s: %w", cd.def.Name, cd.indexPath, err)
			}
			up, err := v.graph.Upstream(ctx, cd.indexPath, cd.def.Name, v.impactFloor())
			if err != nil {
				return nil, fmt.Errorf("verify: callers of %s in %s: %w", cd.def.Name, cd.indexPath, err)
			}
			for _, n := range up {
				targets[n] = true
			}
		}
		covered := false
		for _, t := range ts.Tests {
			if !edited[normalisePath(t.Path)+"\x00"+t.Name] {
				covered = true // an untouched test the index finds covering it
			}
		}
		for i, t := range tests {
			if reachesNow(t, targets) {
				covered = true
				reachedTests[i] = true
			}
		}
		switch {
		case covered:
		case cd.isNew:
			// Directly observed: nothing outside this change can call a
			// definition the change introduces, and no edited test reaches it.
			out = append(out, untestedFinding(cd,
				fmt.Sprintf("%s is new in %s, and no test edited in this change names it or a caller of it", cd.def.Name, cd.path)))
		case ts.Found:
			out = append(out, untestedFinding(cd,
				fmt.Sprintf("the index finds no test covering %s (%s) other than ones this change edited, and no edited test names it or a caller of it",
					cd.def.Name, cd.indexPath)))
		default:
			unresolved++
		}
	}
	if unresolved > 0 {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d changed definition(s) existed before this change but are not in the index (or no index was supplied), so the tests that reach them are unresolved, not absent.",
			unresolved))
	}

	if len(code) == 0 {
		if len(tests) > 0 {
			rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
				"Only tests changed (%d test definition(s)), so whether an edited test reaches a changed definition was not asked.",
				len(tests)))
		}
		return out, nil
	}
	changedNames := map[string]bool{}
	for _, cd := range code {
		changedNames[cd.def.Name] = true
	}
	for i, t := range tests {
		rep.diff.reachChecked++
		if reachedTests[i] {
			continue
		}
		out = append(out, Finding{
			Kind:   KindUnreachedTest,
			Path:   t.path,
			Symbol: t.def.Name,
			Summary: fmt.Sprintf("%s in %s was edited, and it reaches none of the %d definition(s) this change edited.",
				t.def.Name, t.path, len(code)),
			Evidence: fmt.Sprintf("%s:%d as edited names none of %s, nor anything the index says calls them",
				t.path, t.def.Line, joinBounded(sortedKeys(changedNames), 5)),
			Confidence: model.ConfidenceLow,
			Standing:   StandingLead,
			Severity:   "low",
		})
	}
	return out, nil
}

// changedDefinitions splits the callable definitions the change added or
// edited into code and tests, in path order. unknown counts the files whose
// sides could not both be read and parsed.
func changedDefinitions(all []sides) (code, tests []changedDef, unknown int) {
	for _, s := range all {
		c := s.change
		if c.Status == ChangeDeleted {
			continue
		}
		if !s.afterOK || !s.after.Parsed || (c.Status != ChangeAdded && (!s.beforeOK || !s.before.Parsed)) {
			unknown++
			continue
		}
		before := map[string][]Definition{}
		for _, d := range s.before.Definitions {
			before[d.Kind+"\x00"+d.Name] = append(before[d.Kind+"\x00"+d.Name], d)
		}
		for _, d := range s.after.Definitions {
			if !callable(d) {
				continue
			}
			prev := before[d.Kind+"\x00"+d.Name]
			unchanged := false
			for _, p := range prev {
				if p.Body == d.Body {
					unchanged = true
					break
				}
			}
			if unchanged {
				continue
			}
			cd := changedDef{def: d, path: c.Path, indexPath: c.beforePath(), isNew: len(prev) == 0}
			if d.Test {
				tests = append(tests, cd)
			} else {
				code = append(code, cd)
			}
		}
	}
	return code, tests, unknown
}

func untestedFinding(cd changedDef, evidence string) Finding {
	return Finding{
		Kind:       KindUntestedChange,
		Path:       cd.path,
		Symbol:     cd.def.Name,
		Summary:    fmt.Sprintf("%s in %s changed, and no test reaches it.", cd.def.Name, cd.path),
		Evidence:   evidence,
		Confidence: model.ConfidenceLow,
		Standing:   StandingLead,
		Severity:   "medium",
	}
}

// ------------------------------------------------- C: writes and config

// checkDataAndConfig answers C: tables a definition newly writes, and
// configuration key names a file newly declares or reads. Both are raw facts
// about what the change does, reported as leads for a reviewer; a key's
// value is never read.
func (v *Verifier) checkDataAndConfig(all []sides, rep *Report) []Finding {
	if v.reader == nil {
		return nil
	}
	var out []Finding
	unreadable := 0
	for _, s := range all {
		c := s.change
		if c.Status == ChangeDeleted {
			continue
		}
		if !s.afterOK || (c.Status != ChangeAdded && !s.beforeOK) {
			unreadable++
			continue
		}
		rep.diff.analysedFiles++

		had := map[string]bool{}
		for _, w := range s.before.TableWrites {
			had[strings.ToLower(w.Table)+"\x00"+w.Symbol] = true
		}
		for _, w := range s.after.TableWrites {
			k := strings.ToLower(w.Table) + "\x00" + w.Symbol
			if had[k] {
				continue
			}
			had[k] = true
			conf := model.ConfidenceMedium
			if w.Certain {
				conf = model.ConfidenceHigh
			}
			who := w.Symbol
			if who == "" {
				who = "code at file level"
			}
			out = append(out, Finding{
				Kind:       KindNewTableWrite,
				Path:       c.Path,
				Symbol:     w.Symbol,
				Summary:    fmt.Sprintf("%s in %s now writes table %s.", who, c.Path, w.Table),
				Evidence:   fmt.Sprintf("%s:%d writes %s; the version before this change did not", c.Path, w.Line, w.Table),
				Confidence: conf,
				Standing:   StandingLead,
				Severity:   "medium",
			})
		}

		known := map[string]bool{}
		for _, k := range s.before.ConfigKeys {
			known[k.Name] = true
		}
		for _, k := range s.after.ConfigKeys {
			if known[k.Name] {
				continue
			}
			known[k.Name] = true
			out = append(out, Finding{
				Kind:       KindNewConfigKey,
				Path:       c.Path,
				Symbol:     k.Name,
				Summary:    fmt.Sprintf("%s now uses configuration key %s.", c.Path, k.Name),
				Evidence:   fmt.Sprintf("%s:%d names key %s; the version before this change did not (the value is never read)", c.Path, k.Line, k.Name),
				Confidence: model.ConfidenceHigh,
				Standing:   StandingLead,
				Severity:   "low",
			})
		}
	}
	if unreadable > 0 {
		rep.Unknowns = append(rep.Unknowns, fmt.Sprintf(
			"%d changed file(s) could not be read on both sides, so the tables they write and the configuration keys they use were not compared.",
			unreadable))
	}
	return out
}

// ------------------------------------------- D: policy and secret paths

// checkPolicyAndSecrets answers D: a declared policy rule broken in a
// changed file, and a changed path that holds credential material.
//
// A credential file (an env file, a private key, a keystore) in the change is
// a fact: it is observed from the path alone. An environment template is a
// lead, because its values are usually dummies and sometimes are not. A
// removed file is not reported. A policy violation is a fact only when the
// rule's severity is error and its relationship is proven at `exact`.
func (v *Verifier) checkPolicyAndSecrets(ctx context.Context, files []string, rep *Report) ([]Finding, error) {
	deleted := map[string]bool{}
	for _, c := range v.changes {
		if c.Status == ChangeDeleted {
			deleted[normalisePath(c.Path)] = true
		}
	}
	var out []Finding
	for _, p := range files {
		if deleted[p] {
			continue
		}
		switch {
		case security.IsSensitivePath(p):
			rep.diff.secretHits++
			out = append(out, Finding{
				Kind:       KindSecretPath,
				Path:       p,
				Summary:    fmt.Sprintf("%s holds credential material by its path, and it is in the change.", p),
				Evidence:   fmt.Sprintf("%s is an env file, private key, keystore or credentials file by name", p),
				Confidence: model.ConfidenceExact,
				Standing:   StandingFact,
				Severity:   "high",
			})
		case security.IsSecretBearingPath(p):
			rep.diff.secretHits++
			out = append(out, Finding{
				Kind:       KindSecretPath,
				Path:       p,
				Summary:    fmt.Sprintf("%s is an environment template or similar, and it is in the change: check it holds no real value.", p),
				Evidence:   fmt.Sprintf("%s belongs to the env, key or credentials family by name", p),
				Confidence: model.ConfidenceLow,
				Standing:   StandingLead,
				Severity:   "low",
			})
		}
	}

	if v.policy == nil {
		rep.Unknowns = append(rep.Unknowns,
			"No policy check was supplied, so no declared policy rule was evaluated against this change.")
		return out, nil
	}
	pr, err := v.policy.Check(ctx)
	if err != nil {
		return nil, fmt.Errorf("verify: policy check: %w", err)
	}
	rep.diff.policyAsked = len(pr.Evaluated) > 0
	rep.diff.rulesEvaluated = len(pr.Evaluated)
	rep.Unknowns = append(rep.Unknowns, pr.NotEvaluated...)
	if len(pr.Evaluated) == 0 && len(pr.NotEvaluated) == 0 {
		rep.Unknowns = append(rep.Unknowns,
			"The repository declares no policy rule, so there was none for this change to break.")
	}
	changed := map[string]bool{}
	for _, f := range files {
		changed[f] = true
	}
	preexisting := 0
	for _, pv := range pr.Violations {
		p := normalisePath(pv.Path)
		if !changed[p] {
			preexisting++
			continue
		}
		rep.diff.policyAttributed++
		standing := StandingLead
		if pv.Severity == "error" && pv.Confidence == model.ConfidenceExact {
			standing = StandingFact
		}
		sev := "medium"
		if pv.Severity == "error" {
			sev = "high"
		}
		out = append(out, Finding{
			Kind:       KindPolicyViolation,
			Path:       p,
			Summary:    fmt.Sprintf("%s breaks policy rule %s: %s", p, pv.RuleID, pv.Message),
			Evidence:   fmt.Sprintf("%s:%d — rule %s, severity %s, %s confidence", p, pv.Line, pv.RuleID, pv.Severity, defaultConfidence(string(pv.Confidence))),
			Confidence: pv.Confidence,
			Standing:   standing,
			Severity:   sev,
		})
	}
	if preexisting > 0 {
		rep.Excluded = append(rep.Excluded, Exclusion{
			Reason: "policy violations in files this change did not touch (pre-existing, or not located in a file; not attributed to this change)",
			Count:  preexisting,
		})
	}
	return out, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func joinBounded(items []string, n int) string {
	if len(items) <= n {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(items[:n], ", "), len(items)-n)
}

// checkDiff runs checks A to D.
func (v *Verifier) checkDiff(ctx context.Context, files []string, changed map[string]struct{}, rep *Report) ([]Finding, error) {
	rep.diff.readerSupplied = v.reader != nil
	rep.diff.graphSupplied = v.graph != nil
	var out []Finding
	if v.reader == nil {
		rep.Unknowns = append(rep.Unknowns,
			"No file contents were supplied, so signature changes, test reach, new table writes and new configuration keys were not checked.")
	} else {
		all, err := v.readSides(ctx)
		if err != nil {
			return nil, err
		}
		a, err := v.checkBrokenCallers(ctx, all, changed, rep)
		if err != nil {
			return nil, err
		}
		b, err := v.checkTestReach(ctx, all, rep)
		if err != nil {
			return nil, err
		}
		out = append(append(append(out, a...), b...), v.checkDataAndConfig(all, rep)...)
	}
	d, err := v.checkPolicyAndSecrets(ctx, files, rep)
	if err != nil {
		return nil, err
	}
	return append(out, d...), nil
}

// diffQuestions accounts for checks A to D, in that order.
func diffQuestions(rep Report, byKind map[Kind]int) []Question {
	d := rep.diff
	noContents := "No file contents were supplied, so this question could not be asked."

	a := Question{
		ID: QuestionBrokenCallers, Unit: "definitions compared before and after the change",
		Question: "Did a signature change or removal leave a caller in an untouched file?",
		Asked:    d.readerSupplied,
		Covered:  d.comparedDefinitions,
		Findings: byKind[KindBrokenCaller],
	}
	a.Answered = a.Asked && a.Covered > 0
	switch {
	case !a.Asked:
		a.Detail = noContents
	case !a.Answered:
		a.Detail = "No changed file had a definition readable on both sides, so no signature was compared."
	case !d.graphSupplied && d.signatureChanges > 0:
		a.Detail = fmt.Sprintf("%d definition(s) compared; %d signature(s) changed or were removed, and no index was supplied to find their callers.",
			a.Covered, d.signatureChanges)
	default:
		a.Detail = fmt.Sprintf("%d definition(s) compared; %d signature(s) changed or were removed.", a.Covered, d.signatureChanges)
	}

	b := Question{
		ID: QuestionTestReach, Unit: "changed definitions and edited tests",
		Question: "Does a test reach each changed definition, and each edited test reach one?",
		Asked:    d.readerSupplied,
		Covered:  d.reachChecked,
		Findings: byKind[KindUntestedChange] + byKind[KindUnreachedTest],
	}
	b.Answered = b.Asked && b.Covered > 0
	switch {
	case !b.Asked:
		b.Detail = noContents
	case !b.Answered:
		b.Detail = "No definition the change added or edited was readable on both sides."
	default:
		b.Detail = fmt.Sprintf("%d changed definition(s) and edited test(s) were checked.", b.Covered)
	}

	c := Question{
		ID: QuestionDataConfig, Unit: "changed files compared before and after",
		Question: "Does the change newly write a table, or use a new configuration key?",
		Asked:    d.readerSupplied,
		Covered:  d.analysedFiles,
		Findings: byKind[KindNewTableWrite] + byKind[KindNewConfigKey],
	}
	c.Answered = c.Asked && c.Covered > 0
	switch {
	case !c.Asked:
		c.Detail = noContents
	case !c.Answered:
		c.Detail = "No changed file was readable on both sides."
	default:
		c.Detail = fmt.Sprintf("%d changed file(s) were compared for table writes and configuration key names (names only).", c.Covered)
	}

	p := Question{
		ID: QuestionPolicySensitive, Unit: "policy violations and credential paths in the change",
		Question: "Does the change break a declared policy rule, or touch a credential file?",
		Asked:    true,
		Covered:  d.policyAttributed + d.secretHits,
		Findings: byKind[KindPolicyViolation] + byKind[KindSecretPath],
	}
	p.Answered = p.Covered > 0
	switch {
	case p.Answered:
		p.Detail = fmt.Sprintf("%d policy violation(s) in a changed file and %d credential path(s) in the change.",
			d.policyAttributed, d.secretHits)
	case d.policyAsked:
		p.Detail = fmt.Sprintf("%d policy rule(s) were evaluated and none was broken in a changed file; no changed path holds credential material. "+
			"That is a repository-level result, so it is not counted as having verified the change on its own.", d.rulesEvaluated)
	default:
		p.Detail = "No changed path holds credential material, and no policy rule was evaluated."
	}
	return []Question{a, b, c, p}
}
