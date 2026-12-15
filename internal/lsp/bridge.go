package lsp

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"time"

	afs "github.com/sutrakam/graphlume/internal/acquire/fs"
	"github.com/sutrakam/graphlume/internal/indexer"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/attrib"
	"github.com/sutrakam/graphlume/internal/security"
	"github.com/sutrakam/graphlume/pkg/model"
)

// BridgeOptions configures RunLSPBridge.
type BridgeOptions struct {
	// Root is the repository root on disk.
	Root string
	// Language limits the run to a single language when non-empty.
	Language indexer.Language
	// Timeout bounds the LSP session per language.
	Timeout time.Duration
	// Logger receives audit and debug events.
	Logger *slog.Logger
	// MaxQueries limits definitions queried per run to prevent unbounded latency.
	MaxQueries int
	// AllowRepoBuild authorises servers that run code the repository chooses
	// (see serverRunsRepoCode).
	AllowRepoBuild bool
	// Restrictions are the configuration's tighten-only limits. A layer
	// that sets allow_repo_build: false beats AllowRepoBuild here as well as
	// on the command line, so a caller that skipped that clamp still starts
	// no such server.
	Restrictions security.Restrictions
	// PassEnv is config indexers.pass_env: variables passed to every server
	// beyond childenv's allow-list.
	PassEnv []string
}

// BridgeStep records what happened for one language's LSP bridge run.
type BridgeStep struct {
	Language      string
	Server        string
	Binary        string
	Ran           bool
	SkippedReason string
	Queried       int
	Resolved      int
	// Mapped counts answers that would have been exact but an endpoint was
	// found by a heuristic mapping onto this index, so they were stored high.
	Mapped        int
	EdgesUpgraded int
	EdgesInserted int
	Duration      time.Duration
	Err           error
}

// BridgeOutcome records the overall result of the LSP bridge pass.
type BridgeOutcome struct {
	Steps []BridgeStep
	Note  string
	Err   error
}

// TotalUpgraded returns the count of heuristic edges raised to exact.
func (o BridgeOutcome) TotalUpgraded() int {
	n := 0
	for _, s := range o.Steps {
		n += s.EdgesUpgraded
	}
	return n
}

// TotalInserted returns the count of new compiler edges added.
func (o BridgeOutcome) TotalInserted() int {
	n := 0
	for _, s := range o.Steps {
		n += s.EdgesInserted
	}
	return n
}

// RunLSPBridge runs language server protocol resolution for the indexed files.
// It queries the compiler daemon (e.g. clangd, rust-analyzer, gopls) directly
// and upgrades matched heuristic edges: to model.ConfidenceExact only when a
// type-checking server answered once and both endpoints are the ones it named
// (see answerTrust and provenOnlyIfDirect).
func RunLSPBridge(ctx context.Context, reg *registry.Registry, runID int64, opts BridgeOptions) BridgeOutcome {
	var out BridgeOutcome
	if opts.Timeout <= 0 {
		opts.Timeout = 45 * time.Second
	}
	if opts.MaxQueries <= 0 {
		opts.MaxQueries = 1000
	}

	if realRoot, err := filepath.EvalSymlinks(opts.Root); err == nil {
		opts.Root = realRoot
	}

	files, err := reg.Files(ctx, runID)
	if err != nil {
		out.Err = fmt.Errorf("lsp bridge: read files: %w", err)
		return out
	}

	// Group valid files by language
	filesByLang := make(map[indexer.Language][]model.File)
	for _, f := range files {
		if f.ParseStatus == "failed" || f.ParseStatus == "skipped" {
			continue
		}
		lang := mapFileLanguage(f.Language)
		if lang != "" {
			filesByLang[lang] = append(filesByLang[lang], f)
		}
	}

	if len(filesByLang) == 0 {
		out.Note = "no supported language files indexed"
		return out
	}

	// Load symbols to map definition locations back to symbol IDs
	syms, err := reg.Symbols(ctx, runID)
	if err != nil {
		out.Err = fmt.Errorf("lsp bridge: read symbols: %w", err)
		return out
	}
	symIndex := buildSymbolIndex(syms, files)

	allowBuild := opts.Restrictions.PermitRepoBuild(opts.AllowRepoBuild)
	refusal := "requires --allow-repo-build"
	if opts.AllowRepoBuild && !allowBuild {
		refusal = fmt.Sprintf("%s sets %s: false", opts.Restrictions.RepoBuildForbiddenBy, security.KeyAllowRepoBuild)
	}

	// Process each language present in deterministic sorted order
	var langs []indexer.Language
	for lang := range filesByLang {
		langs = append(langs, lang)
	}
	sort.Slice(langs, func(i, j int) bool { return string(langs[i]) < string(langs[j]) })

	for _, lang := range langs {
		langFiles := filesByLang[lang]
		if opts.Language != "" && lang != opts.Language {
			continue
		}

		step := BridgeStep{
			Language: string(lang),
		}

		// Security gate: a server that runs code the repository chooses
		// starts only with --allow-repo-build, and never under a restriction
		// forbidding repository builds.
		if !allowBuild && requiresRepoBuild(lang) {
			step.SkippedReason = refusal
			out.Steps = append(out.Steps, step)
			continue
		}

		spec, binPath, found, gated := probePermitted(lang, allowBuild)
		if !found {
			step.SkippedReason = fmt.Sprintf("no language server found for %s", lang)
			if gated {
				step.SkippedReason = refusal
			}
			out.Steps = append(out.Steps, step)
			continue
		}

		step.Server = spec.Name
		step.Binary = binPath
		start := time.Now()

		stepErr := runLanguageSession(ctx, reg, runID, opts, spec, binPath, langFiles, symIndex, &step)
		step.Duration = time.Since(start)
		step.Err = stepErr
		out.Steps = append(out.Steps, step)
	}

	return out
}

// serverEnv is the environment a language server runs with on top of the
// inherited one. gopls would otherwise download the toolchain a go.mod names
// and could update go.mod and go.sum; both are the repository deciding what
// runs or changes on this machine. rust-analyzer, through rustup, would
// likewise install the toolchain a rust-toolchain file names, and cargo would
// fetch crates.
func serverEnv(lang indexer.Language) []string {
	switch lang {
	case indexer.LangGo:
		return []string{"GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly", "GOPROXY=off"}
	case indexer.LangRust:
		return []string{"RUSTUP_AUTO_INSTALL=0", "CARGO_NET_OFFLINE=true"}
	}
	return nil
}

// childKind names the childenv kind of a language's server.
func childKind(lang indexer.Language) string {
	switch lang {
	case indexer.LangGo:
		return "go"
	case indexer.LangRust:
		return "rust"
	case indexer.LangPython:
		return "python"
	case indexer.LangTypeScript:
		return "node"
	case indexer.LangJava:
		return "java"
	case indexer.LangCSharp:
		return "dotnet"
	case indexer.LangRuby:
		return "ruby"
	case indexer.LangCPP:
		return "clang"
	}
	return string(lang)
}

// serverRunsRepoCode reports whether starting spec in a repository runs code
// the repository chooses, so that it needs --allow-repo-build:
//
//   - clangd/ccls: compile_commands.json names the compiler driver and flags;
//   - rust-analyzer: build scripts and proc macros;
//   - jdtls: Maven or Gradle builds;
//   - csharp-ls/OmniSharp: MSBuild targets and NuGet restore;
//   - typescript-language-server: tsserver loads the plugins tsconfig.json
//     names from node_modules;
//   - pyright/pylsp/jedi: plugins and the project's environment;
//   - ruby-lsp: runs Bundler on the project's Gemfile (Ruby code) and
//     requires add-ons from the bundle; solargraph likewise loads the
//     Gemfile through Bundler and requires the plugins .solargraph.yml names;
//   - phpactor: includes the project's Composer autoloader
//     (vendor/autoload.php, which runs every autoload "files" entry) and
//     reads a project .phpactor.json that can enable extensions running
//     configured binaries.
//
// Not listed: gopls, which runs with serverEnv's settings so that go.mod can
// neither choose a toolchain nor fetch modules, and intelephense, which only
// parses PHP and reads composer.json as data.
func serverRunsRepoCode(spec ServerSpec) bool {
	switch spec.Name {
	case "gopls", "intelephense":
		return false
	default:
		return true
	}
}

// requiresRepoBuild reports whether every server the bridge knows for lang
// runs repository code, so that without consent there is nothing to probe.
func requiresRepoBuild(lang indexer.Language) bool {
	specs := candidateServers[lang]
	if len(specs) == 0 {
		return false
	}
	for _, spec := range specs {
		if !serverRunsRepoCode(spec) {
			return false
		}
	}
	return true
}

// probePermitted is ProbeServer limited to the servers allowBuild permits:
// the first one installed. gated reports that a server was installed but
// passed over for want of consent.
func probePermitted(lang indexer.Language, allowBuild bool) (spec ServerSpec, path string, found, gated bool) {
	for _, s := range candidateServers[lang] {
		p, ok := FindBinary(s.Binary)
		if !ok {
			continue
		}
		if !allowBuild && serverRunsRepoCode(s) {
			gated = true
			continue
		}
		return s, p, true, gated
	}
	return ServerSpec{}, "", false, gated
}

// answerTrust is how far one answer from spec can be trusted before mapping:
// exact, from the compiler, only for a server whose answer is a type
// checker's. Python servers, Ruby and PHP servers, and tsserver on
// JavaScript (no declared types, so its answer is inference) answer from
// names and inferred types. js is whether either end of the edge is in a
// JavaScript file.
func answerTrust(spec ServerSpec, js bool) (model.Confidence, model.SourceType) {
	switch spec.Language {
	case indexer.LangPython:
		if spec.Name == "pyright" {
			return model.ConfidenceHigh, model.SourceSourceCode
		}
		return model.ConfidenceMedium, model.SourceInferred
	case indexer.LangRuby, langPHP:
		return model.ConfidenceHigh, model.SourceInferred
	case indexer.LangTypeScript:
		if js {
			return model.ConfidenceHigh, model.SourceInferred
		}
	}
	return model.ConfidenceExact, model.SourceCompiler
}

// isJavaScript reports a file tsserver reads as JavaScript rather than
// checked TypeScript.
func isJavaScript(path, language string) bool {
	switch strings.ToLower(language) {
	case "javascript", "js", "jsx":
		return true
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".jsx", ".mjs", ".cjs":
		return true
	}
	return false
}

// languageIDFor is the languageId a file is opened under. One TypeScript
// server serves .ts, .tsx, .js and .jsx, and the id is how it is told which
// grammar a document is: opened as plain "typescript", a .tsx file's JSX is a
// syntax error and a .js file is type-checked as TypeScript. Every other
// server's files are its spec's one language.
func languageIDFor(spec ServerSpec, path string) string {
	if spec.LanguageID != "typescript" {
		return spec.LanguageID
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".tsx":
		return "typescriptreact"
	case ".jsx":
		return "javascriptreact"
	case ".js", ".mjs", ".cjs":
		return "javascript"
	}
	return spec.LanguageID
}

// provenOnlyIfDirect is c for an edge whose least direct endpoint was found
// by m: an exact answer mapped onto this index by line, name or enclosing
// span is a guess about which definition the server meant, so it is high.
// Unlike attrib.Confidence it holds with engine.edge_correctness off: the
// switch governs how mapped compiler facts are ranked, not whether a guess
// may be stored as proof.
func provenOnlyIfDirect(c model.Confidence, m attrib.Match) model.Confidence {
	if c == model.ConfidenceExact && !m.Direct() {
		return model.ConfidenceHigh
	}
	return attrib.Confidence(c, m)
}

// weaker is the less direct of two matches (attrib.Match values run from
// most to least direct).
func weaker(a, b attrib.Match) attrib.Match {
	if a == attrib.NoMatch || b == attrib.NoMatch {
		return attrib.NoMatch
	}
	return max(a, b)
}

// nameAt is the text a server's answer spans when it is one line of an open
// file (most servers answer with the definition's name), or "" when it is
// not. r is in UTF-16 columns.
func nameAt(lines []string, r Range) string {
	if r.Start.Line != r.End.Line || r.Start.Line < 0 || r.Start.Line >= len(lines) {
		return ""
	}
	line := lines[r.Start.Line]
	from, to := utf16ColToByte(line, r.Start.Character), utf16ColToByte(line, r.End.Character)
	if from >= to {
		return ""
	}
	return strings.TrimSpace(line[from:to])
}

func mapFileLanguage(l string) indexer.Language {
	switch strings.ToLower(l) {
	case "c", "cpp", "c++", "cxx", "h", "hpp":
		return indexer.LangCPP
	case "rust", "rs":
		return indexer.LangRust
	case "go":
		return indexer.LangGo
	case "python", "py":
		return indexer.LangPython
	case "java":
		return indexer.LangJava
	case "csharp", "c#", "cs":
		return indexer.LangCSharp
	case "ruby", "rb":
		return indexer.LangRuby
	case "php":
		return langPHP
	case "typescript", "tsx", "ts", "javascript", "jsx", "js":
		return indexer.LangTypeScript
	default:
		return ""
	}
}

type fileSymbol struct {
	id   int64
	name string
	rng  model.Range
}

type symbolIndex struct {
	byFile map[string][]fileSymbol
}

func buildSymbolIndex(syms []model.Symbol, files []model.File) *symbolIndex {
	pathOf := make(map[int64]string, len(files))
	for _, f := range files {
		pathOf[f.ID] = f.Path
	}

	idx := &symbolIndex{
		byFile: make(map[string][]fileSymbol, len(files)),
	}

	for _, s := range syms {
		p, ok := pathOf[s.FileID]
		if !ok || s.Kind == model.KindFile {
			continue
		}
		idx.byFile[p] = append(idx.byFile[p], fileSymbol{
			id:   s.ID,
			name: s.Name,
			rng:  s.Range,
		})
	}

	return idx
}

// lookupEnclosing finds the innermost symbol enclosing (line, col) in path.
func (idx *symbolIndex) lookupEnclosing(path string, line, col int) (int64, bool) {
	syms := idx.byFile[path]
	if len(syms) == 0 {
		return 0, false
	}
	var bestID int64
	bestSpan := int(^uint(0) >> 1)
	found := false

	for _, s := range syms {
		if line < s.rng.Start.Line || line > s.rng.End.Line {
			continue
		}
		if line == s.rng.Start.Line && col < s.rng.Start.Col {
			continue
		}
		if line == s.rng.End.Line && col > s.rng.End.Col {
			continue
		}
		span := (s.rng.End.Line-s.rng.Start.Line)*10000 + (s.rng.End.Col - s.rng.Start.Col)
		if span < bestSpan {
			bestSpan = span
			bestID = s.id
			found = true
		}
	}
	return bestID, found
}

// lookupTarget finds the target symbol defined at or near targetLine in path.
func (idx *symbolIndex) lookupTarget(path string, targetLine int, name string) (int64, bool) {
	id, m := idx.lookupTargetMatch(path, targetLine, name)
	return id, m != attrib.NoMatch
}

func (idx *symbolIndex) lookupTargetMatch(path string, targetLine int, name string) (int64, attrib.Match) {
	syms := idx.byFile[path]
	if len(syms) == 0 {
		return 0, attrib.NoMatch
	}
	// 1. Exact start line match
	var lineMatches []fileSymbol
	for _, s := range syms {
		if s.rng.Start.Line == targetLine {
			lineMatches = append(lineMatches, s)
		}
	}
	if len(lineMatches) == 1 {
		if name != "" && lineMatches[0].name == name {
			return lineMatches[0].id, attrib.ByLineAndName
		}
		return lineMatches[0].id, attrib.ByLine
	}
	if len(lineMatches) > 1 && name != "" {
		for _, s := range lineMatches {
			if s.name == name {
				return s.id, attrib.ByLineAndName
			}
		}
	}
	// 2. Name match in file
	if name != "" {
		var nameMatches []fileSymbol
		for _, s := range syms {
			if s.name == name {
				nameMatches = append(nameMatches, s)
			}
		}
		if len(nameMatches) == 1 {
			return nameMatches[0].id, attrib.ByName
		}
	}
	// 3. Enclosing line match (smallest span wins)
	var bestID int64
	bestSpan := int(^uint(0) >> 1)
	for _, s := range syms {
		if s.rng.Start.Line <= targetLine && targetLine <= s.rng.End.Line {
			if name == "" || s.name == name {
				span := (s.rng.End.Line-s.rng.Start.Line)*10000 + (s.rng.End.Col - s.rng.Start.Col)
				if bestID == 0 || span < bestSpan {
					bestID = s.id
					bestSpan = span
				}
			}
		}
	}
	if bestID != 0 {
		return bestID, attrib.ByEnclosing
	}
	return 0, attrib.NoMatch
}

func byteColToUTF16(lineText string, byteCol int) int {
	if byteCol <= 0 || len(lineText) == 0 {
		return 0
	}
	if byteCol > len(lineText) {
		byteCol = len(lineText)
	}
	u := 0
	for _, r := range lineText[:byteCol] {
		if r <= 0xFFFF {
			u++
		} else {
			u += 2
		}
	}
	return u
}

// utf16ColToByte is the byte offset of UTF-16 column u in lineText, clamped
// to its length.
func utf16ColToByte(lineText string, u int) int {
	n := 0
	for i, r := range lineText {
		if n >= u {
			return i
		}
		if r <= 0xFFFF {
			n++
		} else {
			n += 2
		}
	}
	return len(lineText)
}

func runLanguageSession(
	ctx context.Context,
	reg *registry.Registry,
	runID int64,
	opts BridgeOptions,
	spec ServerSpec,
	binPath string,
	files []model.File,
	symIdx *symbolIndex,
	step *BridgeStep,
) error {
	sessCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	client, err := StartClient(sessCtx, ClientOptions{
		Binary:     binPath,
		Args:       spec.Args,
		Dir:        opts.Root,
		ServerName: spec.Name,
		Logger:     opts.Logger,
		Env:        serverEnv(spec.Language),
		Kind:       childKind(spec.Language),
		PassEnv:    opts.PassEnv,
	})
	if err != nil {
		step.SkippedReason = fmt.Sprintf("failed to spawn %s: %v", spec.Name, err)
		return err
	}
	defer func() { _ = client.Close() }()

	if _, err := client.Initialize(sessCtx, opts.Root); err != nil {
		step.SkippedReason = fmt.Sprintf("handshake failed: %v", err)
		return err
	}

	step.Ran = true

	// Open files in language server
	filePaths := make(map[string]bool, len(files))
	fileLines := make(map[string][]string, len(files))
	// A file is opened only when it is the file the index describes: positions
	// come from the index, so a file edited since would be queried at the
	// wrong lines. Oversized files are skipped whole rather than truncated
	// (half a file is a different program), and the total is bounded.
	const (
		maxOpenFileBytes  = 2 << 20
		maxOpenTotalBytes = 256 << 20
	)
	var openedBytes int64
	for _, f := range files {
		absPath := filepath.Join(opts.Root, filepath.FromSlash(f.Path))
		// The path is index content, and an index can be pulled from CI: it
		// is read through the root (no absolute path, no "..", no symlink
		// that leads out, regular files only, never blocking on a FIFO).
		content, _, readErr := security.ReadFileContained(opts.Root, f.Path, security.WithMaxBytes(maxOpenFileBytes))
		if readErr != nil || openedBytes+int64(len(content)) > maxOpenTotalBytes ||
			(f.ContentHash != "" && afs.HashBytes(content) != f.ContentHash) {
			continue
		}
		openedBytes += int64(len(content))
		filePaths[f.Path] = true
		text := string(content)
		fileLines[f.Path] = strings.Split(text, "\n")
		_ = client.DidOpen(sessCtx, absPath, languageIDFor(spec, f.Path), text)
	}

	getLineText := func(filePath string, line1 int) string {
		lines := fileLines[filePath]
		if line1 > 0 && line1 <= len(lines) {
			return lines[line1-1]
		}
		return ""
	}

	// Read existing heuristic edges for this language
	allEdges, err := reg.Edges(sessCtx, runID)
	if err != nil {
		return fmt.Errorf("read edges: %w", err)
	}

	languageOf := make(map[string]string, len(files))
	for _, f := range files {
		languageOf[f.Path] = f.Language
	}
	js := func(path string) bool { return isJavaScript(path, languageOf[path]) }
	// grade is the confidence and source of an answer of n locations for a
	// reference in srcPath to a definition in dstPath, whose least direct
	// endpoint was found by m.
	grade := func(srcPath, dstPath string, n int, m attrib.Match) (model.Confidence, model.SourceType) {
		conf, source := answerTrust(spec, js(srcPath) || js(dstPath))
		if n > 1 && (conf == model.ConfidenceExact || conf == model.ConfidenceHigh) {
			conf = model.ConfidenceMedium
		}
		if c := provenOnlyIfDirect(conf, m); c != conf {
			conf = c
			step.Mapped++
		}
		return conf, source
	}

	var candidateEdges []model.Edge
	for _, e := range allEdges {
		if filePaths[e.Evidence.FilePath] && e.Confidence != model.ConfidenceExact {
			if e.Kind == model.EdgeCalls || e.Kind == model.EdgeReferences {
				candidateEdges = append(candidateEdges, e)
			}
		}
	}

	// Also check unresolved references: this session's files only, asked of
	// the registry rather than filtered here. The run-wide list is cut at the
	// limit in path order first, so a language whose paths sort late was left
	// nothing to query.
	openPaths := make([]string, 0, len(filePaths))
	for p := range filePaths {
		openPaths = append(openPaths, p)
	}
	sort.Strings(openPaths)
	unresolved, _ := reg.UnresolvedReferencesIn(sessCtx, runID, openPaths, opts.MaxQueries)

	var upgrades []model.Edge
	queryCount := 0

	// 1. Query candidate heuristic edges
	for _, e := range candidateEdges {
		if queryCount >= opts.MaxQueries {
			break
		}
		queryCount++
		step.Queried++

		absPath := filepath.Join(opts.Root, filepath.FromSlash(e.Evidence.FilePath))
		lineText := getLineText(e.Evidence.FilePath, e.Evidence.Range.Start.Line)
		char0 := byteColToUTF16(lineText, e.Evidence.Range.Start.Col)

		queryCtx, queryCancel := context.WithTimeout(sessCtx, 3*time.Second)
		locs, defErr := client.Definition(queryCtx, absPath, e.Evidence.Range.Start.Line-1, char0)
		if (defErr == nil && len(locs) == 0) && queryCount == 1 {
			// First query on a freshly spawned server may race initial background index/workspace load; retry once
			time.Sleep(600 * time.Millisecond)
			locs, defErr = client.Definition(queryCtx, absPath, e.Evidence.Range.Start.Line-1, char0)
		}
		queryCancel()

		if opts.Logger != nil {
			opts.Logger.Debug("lsp query definition", "file", absPath, "line", e.Evidence.Range.Start.Line-1, "col", char0, "locs", locs, "err", defErr)
		}
		if defErr != nil || len(locs) == 0 {
			continue
		}

		targetLoc := locs[0]
		targetPath := URIToFilePath(targetLoc.URI)
		if realTarget, err := filepath.EvalSymlinks(targetPath); err == nil {
			targetPath = realTarget
		}
		relTarget, relErr := filepath.Rel(opts.Root, targetPath)
		if relErr != nil || strings.HasPrefix(relTarget, "..") {
			// Outside repository
			continue
		}
		relTarget = filepath.ToSlash(relTarget)
		targetLine := targetLoc.Range.Start.Line + 1

		// The name is the text the answer spans in the target file, when it
		// is open and unchanged: a definition on that line with that name is
		// the one the server meant, and anything else is a mapping.
		targetSymID, m := symIdx.lookupTargetMatch(relTarget, targetLine, nameAt(fileLines[relTarget], targetLoc.Range))
		found := m != attrib.NoMatch
		if opts.Logger != nil {
			opts.Logger.Debug("lsp lookup symbol", "relTarget", relTarget, "targetLine", targetLine, "found", found, "targetSymID", targetSymID)
		}
		if !found {
			continue
		}

		conf, edgeSource := grade(e.Evidence.FilePath, relTarget, len(locs), m)

		step.Resolved++
		ev := e.Evidence
		ev.Source = edgeSource
		ev.Detail = "lsp: " + spec.Name

		upgraded := model.Edge{
			SrcID:      e.SrcID,
			DstID:      targetSymID,
			Kind:       e.Kind,
			Confidence: conf,
			Evidence:   ev,
		}
		upgrades = append(upgrades, upgraded)
	}

	// 2. Query unresolved references where parser found a call but resolver didn't bind
	for _, u := range unresolved {
		if queryCount >= opts.MaxQueries {
			break
		}
		if !filePaths[u.Path] {
			continue
		}
		queryCount++
		step.Queried++

		absPath := filepath.Join(opts.Root, filepath.FromSlash(u.Path))
		lineText := getLineText(u.Path, u.Line)
		char0 := byteColToUTF16(lineText, u.Col)

		queryCtx, queryCancel := context.WithTimeout(sessCtx, 3*time.Second)
		locs, defErr := client.Definition(queryCtx, absPath, u.Line-1, char0)
		queryCancel()

		if defErr != nil || len(locs) == 0 {
			continue
		}

		targetLoc := locs[0]
		targetPath := URIToFilePath(targetLoc.URI)
		if realTarget, err := filepath.EvalSymlinks(targetPath); err == nil {
			targetPath = realTarget
		}
		relTarget, relErr := filepath.Rel(opts.Root, targetPath)
		if relErr != nil || strings.HasPrefix(relTarget, "..") {
			continue
		}
		relTarget = filepath.ToSlash(relTarget)
		targetLine := targetLoc.Range.Start.Line + 1

		// As in step 1, the name is what the answer spans in the target file:
		// the reference's own name differs from the definition's under an
		// import alias, and would turn a match into a mapping or no match.
		targetSymID, m := symIdx.lookupTargetMatch(relTarget, targetLine, nameAt(fileLines[relTarget], targetLoc.Range))
		if m == attrib.NoMatch {
			continue
		}

		// Look up caller symbol enclosing the call in source file
		srcSymID, hasSrc := symIdx.lookupEnclosing(u.Path, u.Line, u.Col)
		if !hasSrc {
			continue
		}

		// The server named no caller: the source is the definition whose
		// span holds the reference, a mapping, as the SCIP importer grades a
		// source it attaches the same way.
		conf, edgeSource := grade(u.Path, relTarget, len(locs), weaker(attrib.ByEnclosing, m))

		step.Resolved++
		edgeKind := model.EdgeCalls
		if u.Kind != "" && u.Kind != "call" {
			edgeKind = model.EdgeReferences
		}

		upgrades = append(upgrades, model.Edge{
			SrcID:      srcSymID,
			DstID:      targetSymID,
			Kind:       edgeKind,
			Confidence: conf,
			Evidence: model.Evidence{
				FilePath: u.Path,
				Range: model.Range{
					Start: model.Position{Line: u.Line, Col: u.Col},
					End:   model.Position{Line: u.Line, Col: u.Col + len(u.Name)},
				},
				Source: edgeSource,
				Detail: "lsp: " + spec.Name,
			},
		})
	}

	if len(upgrades) > 0 {
		st, err := reg.UpgradeEdges(ctx, runID, upgrades)
		if err != nil {
			return fmt.Errorf("upgrade edges: %w", err)
		}
		step.EdgesUpgraded = st.Upgraded
		step.EdgesInserted = st.Inserted

		// Mark settled resolutions
		_, _ = reg.MarkCompilerResolutions(ctx, runID)
	}

	return nil
}
