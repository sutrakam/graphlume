package pipeline

import (
	"bytes"
	"context"
	"go/scanner"
	gotoken "go/token"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/analyze/api"
	"github.com/sutrakam/graphlume/internal/analyze/events"
	"github.com/sutrakam/graphlume/internal/analyze/infra"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// # Go edits that change only comments
//
// Replacing a file drops its definitions, and with them every edge into them,
// so one comment added to a file the repository leans on resolved four
// thousand files again and type-checked the module: 95 s of CPU to end where it
// began. An edit that leaves every token as it was cannot change what any
// reference means or what the type checker says; only line numbers and comment
// text move. Such a file keeps its rows, and the rows follow the text.
//
// Three things are compared, and any difference sends the file the usual way:
//
//  1. The two texts as the Go scanner reads them: the same tokens in the same
//     columns, and lines that moved whole. A comment the toolchain acts on (a
//     directive, a build constraint, a cgo preamble, the generated-code header)
//     counts as code.
//  2. What this build extracts from the two texts, with the lines of the first
//     mapped to the second. The stored text and the extractor's version say
//     that the rows are what it extracts from the first.
//  3. What the passes that read Go source text across files would read in it:
//     nothing, before or after.

// applyCommentEdits brings every modified Go file whose edit changed only
// comments up to date and returns changes without those files, and how many
// there were.
func applyCommentEdits(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker, parsers parse.Registry,
	changes []FileChange, engine Engine) ([]FileChange, int64, error) {
	var done map[string]bool
	for _, ch := range changes {
		if ch.Kind != ChangeModified || path.Ext(ch.Path) != ".go" || ch.SkipReason != "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return changes, 0, err
		}
		edit, ok, err := readCommentEdit(ctx, reg, runID, walker, parsers, ch.Path, engine)
		if err != nil {
			return changes, 0, err
		}
		if !ok {
			continue
		}
		if ok, err = reg.ApplyCommentEdit(ctx, runID, edit); err != nil {
			return changes, 0, err
		}
		if !ok {
			continue
		}
		if done == nil {
			done = map[string]bool{}
		}
		done[ch.Path] = true
		if t := selectionTraceFrom(ctx); t != nil {
			t.note("comments", ch.Path)
		}
	}
	if len(done) == 0 {
		return changes, 0, nil
	}
	return slices.DeleteFunc(slices.Clone(changes), func(ch FileChange) bool { return done[ch.Path] }), int64(len(done)), nil
}

// readCommentEdit compares a modified Go file with the text the index holds
// for it. ok is false when the edit is anything but a change of comments, or
// when that cannot be told: a file that cannot be read is one of those, for the
// pass to meet in its own way.
func readCommentEdit(ctx context.Context, reg *registry.Registry, runID int64, walker *fs.Walker, parsers parse.Registry,
	rel string, engine Engine) (e registry.CommentEdit, ok bool, err error) {
	oldText, held, err := reg.FileText(ctx, runID, rel)
	if err != nil || !held {
		return e, false, err
	}
	src, rerr := readRegular(walker.Root(), rel, walker.MaxFileSize())
	if rerr != nil {
		return e, false, nil //nolint:nilerr // the pass reads the file itself and reports what it finds
	}
	old := []byte(oldText)
	lines, same := sameGoCode(old, src)
	if !same || !unreadAcrossFiles(oldText) || !unreadAcrossFiles(string(src)) ||
		!reflect.DeepEqual(events.FileConstants(oldText), events.FileConstants(string(src))) {
		return e, false, nil
	}
	now, perr := reindexOne(ctx, walker, parsers, rel, "")
	if perr != nil || !bytes.Equal(now.Content, src) || now.File.ParseStatus != string(parse.StatusOK) ||
		now.File.ParseError != "" || now.File.Language != "go" || now.ClockLimit != 0 || now.HasInfra || infra.Candidate(rel) {
		return e, false, nil //nolint:nilerr // as above
	}
	if text, _ := security.RedactFile(rel, string(src)); text != string(src) {
		// The stored text of such a file is not its text, so the next edit
		// could not be compared either.
		return e, false, nil
	}
	was, ok := factsFrom(ctx, walker, parsers, now, old)
	if !ok || !sameFacts(was, now, lines) {
		return e, false, nil
	}
	wasSyms, nowSyms := goFileSymbols(was), goFileSymbols(now)
	if len(wasSyms) != len(nowSyms) {
		return e, false, nil
	}
	if engine.V2() && fileHashesOf(was, wasSyms) != fileHashesOf(now, nowSyms) {
		return e, false, nil
	}
	_, oldHash := contentSum(old)
	e = registry.CommentEdit{File: now.File, OldHash: oldHash, Lines: lines, Symbols: nowSyms, Content: string(src),
		OldLines: make([]int, len(nowSyms)), DocChanged: make([]bool, len(nowSyms)), BodyChanged: make([]bool, len(nowSyms))}
	for i := range nowSyms {
		e.OldLines[i] = wasSyms[i].Range.Start.Line
		e.DocChanged[i] = wasSyms[i].Doc != nowSyms[i].Doc
		e.BodyChanged[i] = wasSyms[i].BodyHash != nowSyms[i].BodyHash
	}
	return e, true, nil
}

// goFileSymbols is a file's definitions as Incremental writes them.
func goFileSymbols(f FileFacts) []model.Symbol {
	symbols := append(append([]model.Symbol(nil), f.Symbols...), f.Analysis.Symbols...)
	resolveFQNs(f.File.Path, symbols)
	symbols, _ = collapseDuplicateDeclarations(symbols)
	return symbols
}

// fileHashesOf is what engine v2 records for a file.
func fileHashesOf(f FileFacts, symbols []model.Symbol) registry.FileHashes {
	return withFamilies(registry.FileHashes{Summary: SummaryHash(f.File.Language, symbols, registryImports(f), f.References)}, f, symbols)
}

// factsFrom is what reindexOne would have read from src in place of the
// text now was read from. ok is false when src does not parse cleanly.
func factsFrom(ctx context.Context, walker *fs.Walker, parsers parse.Registry, now FileFacts, src []byte) (FileFacts, bool) {
	p := parsers.ForLanguage(now.File.Language)
	if p == nil {
		return FileFacts{}, false
	}
	rel := now.File.Path
	res, err := p.Parse(ctx, rel, src)
	if err != nil || res.Status != parse.StatusOK || res.Err != nil || res.ClockLimit != 0 {
		return FileFacts{}, false
	}
	was := FileFacts{File: now.File, Marked: now.Marked, Content: src,
		Symbols: res.Symbols, References: res.References, Imports: res.Imports,
		Analysis: analyze.File(rel, src, res.Symbols)}
	was.Calls = analyze.AttributeCalls(rel, api.ExtractCalls(rel, src), res.Symbols)
	applyCapture(walker, &was)
	return was, true
}

// unreadAcrossFiles reports whether the passes that read Go source text to
// link files (router mounts, route guards, gRPC interceptors, constant topics)
// find nothing in it. They match text, and a comment could be what they match.
func unreadAcrossFiles(src string) bool {
	if strings.Contains(src, "Interceptor") || len(events.GoQualifiedTopicSites(src)) > 0 {
		return false
	}
	routers := api.GoRouters([]byte(src))
	if len(routers.Routes) > 0 {
		return false
	}
	for _, fn := range routers.Funcs {
		if fn.Param != "" || fn.Returns != "" || len(fn.Calls) > 0 {
			return false
		}
	}
	return true
}

// goActedOn matches a comment the toolchain, or this program, reads as more
// than prose: //go:build and the other directives (tool:verb), //line, //export
// and the header of a generated file.
var goActedOn = regexp.MustCompile(`^(?://[a-z0-9]+:[a-z0-9]|/[/*]line |//export |//extern |// Code generated )`)

type goToken struct {
	tok       gotoken.Token
	lit       string
	line, col int
	last      int // the line the token ends on
}

// goTokens is src as the Go scanner reads it, with the comments goActedOn
// matches kept in place. ok is false for a text the comparison does not judge:
// one that does not scan, one that uses cgo (its preamble is a comment), and
// one with an old-style build constraint, which holds or not by the blank
// lines around it. header is the comments before the package clause.
func goTokens(src []byte) (toks []goToken, header string, ok bool) {
	fset := gotoken.NewFileSet()
	file := fset.AddFile("", -1, len(src))
	failed := false
	var s scanner.Scanner
	s.Init(file, src, func(gotoken.Position, string) { failed = true }, scanner.ScanComments)
	constrained, started := false, false
	for {
		pos, tok, lit := s.Scan()
		if tok == gotoken.EOF {
			break
		}
		if tok == gotoken.COMMENT {
			if strings.Contains(lit, "+build") {
				return nil, "", false
			}
			if !started {
				header += lit + "\n"
				constrained = constrained || strings.HasPrefix(lit, "//go:build")
			}
			if !goActedOn.MatchString(lit) {
				continue
			}
		} else {
			started = true
		}
		if tok == gotoken.STRING && lit == `"C"` {
			return nil, "", false
		}
		if tok == gotoken.SEMICOLON && lit == "\n" {
			// Put in by the scanner at the end of the line, wherever a
			// comment leaves that.
			toks = append(toks, goToken{tok: tok, lit: lit})
			continue
		}
		at := file.PositionFor(pos, false)
		t := goToken{tok: tok, lit: lit, line: at.Line, col: at.Column, last: at.Line}
		if tok == gotoken.STRING && strings.HasPrefix(lit, "`") {
			// Counted in the source: the scanner drops carriage returns.
			end := bytes.IndexByte(src[at.Offset+1:], '`')
			t.last += bytes.Count(src[at.Offset:at.Offset+1+end], []byte("\n"))
		}
		toks = append(toks, t)
	}
	if !constrained {
		header = ""
	}
	return toks, header, !failed
}

// sameGoCode compares two texts of a Go file token by gotoken. When they hold
// the same code in the same columns, it returns where each line of code went;
// a line whose tokens did not all go to one line, or two lines that became one,
// make them different.
func sameGoCode(old, cur []byte) (lines map[int]int, same bool) {
	a, headA, okA := goTokens(old)
	b, headB, okB := goTokens(cur)
	if !okA || !okB || len(a) != len(b) || headA != headB {
		return nil, false
	}
	lines = map[int]int{}
	from := map[int]int{}
	for i, x := range a {
		y := b[i]
		if x.tok != y.tok || x.lit != y.lit || x.col != y.col || x.last-x.line != y.last-y.line {
			return nil, false
		}
		if x.line == 0 {
			continue
		}
		for l := x.line; l <= x.last; l++ {
			n := y.line + l - x.line
			if was, seen := lines[l]; seen && was != n {
				return nil, false
			}
			if was, seen := from[n]; seen && was != l {
				return nil, false
			}
			lines[l], from[n] = n, l
		}
	}
	return lines, true
}

// sameFacts reports whether two extractions are equal once the lines of the
// first are mapped, leaving out what a comment is stored as: a symbol's
// documentation and the hash of its body.
func sameFacts(was, now FileFacts, lines map[int]int) bool {
	was.Content, now.Content = nil, nil
	if len(generatedRows(was.Analysis.Generated))+len(generatedRows(now.Analysis.Generated)) > 0 {
		return false // where the header stands is a row of its own
	}
	for _, imps := range [][]parse.Import{was.Imports, now.Imports} {
		for _, imp := range imps {
			if len(imp.Scopes) > 0 {
				return false // stored as text, with lines in it
			}
		}
	}
	return sameValue(reflect.ValueOf(was), reflect.ValueOf(now), "", lines)
}

var symbolType = reflect.TypeOf(model.Symbol{})

// sameValue is reflect.DeepEqual but for integers in a field named for a line,
// which are equal when lines takes the first to the second.
func sameValue(a, b reflect.Value, field string, lines map[int]int) bool {
	if a.Kind() != b.Kind() || a.Type() != b.Type() {
		return false
	}
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			name := a.Type().Field(i).Name
			if a.Type() == symbolType && (name == "Doc" || name == "BodyHash") {
				continue
			}
			if !sameValue(a.Field(i), b.Field(i), name, lines) {
				return false
			}
		}
		return true
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			return false
		}
		for i := range a.Len() {
			if !sameValue(a.Index(i), b.Index(i), field, lines) {
				return false
			}
		}
		return true
	case reflect.Map:
		if a.Len() != b.Len() {
			return false
		}
		for _, k := range a.MapKeys() {
			v := b.MapIndex(k)
			if !v.IsValid() || !sameValue(a.MapIndex(k), v, "", lines) {
				return false
			}
		}
		return true
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() {
			return a.IsNil() && b.IsNil()
		}
		return sameValue(a.Elem(), b.Elem(), field, lines)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if a.Int() != 0 && strings.HasSuffix(field, "Line") {
			to, ok := lines[int(a.Int())]
			return ok && int64(to) == b.Int()
		}
		return a.Int() == b.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return a.Uint() == b.Uint()
	case reflect.Float32, reflect.Float64:
		return a.Float() == b.Float()
	case reflect.String:
		return a.String() == b.String()
	case reflect.Bool:
		return a.Bool() == b.Bool()
	default:
		return false // a function or a channel: not a value to compare
	}
}
