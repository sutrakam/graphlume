package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/sutrakam/graphlume/internal/hookindex"
	"github.com/sutrakam/graphlume/internal/hookrouter"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/internal/sharedstore"
	"github.com/sutrakam/graphlume/internal/verify"
	"github.com/sutrakam/graphlume/pkg/model"
)

// After an edit, the post-tool hook says which callers it may have broken.
//
// The edited file is parsed once, from disk, and its definitions compared
// with the ones the index recorded for it: a definition whose parameter count
// or signature changed, or that is gone, and that the index says is called
// from another file at high or exact confidence, is named with those call
// sites. The comparison is verify's check A (verify.BrokenCallers), so the
// hook and 'graphlume verify' agree on what counts. Nothing is re-indexed.
//
// It also names the approved invariants about the file or about a definition
// the edit changed, and a lock an agent in another worktree holds on the file.

const (
	// editCallersShown is how many call sites are named per definition; the
	// rest are counted.
	editCallersShown = 10
	// editCallersRead bounds the calls read per definition.
	editCallersRead = 50
	// editCalleesShown is how many changed definitions are named.
	editCalleesShown = 5
	// editInvariantsShown is how many approved invariants are named.
	editInvariantsShown = 3
	// editLocksShown is how many locks of other worktrees are named.
	editLocksShown = 3
)

// editTool reports a tool that changes one file named by file_path.
func editTool(name string) bool {
	switch name {
	case "Edit", "Write", "MultiEdit":
		return true
	}
	return false
}

// editAnswer is the PostToolUse note for an edit that may have broken
// callers, nil for none. It fails open: any error, an unindexed or unparsed
// file, and the decide bound all leave the call as it was.
func editAnswer(ctx context.Context, root string, in hookrouter.PostInput) []byte {
	p, _ := in.ToolInput["file_path"].(string)
	if p == "" {
		return nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(cmpOr(in.CWD, root), p)
	}
	ctx, cancel := context.WithTimeout(ctx, preToolTimes(ctx).decide)
	defer cancel()
	ch := make(chan []byte, 1)
	go func() {
		var out []byte
		defer func() {
			if recover() != nil {
				out = nil
			}
			ch <- out
		}()
		out = brokenCallersNote(ctx, root, p)
	}()
	select {
	case out := <-ch:
		return out
	case <-ctx.Done():
		return nil
	}
}

// brokenCallersNote compares the file at p with its indexed version and
// encodes what it found, nil for nothing.
func brokenCallersNote(ctx context.Context, root, p string) []byte {
	ix, stop := openHookIndex(ctx, root)
	if ix == nil {
		return nil
	}
	defer stop()
	rel, stored, err := ix.Stored(ctx, p)
	if err != nil || rel == "" {
		return nil
	}
	src, _, err := security.ReadFileContained(root, rel, security.WithMaxBytes(hookindex.MaxFileBytes))
	if err != nil {
		return nil
	}
	var texts []string
	if text := locksText(ctx, root, rel); text != "" {
		texts = append(texts, text)
	}
	if before, after, touched, ok := editFacts(ctx, rel, stored, src); ok {
		broken, err := verify.BrokenCallers(ctx, rel, before, after,
			editGraph{ix: ix, rel: rel, defs: stored}, model.ConfidenceHigh)
		if err == nil && len(broken) > 0 {
			texts = append(texts, brokenCallersText(broken))
		}
		if len(touched) > 0 {
			if invs, err := ix.Invariants(ctx, rel, touched); err == nil && len(invs) > 0 {
				texts = append(texts, invariantsText(invs))
			}
		}
	}
	if len(texts) == 0 || ctx.Err() != nil {
		return nil
	}
	note := &hookrouter.PostOutput{Hook: hookrouter.PostSpecific{Event: hookrouter.PostEvent, Context: strings.Join(texts, "\n")}}
	out, err := note.Encode()
	if err != nil {
		return nil
	}
	return out
}

// locksText says which locks agents in other worktrees hold on the file; ""
// for none, or when they cannot be read.
func locksText(ctx context.Context, root, rel string) string {
	scope := sharedstore.LockScopeOf(root)
	live, err := sharedstore.LiveLocks(ctx, scope.Common, time.Now())
	if err != nil || len(live) == 0 {
		return ""
	}
	advice := sharedstore.LockAdvice(scope.Project(sharedstore.LocksElsewhere(live, scope.Worktree, scope.Paths([]string{rel}))), editLocksShown)
	if len(advice) == 0 {
		return ""
	}
	return "GraphLume: " + strings.Join(advice, " ")
}

// editFacts are the two versions of the file at rel: as the index recorded it
// and as src holds it now, parsed with the indexer's own parser. A file the
// parser does not take, or did not parse cleanly, is not compared.
//
// The index keeps a signature redacted, so the after side's is redacted the
// same way; and a declaration is compared only where both sides' signature
// hashes are known and differ, so a signature the index wrote differently
// from the parser never reads as a change. The parameter count is compared
// wherever both sides know it.
//
// touched names the definitions whose signature or body the edit changed, and
// those it added.
func editFacts(ctx context.Context, rel string, stored []model.Symbol, src []byte) (before, after verify.SourceFacts, touched []string, ok bool) {
	p := parse.NewRegistry().ForFile(rel)
	if p == nil || !parse.ExtractsDefinitions(p.Language()) {
		return before, after, nil, false
	}
	res, err := p.Parse(ctx, rel, src)
	if err != nil || res.Status != parse.StatusOK {
		return before, after, nil, false
	}
	key := func(kind model.EntityKind, name string) string { return string(kind) + "\x00" + name }
	byKey := map[string][]model.Symbol{}
	before.Parsed, after.Parsed = true, true
	for _, s := range stored {
		before.Definitions = append(before.Definitions, verify.Definition{
			Name: s.Name, Kind: string(s.Kind), Line: s.Range.Start.Line, Params: s.ParamCount})
		byKey[key(s.Kind, s.Name)] = append(byKey[key(s.Kind, s.Name)], s)
	}
	// Paired as verify pairs them: by kind and name, then in order.
	declOf := map[string][]string{}
	for _, s := range res.Symbols {
		d := verify.Definition{Name: s.Name, Kind: string(s.Kind), Line: s.Range.Start.Line, Params: s.ParamCount}
		k := key(s.Kind, s.Name)
		if olds := byKey[k]; len(olds) > 0 {
			old := olds[0]
			byKey[k] = olds[1:]
			var oldDecl string
			if old.SigHash != 0 && s.SigHash != 0 && old.SigHash != s.SigHash {
				oldDecl, d.Declaration = old.Signature, security.RedactSymbolText(s.Signature)
			}
			declOf[k] = append(declOf[k], oldDecl)
			if (old.SigHash != 0 && s.SigHash != 0 && old.SigHash != s.SigHash) || (old.BodyHash != 0 && s.BodyHash != 0 && old.BodyHash != s.BodyHash) {
				touched = append(touched, s.Name)
			}
		} else {
			touched = append(touched, s.Name)
		}
		after.Definitions = append(after.Definitions, d)
	}
	next := map[string]int{}
	for i := range before.Definitions {
		d := &before.Definitions[i]
		k := key(model.EntityKind(d.Kind), d.Name)
		if n := next[k]; n < len(declOf[k]) {
			d.Declaration = declOf[k][n]
			next[k] = n + 1
		}
	}
	return before, after, touched, true
}

// editGraph answers verify's caller question from the hook's index, for the
// edited file only.
type editGraph struct {
	ix   *hookindex.Index
	rel  string
	defs []model.Symbol
}

// Callers are the calls into the definition named name in the edited file.
// Two definitions of one name there (methods of two types) are not told
// apart by name, so their callers are left unresolved rather than mixed.
func (g editGraph) Callers(ctx context.Context, path, name string, floor model.Confidence) (verify.CallerSet, error) {
	var match []model.Symbol
	for _, d := range g.defs {
		if path == g.rel && d.Name == name && (d.Kind == model.KindFunction || d.Kind == model.KindMethod) {
			match = append(match, d)
		}
	}
	if len(match) != 1 {
		return verify.CallerSet{}, nil
	}
	cs, total, err := g.ix.CallersOf(ctx, match[0].ID, floor, editCallersRead)
	if err != nil {
		return verify.CallerSet{}, err
	}
	set := verify.CallerSet{Found: true, Truncated: total > editCallersRead}
	for _, c := range cs {
		set.Callers = append(set.Callers, verify.Caller{Name: c.Name, Path: c.Path, Line: c.Line, Confidence: model.Confidence(c.Confidence)})
	}
	return set, nil
}

func (editGraph) Tests(context.Context, string, string) (verify.TestSet, error) {
	return verify.TestSet{}, nil
}

func (editGraph) Upstream(context.Context, string, string, model.Confidence) ([]string, error) {
	return nil, nil
}

// brokenCallersText is the note: one line per changed definition, in the
// order verify found them.
func brokenCallersText(broken []verify.BrokenCaller) string {
	var order []string
	byCallee := map[string][]verify.BrokenCaller{}
	for _, b := range broken {
		if _, ok := byCallee[b.Callee]; !ok {
			order = append(order, b.Callee)
		}
		byCallee[b.Callee] = append(byCallee[b.Callee], b)
	}
	var lines []string
	for i, callee := range order {
		if i == editCalleesShown {
			lines = append(lines, fmt.Sprintf("GraphLume: %d more changed definitions have callers that may now be broken.", len(order)-i))
			break
		}
		bs := byCallee[callee]
		why := bs[0].Reason
		if bs[0].Removed {
			why = "it was removed or renamed"
		}
		var sites []string
		for _, b := range bs {
			sites = append(sites, fmt.Sprintf("%s:%d", editLine(b.Caller.Path, 200), b.Caller.Line))
		}
		list := strings.Join(sites, ", ")
		if len(sites) > editCallersShown {
			list = fmt.Sprintf("%s and %d more", strings.Join(sites[:editCallersShown], ", "), len(sites)-editCallersShown)
		}
		noun := "callers"
		if len(bs) == 1 {
			noun = "caller"
		}
		lines = append(lines, fmt.Sprintf("GraphLume: %d %s of %s may now be broken (%s): %s",
			len(bs), noun, editLine(callee, 120), editLine(why, 300), list))
	}
	return strings.Join(lines, "\n")
}

// invariantsText is the note on the approved invariants an edit is under: what
// people have said must hold there, before the next step builds on the edit.
func invariantsText(invs []registry.Invariant) string {
	var lines []string
	for i, inv := range invs {
		if i == editInvariantsShown {
			lines = append(lines, fmt.Sprintf("GraphLume: %d more approved invariants cover this code (graphlume invariant list --status approved).", len(invs)-i))
			break
		}
		line := fmt.Sprintf("GraphLume: an approved invariant covers this edit (%s, %s): %s", inv.Severity, editLine(inv.TargetKey, 200), editLine(inv.Title, 200))
		if body := editLine(inv.Body, 300); body != "" {
			line += ". " + body
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// editLine is s on one line, at most n bytes.
func editLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "") + "..."
	}
	return s
}
