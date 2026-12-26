// Package diffguard implements a pure-Go tree-sitter AST anti-slop diff engine.
//
// Instead of running fragile regexes over unified diffs, it parses the before
// (base) and after (head/working tree) versions of changed files into
// tree-sitter ASTs, aligns modified functions by qualified name, and runs
// structural queries for assertion erosion, test weakening, silent error
// swallowing, uncovered blast radius, and policy boundary violations.
package diffguard

import (
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	ts "github.com/odvcencio/gotreesitter"
	"github.com/odvcencio/gotreesitter/grammars"

	"github.com/sutrakam/graphlume/internal/grammarset"
)

// Rule IDs emitted by DiffGuard.
const (
	RuleAssertionErosion     = "AST001_ASSERTION_EROSION"
	RuleTestWeakening        = "AST002_TEST_WEAKENING"
	RuleSilentErrorSwallow   = "AST003_SILENT_ERROR_SWALLOWING"
	RuleUncoveredBlastRadius = "AST004_UNCOVERED_BLAST_RADIUS"
	RuleBoundaryViolation    = "AST005_BOUNDARY_VIOLATION"
	RuleSecretAdded          = "AST006_SECRET_ADDED" //nolint:gosec // G101: a rule id
	// RuleInvariantInScope is a reminder, not a violation: the change is to
	// code an approved invariant is about.
	RuleInvariantInScope = "AST007_INVARIANT_IN_SCOPE"

	SeverityWarn  = "warn"
	SeverityBlock = "block"
)

//go:embed queries/*.scm
var queryFS embed.FS

// Finding is a single structural anti-slop or boundary violation detected in a diff.
type Finding struct {
	RuleID    string `json:"rule_id"`
	Severity  string `json:"severity"` // "warn" | "block"
	FilePath  string `json:"file_path"`
	SymbolKey string `json:"symbol_key,omitempty"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
	BeforeCnt int    `json:"before_cnt,omitempty"`
	AfterCnt  int    `json:"after_cnt,omitempty"`
}

// DiffGuard compares before/after file contents using tree-sitter ASTs.
type DiffGuard interface {
	CheckFile(ctx context.Context, lang string, path string, baseContent, headContent []byte) ([]Finding, error)
}

// Engine is the default pure-Go tree-sitter implementation of DiffGuard.
type Engine struct {
	mu    sync.Mutex
	cache map[string]*compiledLang
	read  map[factsKey]*fileFacts
}

type compiledLang struct {
	lang  *ts.Language
	query *ts.Query
}

// NewEngine creates a new DiffGuard engine.
func NewEngine() *Engine {
	return &Engine{cache: make(map[string]*compiledLang)}
}

// DetectLanguage normalizes a language name or file path extension to a
// supported diffguard language key ("go", "python", "javascript", "typescript", "java").
func DetectLanguage(langOrPath string) string {
	l := strings.ToLower(strings.TrimSpace(langOrPath))
	switch l {
	case "go", "golang":
		return "go"
	case "py", "python":
		return "python"
	case "js", "javascript", "jsx":
		return "javascript"
	case "ts", "typescript", "tsx":
		return "typescript"
	case "java":
		return "java"
	}
	switch strings.ToLower(filepath.Ext(langOrPath)) {
	case ".go":
		return "go"
	case ".py":
		return "python"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".ts", ".tsx", ".mts", ".cts":
		return "typescript"
	case ".java":
		return "java"
	default:
		return ""
	}
}

func queryFileForLang(lang string) string {
	switch lang {
	case "go":
		return "queries/go.scm"
	case "python":
		return "queries/python.scm"
	case "javascript", "typescript":
		return "queries/javascript.scm"
	case "java":
		return "queries/java.scm"
	default:
		return ""
	}
}

func (e *Engine) getCompiled(lang string) (*compiledLang, error) {
	norm := DetectLanguage(lang)
	if norm == "" {
		return nil, fmt.Errorf("diffguard: unsupported language %q", lang)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if c, ok := e.cache[norm]; ok {
		return c, nil
	}
	qPath := queryFileForLang(norm)
	scmBytes, err := queryFS.ReadFile(qPath)
	if err != nil {
		return nil, fmt.Errorf("diffguard: read query %s: %w", qPath, err)
	}
	grammarName := norm
	blob := grammarset.BlobByName(grammarName)
	if len(blob) == 0 {
		return nil, fmt.Errorf("diffguard: no grammar blob for %q", grammarName)
	}
	tsLang, err := grammars.LoadLanguage(grammarName, blob)
	if err != nil {
		return nil, fmt.Errorf("diffguard: load grammar %q: %w", grammarName, err)
	}
	q, err := ts.NewQuery(string(scmBytes), tsLang)
	if err != nil {
		return nil, fmt.Errorf("diffguard: compile query %s: %w", qPath, err)
	}
	c := &compiledLang{lang: tsLang, query: q}
	e.cache[norm] = c
	return c, nil
}

type funcSpan struct {
	name      string
	startByte uint32
	endByte   uint32
	startLine int
	isTest    bool
	asserts   int
}

type fileFacts struct {
	funcs map[string]*funcSpan
	// texts are the hashes of the functions of each name, in file order.
	texts      map[string][][sha256.Size]byte
	weakenings []weakeningHit
	swallows   []swallowHit
	imports    []importHit
}

type weakeningHit struct {
	line   int
	kind   string
	detail string
}

type swallowHit struct {
	line   int
	symbol string
	detail string
}

type importHit struct {
	line int
	path string
}

// addText records the text of a function, its decorators included: taking
// @requires_auth off one changes what it does.
func (f *fileFacts) addText(name string, def *ts.Node, lang *ts.Language, src []byte) {
	if name == "" {
		return
	}
	start, end := def.StartByte(), def.EndByte()
	if p := def.Parent(); p != nil && p.Type(lang) == "decorated_definition" {
		start = p.StartByte()
	}
	for n := def.PrevSibling(); n != nil && n.Type(lang) == "decorator"; n = n.PrevSibling() {
		start = n.StartByte()
	}
	f.texts[name] = append(f.texts[name], sha256.Sum256(src[start:end]))
}

func (e *Engine) analyze(ctx context.Context, lang, filePath string, src []byte) (*fileFacts, error) {
	if len(src) == 0 {
		return &fileFacts{funcs: map[string]*funcSpan{}, texts: map[string][][sha256.Size]byte{}}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := e.getCompiled(lang)
	if err != nil {
		return nil, err
	}
	ps := ts.NewParser(c.lang)
	tree, err := ps.Parse(src)
	if err != nil {
		return nil, fmt.Errorf("diffguard: parse %s: %w", filePath, err)
	}
	defer tree.Release()

	facts := &fileFacts{funcs: make(map[string]*funcSpan), texts: make(map[string][][sha256.Size]byte)}
	matches := c.query.Execute(tree)

	// Pass 1: collect function spans so calls/swallows can be attributed to enclosing symbols.
	var spans []*funcSpan
	isTestFile := isTestFilePath(filePath)
	var javaTestNext bool

	for _, m := range matches {
		var funcNode, nameNode, changeNode, changeName *ts.Node
		var annName string
		for _, cap := range m.Captures {
			switch cap.Name {
			case "func.def":
				funcNode = cap.Node
			case "func.name":
				nameNode = cap.Node
			case "change.def":
				changeNode = cap.Node
			case "change.name":
				changeName = cap.Node
			case "ann.name":
				annName = strings.TrimSpace(cap.Node.Text(src))
			}
		}
		if annName == "Test" || annName == "ParameterizedTest" {
			javaTestNext = true
		}
		if changeNode != nil && changeName != nil {
			facts.addText(strings.TrimSpace(changeName.Text(src)), changeNode, c.lang, src)
		}
		if funcNode != nil && nameNode != nil {
			name := strings.TrimSpace(nameNode.Text(src))
			if name != "" {
				isTest := isTestFile || isTestFuncName(lang, name) || javaTestNext
				javaTestNext = false
				fs := &funcSpan{
					name:      name,
					startByte: funcNode.StartByte(),
					endByte:   funcNode.EndByte(),
					startLine: int(funcNode.StartPoint().Row) + 1,
					isTest:    isTest,
				}
				facts.funcs[name] = fs
				facts.addText(name, funcNode, c.lang, src)
				spans = append(spans, fs)
			}
		}
	}

	enclosingFunc := func(b uint32) *funcSpan {
		var best *funcSpan
		for _, sp := range spans {
			if b >= sp.startByte && b <= sp.endByte {
				if best == nil || (sp.endByte-sp.startByte) < (best.endByte-best.startByte) {
					best = sp
				}
			}
		}
		return best
	}

	// Pass 2: inspect calls, decorators, comments, error blocks, and imports.
	seenLines := make(map[string]bool)
	markOnce := func(key string) bool {
		if seenLines[key] {
			return false
		}
		seenLines[key] = true
		return true
	}

	for _, m := range matches {
		caps := make(map[string]*ts.Node, len(m.Captures))
		for _, cap := range m.Captures {
			caps[cap.Name] = cap.Node
		}

		if fnNode, ok := caps["call.fn"]; ok {
			callNode := caps["call.expr"]
			if callNode == nil {
				callNode = fnNode
			}
			fnText := strings.TrimSpace(fnNode.Text(src))
			callText := strings.TrimSpace(callNode.Text(src))
			line := int(callNode.StartPoint().Row) + 1
			if isAssertionCall(lang, fnText, callText) {
				if sp := enclosingFunc(callNode.StartByte()); sp != nil {
					sp.asserts++
				}
			}
			if isSkipCall(lang, fnText, callText) && markOnce(fmt.Sprintf("skip:%d:%s", line, fnText)) {
				facts.weakenings = append(facts.weakenings, weakeningHit{
					line: line, kind: "skip", detail: fnText,
				})
			}
		}

		if decNode, ok := caps["skip.decorator"]; ok {
			txt := strings.TrimSpace(decNode.Text(src))
			if strings.Contains(txt, "pytest.mark.skip") || strings.Contains(txt, "unittest.skip") {
				line := int(decNode.StartPoint().Row) + 1
				if markOnce(fmt.Sprintf("dec:%d", line)) {
					facts.weakenings = append(facts.weakenings, weakeningHit{
						line: line, kind: "skip", detail: txt,
					})
				}
			}
		}

		if annNode, ok := caps["ann.name"]; ok {
			txt := strings.TrimSpace(annNode.Text(src))
			if txt == "Disabled" || txt == "Ignore" {
				line := int(annNode.StartPoint().Row) + 1
				if markOnce(fmt.Sprintf("ann:%d", line)) {
					facts.weakenings = append(facts.weakenings, weakeningHit{
						line: line, kind: "skip", detail: "@" + txt,
					})
				}
			}
		}

		if cNode, ok := caps["comment"]; ok {
			txt := strings.TrimSpace(cNode.Text(src))
			if sup := detectSuppressionComment(txt); sup != "" {
				line := int(cNode.StartPoint().Row) + 1
				if markOnce(fmt.Sprintf("sup:%d:%s", line, sup)) {
					facts.weakenings = append(facts.weakenings, weakeningHit{
						line: line, kind: "suppression", detail: sup,
					})
				}
			}
		}

		if lhs, ok := caps["assign.lhs"]; ok {
			if strings.TrimSpace(lhs.Text(src)) == "_" {
				if callNode, ok2 := caps["assign.call"]; ok2 {
					callText := strings.TrimSpace(callNode.Text(src))
					line := int(callNode.StartPoint().Row) + 1
					if markOnce(fmt.Sprintf("discard:%d", line)) {
						sym := ""
						if sp := enclosingFunc(callNode.StartByte()); sp != nil {
							sym = sp.name
						}
						facts.swallows = append(facts.swallows, swallowHit{
							line: line, symbol: sym, detail: "_ = " + truncateOneLine(callText, 48),
						})
					}
				}
			}
		}

		if ifCond, ok := caps["if.cond"]; ok {
			if ifBody, ok2 := caps["if.body"]; ok2 {
				condTxt := strings.TrimSpace(ifCond.Text(src))
				bodyTxt := strings.TrimSpace(ifBody.Text(src))
				if isGoErrNotNilSwallow(condTxt, bodyTxt) {
					line := int(ifCond.StartPoint().Row) + 1
					if markOnce(fmt.Sprintf("goerr:%d", line)) {
						sym := ""
						if sp := enclosingFunc(ifCond.StartByte()); sp != nil {
							sym = sp.name
						}
						facts.swallows = append(facts.swallows, swallowHit{
							line: line, symbol: sym, detail: "if err != nil swallows error",
						})
					}
				}
			}
		}

		if catchBody, ok := caps["catch.body"]; ok {
			if isEmptyBlock(catchBody.Text(src)) {
				line := int(catchBody.StartPoint().Row) + 1
				if markOnce(fmt.Sprintf("catch:%d", line)) {
					sym := ""
					if sp := enclosingFunc(catchBody.StartByte()); sp != nil {
						sym = sp.name
					}
					facts.swallows = append(facts.swallows, swallowHit{
						line: line, symbol: sym, detail: "empty catch block",
					})
				}
			}
		}

		if exBody, ok := caps["except.body"]; ok {
			if isPythonPassOrEmpty(exBody.Text(src)) {
				line := int(exBody.StartPoint().Row) + 1
				if markOnce(fmt.Sprintf("except:%d", line)) {
					sym := ""
					if sp := enclosingFunc(exBody.StartByte()); sp != nil {
						sym = sp.name
					}
					facts.swallows = append(facts.swallows, swallowHit{
						line: line, symbol: sym, detail: "except block with pass",
					})
				}
			}
		}

		if impNode, ok := caps["import.path"]; ok {
			p := strings.Trim(strings.TrimSpace(impNode.Text(src)), `"'`)
			if p != "" {
				facts.imports = append(facts.imports, importHit{
					line: int(impNode.StartPoint().Row) + 1,
					path: p,
				})
			}
		}
		if impStmt, ok := caps["import.stmt"]; ok {
			txt := strings.TrimSpace(impStmt.Text(src))
			txt = strings.TrimSuffix(strings.TrimPrefix(txt, "import"), ";")
			txt = strings.TrimSpace(strings.TrimPrefix(txt, "static"))
			txt = strings.TrimSpace(txt)
			if txt != "" {
				facts.imports = append(facts.imports, importHit{
					line: int(impStmt.StartPoint().Row) + 1,
					path: txt,
				})
			}
		}
	}

	return facts, nil
}

// CheckFile compares baseContent against headContent for a single file and returns
// structural findings for AST001 (assertion erosion), AST002 (test weakening),
// and AST003 (silent error swallowing).
func (e *Engine) CheckFile(ctx context.Context, lang string, path string, baseContent, headContent []byte) ([]Finding, error) {
	norm := DetectLanguage(lang)
	if norm == "" {
		norm = DetectLanguage(path)
	}
	if norm == "" {
		return nil, nil // Unsupported extension is not an error for diff guard.
	}
	baseFacts, headFacts, err := e.bothFacts(ctx, norm, path, baseContent, headContent)
	if err != nil {
		return nil, err
	}

	var findings []Finding
	cleanPath := filepath.ToSlash(path)

	// AST001: Assertion Erosion — test function present in both base and head with fewer assertions.
	for name, bFunc := range baseFacts.funcs {
		if !bFunc.isTest || bFunc.asserts == 0 {
			continue
		}
		hFunc, ok := headFacts.funcs[name]
		if !ok {
			continue
		}
		if hFunc.asserts < bFunc.asserts {
			findings = append(findings, Finding{
				RuleID:    RuleAssertionErosion,
				Severity:  SeverityBlock,
				FilePath:  cleanPath,
				SymbolKey: cleanPath + "::" + name,
				Line:      hFunc.startLine,
				Message:   fmt.Sprintf("test %s reduced assertions from %d to %d", name, bFunc.asserts, hFunc.asserts),
				BeforeCnt: bFunc.asserts,
				AfterCnt:  hFunc.asserts,
			})
		}
	}

	// AST002: Test Weakening — newly added skip directives or linter suppression comments.
	baseWeak := make(map[string]int)
	for _, w := range baseFacts.weakenings {
		baseWeak[w.kind+":"+w.detail]++
	}
	for _, w := range headFacts.weakenings {
		key := w.kind + ":" + w.detail
		if baseWeak[key] > 0 {
			baseWeak[key]--
			continue
		}
		findings = append(findings, Finding{
			RuleID:   RuleTestWeakening,
			Severity: SeverityBlock,
			FilePath: cleanPath,
			Line:     w.line,
			Message:  fmt.Sprintf("added %s directive (%s)", w.kind, w.detail),
		})
	}

	// AST003: Silent Error Swallowing — newly added empty catch, except: pass, or discarded errors.
	baseSwallow := make(map[string]int)
	for _, s := range baseFacts.swallows {
		baseSwallow[s.symbol+":"+s.detail]++
	}
	for _, s := range headFacts.swallows {
		key := s.symbol + ":" + s.detail
		if baseSwallow[key] > 0 {
			baseSwallow[key]--
			continue
		}
		symKey := ""
		if s.symbol != "" {
			symKey = cleanPath + "::" + s.symbol
		}
		findings = append(findings, Finding{
			RuleID:    RuleSilentErrorSwallow,
			Severity:  SeverityBlock,
			FilePath:  cleanPath,
			SymbolKey: symKey,
			Line:      s.line,
			Message:   s.detail,
		})
	}

	sortFindings(findings)
	return findings, nil
}

// SymbolBlast describes a modified symbol's call-graph fan-in and linked test paths.
type SymbolBlast struct {
	FilePath        string
	SymbolKey       string
	Line            int
	InDegree        int
	LinkedTestFiles []string
}

// CheckBlastRadius flags high-centrality modified symbols (in_degree >= threshold)
// when zero linked test files were modified in the diff (AST004).
func CheckBlastRadius(modified []SymbolBlast, modifiedFiles map[string]bool, threshold int) []Finding {
	if threshold <= 0 {
		threshold = 5
	}
	var out []Finding
	for _, m := range modified {
		if m.InDegree < threshold || isTestFilePath(m.FilePath) {
			continue
		}
		testTouched := false
		for _, tf := range m.LinkedTestFiles {
			if modifiedFiles[filepath.ToSlash(tf)] {
				testTouched = true
				break
			}
		}
		if !testTouched {
			out = append(out, Finding{
				RuleID:    RuleUncoveredBlastRadius,
				Severity:  SeverityWarn,
				FilePath:  filepath.ToSlash(m.FilePath),
				SymbolKey: m.SymbolKey,
				Line:      m.Line,
				Message:   fmt.Sprintf("modified symbol has %d callers (>= %d) and 0 linked test files were modified", m.InDegree, threshold),
				BeforeCnt: m.InDegree,
			})
		}
	}
	sortFindings(out)
	return out
}

// BoundaryRule forbids files matching FromPrefix from importing paths matching ForbidImport.
type BoundaryRule struct {
	Name         string
	FromPrefix   string
	ForbidImport string
}

// CheckBoundary diffs outgoing import edges between baseContent and headContent
// against policy boundary rules (AST005).
func (e *Engine) CheckBoundary(ctx context.Context, lang, path string, baseContent, headContent []byte, rules []BoundaryRule) ([]Finding, error) {
	if len(rules) == 0 {
		return nil, nil
	}
	cleanPath := filepath.ToSlash(path)
	var active []BoundaryRule
	for _, r := range rules {
		if r.FromPrefix == "" || strings.HasPrefix(cleanPath, strings.TrimSuffix(r.FromPrefix, "*")) {
			active = append(active, r)
		}
	}
	if len(active) == 0 {
		return nil, nil
	}
	norm := DetectLanguage(lang)
	if norm == "" {
		norm = DetectLanguage(path)
	}
	if norm == "" {
		return nil, nil
	}
	baseFacts, headFacts, err := e.bothFacts(ctx, norm, path, baseContent, headContent)
	if err != nil {
		return nil, err
	}

	baseImports := make(map[string]bool)
	for _, imp := range baseFacts.imports {
		baseImports[imp.path] = true
	}

	var out []Finding
	for _, imp := range headFacts.imports {
		if baseImports[imp.path] {
			continue
		}
		for _, r := range active {
			pat := strings.TrimSuffix(r.ForbidImport, "*")
			if strings.Contains(imp.path, pat) {
				out = append(out, Finding{
					RuleID:   RuleBoundaryViolation,
					Severity: SeverityBlock,
					FilePath: cleanPath,
					Line:     imp.line,
					Message:  fmt.Sprintf("forbidden import %q violates boundary rule %q (%s -> %s)", imp.path, r.Name, r.FromPrefix, r.ForbidImport),
				})
			}
		}
	}
	sortFindings(out)
	return out, nil
}

func sortFindings(f []Finding) {
	sort.Slice(f, func(i, j int) bool {
		if f[i].FilePath != f[j].FilePath {
			return f[i].FilePath < f[j].FilePath
		}
		if f[i].Line != f[j].Line {
			return f[i].Line < f[j].Line
		}
		return f[i].RuleID < f[j].RuleID
	})
}

func isTestFilePath(p string) bool {
	low := strings.ToLower(filepath.ToSlash(p))
	base := filepath.Base(low)
	return strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") ||
		strings.HasSuffix(base, "_test.py") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		strings.HasSuffix(base, "test.java")
}

func isTestFuncName(lang, name string) bool {
	switch lang {
	case "go":
		return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Benchmark")
	case "python":
		return strings.HasPrefix(name, "test_")
	case "java":
		return strings.HasPrefix(name, "test")
	default:
		return false
	}
}

func isAssertionCall(lang, fnText, callText string) bool {
	low := strings.ToLower(fnText)
	switch lang {
	case "go":
		return strings.HasPrefix(low, "assert.") ||
			strings.HasPrefix(low, "require.") ||
			strings.HasPrefix(low, "t.fatal") ||
			strings.HasPrefix(low, "t.error") ||
			strings.HasPrefix(low, "t.fail")
	case "python":
		return strings.Contains(low, "assert") || strings.HasPrefix(low, "pytest.raises")
	case "javascript", "typescript":
		if low == "it" || low == "test" {
			return false
		}
		return strings.HasPrefix(low, "expect") ||
			strings.HasPrefix(low, "assert") ||
			strings.Contains(strings.ToLower(callText), ".tobe(") ||
			strings.Contains(strings.ToLower(callText), ".toequal(")
	case "java":
		return strings.HasPrefix(low, "assert")
	}
	return false
}

func isSkipCall(lang, fnText, _ string) bool {
	low := strings.ToLower(fnText)
	switch lang {
	case "go":
		return low == "t.skip" || low == "t.skipnow" || low == "t.skipf"
	case "python":
		return low == "pytest.skip" || strings.HasSuffix(low, ".skip")
	case "javascript", "typescript":
		return low == "it.skip" || low == "test.skip" || low == "describe.skip"
	}
	return false
}

func detectSuppressionComment(txt string) string {
	for _, marker := range []string{"//nolint", "@ts-ignore", "@ts-nocheck", "@ts-expect-error", "# type: ignore", "# noqa"} {
		if strings.Contains(txt, marker) {
			return marker
		}
	}
	return ""
}

func isGoErrNotNilSwallow(cond, body string) bool {
	normCond := strings.Join(strings.Fields(cond), " ")
	if normCond != "err != nil" && normCond != "nil != err" {
		return false
	}
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(body), "{"), "}"))
	if inner == "" {
		return true
	}
	return inner == "return nil" || inner == "return"
}

func isEmptyBlock(body string) bool {
	inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(body), "{"), "}"))
	return inner == ""
}

func isPythonPassOrEmpty(body string) bool {
	inner := strings.TrimSpace(body)
	return inner == "" || inner == "pass" || inner == "..."
}

func truncateOneLine(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}
