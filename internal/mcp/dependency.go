package mcp

import (
	stdctx "context"
	"errors"
	"fmt"
	"strings"
	"time"

	devctx "github.com/satyendrakumarsingh/graphlume/internal/context"
	"github.com/satyendrakumarsingh/graphlume/internal/deps"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/security"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type dependencyArgs struct {
	Package string `json:"package" jsonschema:"The dependency as your code imports it: a Go import path ('github.com/stripe/stripe-go/v82'), an npm specifier ('stripe', '@aws-sdk/client-s3', 'lodash/fp') or a Python module ('requests', 'yaml')."`
	Symbol  string `json:"symbol,omitempty" jsonschema:"A name to check, or Type.method for a method ('Client.Charge', 'Session.get'). Omit to list the package's exported declarations."`
	Detail  string `json:"detail,omitempty" jsonschema:"names: kinds and names only; signatures (default): each declaration line and its first doc line; full: also the file and line in the dependency."`
}

// dependencyLimit bounds one answer's declarations.
const dependencyLimit = 200

// dependencyService is the service the dependency tool and context answer
// from: the one the CLI supplied, else a read-only one over the
// repository's deps.db (see newServer), which never fills it. Nil when the
// server has no repository root.
func (s *Server) dependencyService() *deps.Service { return s.depsSvc }

func (s *Server) registerDependency(allowed map[string]bool) {
	addTool(s, allowed, &sdk.Tool{
		Name:        "dependency",
		Description: toolDescriptions()["dependency"],
	}, s.lookupDependency)
}

func (s *Server) lookupDependency(ctx stdctx.Context, call *sdk.CallToolRequest, args dependencyArgs) (*sdk.CallToolResult, *Response, error) {
	if strings.TrimSpace(args.Package) == "" {
		return failWith("invalid_argument", "Pass the package as your code imports it, e.g. 'stripe' or 'github.com/spf13/cobra'.",
			"package must not be empty")
	}
	detail := strings.TrimSpace(args.Detail)
	switch detail {
	case "":
		detail = "signatures"
	case "names", "signatures", "full":
	default:
		return failWith("invalid_argument", "Pass detail as names, signatures or full, or omit it.",
			"detail %q is not one of names, signatures, full", args.Detail)
	}
	svc := s.dependencyService()
	if svc == nil {
		return failWith("unavailable", "Start the server from the repository so deps.db can be found.",
			"this server has no repository root, so it has no deps.db")
	}
	ans, err := svc.Lookup(ctx, deps.Request{Package: args.Package, Symbol: strings.TrimSpace(args.Symbol), Limit: dependencyLimit})
	if err != nil {
		return failFrom(err, "dependency lookup: %v", err)
	}

	resp := &Response{Notes: ans.Notes}
	if runID, status, err := s.currentRun(ctx); err == nil {
		resp.IndexRevision, resp.IndexStatus = runID, status
	}
	p := ans.Result.Package
	what := ans.Package
	if args.Symbol != "" {
		what = args.Symbol + " in " + ans.Package
	}
	switch ans.Result.Status {
	case deps.StatusFound:
		n := len(ans.Result.Symbols)
		resp.Summary = fmt.Sprintf("%d declaration(s) for %s, read from %s %s (%s), the version the repository pins.",
			n, what, p.Module, p.Version, ans.Ecosystem)
		if n == 0 && args.Symbol != "" {
			resp.Summary = fmt.Sprintf("%s %s (%s) declares nothing exported named %s.", p.Module, p.Version, ans.Ecosystem, args.Symbol)
			resp.Notes = append(resp.Notes, "Check the spelling and the receiver: a method is Type.method. "+
				"An absent name in the pinned version is a reason to read the dependency's documentation, not to invent the call.")
		}
	case deps.StatusStale:
		resp.Summary = fmt.Sprintf("deps.db holds %s at %s, not the pinned %s; nothing from the old version is served.", ans.Package, p.Version, ans.Pinned)
	default:
		resp.Summary = fmt.Sprintf("deps.db has no signatures for %s. That is not proof it does not exist.", ans.Package)
	}
	if ans.Incomplete {
		resp.Reliability = &Reliability{Level: ReliabilityIncomplete,
			Lead:    "deps.db does not hold this package at the pinned version yet",
			Reasons: ans.Notes}
	}
	if ans.Result.Truncated {
		resp.Truncated = true
		resp.TruncatedReason = fmt.Sprintf("more than %d declarations matched; pass symbol to narrow it", dependencyLimit)
	}
	for _, sym := range ans.Result.Symbols {
		resp.Items = append(resp.Items, dependencyItem(ans.Package, p.Version, sym, detail))
	}
	return s.reply(ctx, call, resp)
}

// dependencyItem is one stored declaration as an answer row. The
// declaration and its doc line are the dependency's own text, so they travel
// as an excerpt, under SOURCE EVIDENCE, never as metadata.
func dependencyItem(pkg, version string, sym deps.Symbol, detail string) Item {
	name := sym.Name
	if sym.Container != "" {
		name = sym.Container + "." + sym.Name
	}
	it := Item{
		Kind:       sym.Kind,
		Name:       name,
		FQN:        pkg + "." + name,
		Confidence: string(sym.Confidence),
		Source:     "deps",
		Why:        "declared in " + pkg + " " + version + ", read from the pinned source",
	}
	if detail == "names" {
		return it
	}
	it.Excerpt = sym.Signature
	if sym.Doc != "" {
		it.Excerpt += "\n// " + sym.Doc
	}
	if detail == "full" {
		it.Path, it.Line = pkg+"@"+version+"/"+sym.File, sym.Line
	}
	return it
}

// maxCitedSignatures bounds the dependency signatures a context pack
// attaches.
const maxCitedSignatures = 12

// depSignatureBudget bounds the dependency-signature step of a context pack,
// and depSignatureMinLeft is the least time the call must have left for the
// step to run. On the private corpus the step took the whole 60 s tool deadline, and the
// coverage read after it failed (audit B-1). Signatures are an extra; the
// pack and its coverage verdict are the answer.
const (
	depSignatureBudget  = 2 * time.Second
	depSignatureMinLeft = 5 * time.Second
)

// attachDependencySignatures adds, after the pack's own items, the signatures
// of the dependency symbols the cited definitions call, read from deps.db.
// What it cannot attach it says in a note; a failure to read is a note, not
// a failed pack. One read per file, whatever the number of items in it.
func (s *Server) attachDependencySignatures(ctx stdctx.Context, runID int64, items []devctx.Item, resp *Response) {
	svc := s.dependencyService()
	if svc == nil || len(items) == 0 {
		return
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < depSignatureMinLeft {
		resp.Notes = append(resp.Notes, fmt.Sprintf("Dependency signatures were not attached: less than %s of this call "+
			"was left, and the rest of the answer needs it.", depSignatureMinLeft))
		return
	}
	ctx, cancel := stdctx.WithTimeout(ctx, depSignatureBudget)
	defer cancel()

	var order []string
	lines := map[string][]int{}
	for _, it := range items {
		if deps.EcosystemOfLanguage(languageOfPath(it.Path)) == "" || security.IsSecretBearingPath(it.Path) {
			continue
		}
		if _, ok := lines[it.Path]; !ok {
			order = append(order, it.Path)
		}
		lines[it.Path] = append(lines[it.Path], it.Line)
	}
	var calls []deps.Call
	for _, path := range order {
		byLine, _, err := s.deps.Registry.UnboundCallsInDefinitions(ctx, runID, path, lines[path], 200)
		if err != nil {
			resp.Notes = append(resp.Notes, depSignatureFailure(err))
			return
		}
		var binds []deps.ImportBinding
		read := false
		seen := map[int]bool{}
		for _, line := range lines[path] {
			if line < 0 {
				line = 0
			}
			if seen[line] || len(byLine[line]) == 0 {
				continue
			}
			seen[line] = true
			if !read {
				rows, err := s.deps.Registry.ImportsOfFile(ctx, runID, path)
				if err != nil {
					resp.Notes = append(resp.Notes, depSignatureFailure(err))
					return
				}
				binds, read = importBindings(rows), true
			}
			for _, c := range byLine[line] {
				calls = append(calls, deps.Call{Language: c.Language, File: c.File, Line: c.Line, Name: c.Name,
					Receiver: c.Receiver, ReceiverKind: c.ReceiverKind, Imports: binds})
			}
		}
	}
	if len(calls) == 0 {
		return
	}
	sigs, notes, err := svc.Signatures(ctx, calls, maxCitedSignatures)
	if err != nil {
		resp.Notes = append(resp.Notes, depSignatureFailure(err))
		return
	}
	for _, sig := range sigs {
		it := dependencyItem(sig.Package, sig.Version, sig.Symbol, "full")
		it.Kind = "dependency_" + it.Kind
		it.Why = fmt.Sprintf("called at %s; declared in %s %s, read from the pinned source",
			strings.Join(sig.Sites, ", "), sig.Package, sig.Version)
		resp.Items = append(resp.Items, it)
	}
	if len(sigs) > 0 {
		resp.Notes = append(resp.Notes, fmt.Sprintf("%d dependency signature(s) for calls the cited code makes are attached after the pack's items, "+
			"at high confidence: read from the pinned version, not proof that a call binds to them.", len(sigs)))
	}
	resp.Notes = append(resp.Notes, notes...)
}

// depSignatureFailure is the note for a read that failed: running out of the
// step's budget is said as that, not as a raw "context deadline exceeded".
func depSignatureFailure(err error) string {
	if errors.Is(err, stdctx.DeadlineExceeded) {
		return fmt.Sprintf("Dependency signatures were not attached: reading them took longer than %s.", depSignatureBudget)
	}
	return "Dependency signatures are unresolved: " + err.Error()
}

func importBindings(rows []registry.Import) []deps.ImportBinding {
	out := make([]deps.ImportBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, deps.ImportBinding{Path: r.Path, Alias: r.Alias})
	}
	return out
}

// languageOfPath is the language deps.db reads imports for, from a file's
// extension; "" for any other.
func languageOfPath(p string) string {
	switch {
	case strings.HasSuffix(p, ".go"):
		return "go"
	case strings.HasSuffix(p, ".py"), strings.HasSuffix(p, ".pyi"):
		return "python"
	case strings.HasSuffix(p, ".tsx"):
		return "tsx"
	case strings.HasSuffix(p, ".ts"), strings.HasSuffix(p, ".mts"), strings.HasSuffix(p, ".cts"):
		return "typescript"
	case strings.HasSuffix(p, ".js"), strings.HasSuffix(p, ".jsx"), strings.HasSuffix(p, ".mjs"), strings.HasSuffix(p, ".cjs"):
		return "javascript"
	}
	return ""
}
