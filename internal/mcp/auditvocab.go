package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"reflect"
	"sort"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/graph"
	"github.com/satyendrakumarsingh/graphlume/internal/multirepo"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/store"
)

// ---------------------------------------------------------------- vocabulary
//
// WHAT THE AUDIT LOG MAY WRITE.
//
// A tool name and an argument name arrive from the client, and a client can
// put a credential in either as easily as in a value. The log therefore writes
// a name only when it is GraphLume's own: a tool GraphLume declares, or an
// argument that tool's input schema declares. Anything else is reduced to a
// count and a salted hash where it is written (Record), read (SummarizeAudit)
// and rewritten (PurgeAuditArguments).
//
// The vocabulary is derived, never listed by hand. A throwaway server
// declares every tool on the two profiles whose registrations differ (full
// registers `graph`, frontdoor registers `graphlume`, and each sees every other
// tool declared), with stand-ins for the estate and the report runner, so a
// tool is in the vocabulary however this process is configured. A tool added
// with addTool is covered without touching this file.

// auditVocabulary maps each declared tool to the top-level argument names its
// input schema declares.
type auditVocabulary map[string]map[string]struct{}

var (
	vocabularyOnce sync.Once
	vocabulary     auditVocabulary
)

// declaredVocabulary is the vocabulary, built once per process. If it cannot
// be built it is empty, and every name is then recorded as undeclared: the
// failure costs readability, never privacy.
func declaredVocabulary() auditVocabulary {
	vocabularyOnce.Do(func() {
		v, err := buildDeclaredVocabulary(context.Background())
		if err != nil {
			v = auditVocabulary{}
		}
		vocabulary = v
	})
	return vocabulary
}

// buildDeclaredVocabulary declares every tool on a server over an empty
// in-memory store and reads back what was declared. Nothing is served.
func buildDeclaredVocabulary(ctx context.Context) (auditVocabulary, error) {
	db, err := store.OpenMemory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	v := auditVocabulary{}
	for _, p := range []config.MCPProfile{config.MCPFull, config.MCPFrontdoor} {
		cfg := config.Defaults()
		cfg.MCPProfile = p
		cfg.RepoRoot = os.TempDir()
		s, err := newServer(Deps{
			Registry:    registry.New(db),
			Graph:       graph.New(db),
			Config:      cfg,
			Estate:      declarationOnly{},
			Reports:     declarationOnly{},
			declareArgs: true,
		}, nil)
		if err != nil {
			return nil, err
		}
		for tool, names := range s.declared {
			set := make(map[string]struct{}, len(names))
			for _, n := range names {
				set[n] = struct{}{}
			}
			v[tool] = set
		}
	}
	if len(v) == 0 {
		return nil, errors.New("mcp: no tool was declared")
	}
	return v, nil
}

// inputArgNames is the top-level property names of In's input schema, sorted,
// derived as the SDK derives the schema it advertises (jsonschema.ForType).
// TestAuditVocabularyMatchesAdvertisedSchemas holds the two together.
func inputArgNames[In any]() []string {
	rt := reflect.TypeFor[In]()
	if rt.Kind() == reflect.Pointer {
		rt = rt.Elem()
	}
	if rt.Kind() != reflect.Struct {
		return nil
	}
	schema, err := jsonschema.ForType(rt, &jsonschema.ForOptions{})
	if err != nil || schema == nil {
		return nil
	}
	names := make([]string, 0, len(schema.Properties))
	for n := range schema.Properties {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// auditNameHash is 8 hex digits of the salted SHA-256 of names a client chose,
// so the same undeclared names compare equal within one user's logs without
// being written. kind ("tool", "args") keeps the uses apart. Callers pass the
// names sorted.
func auditNameHash(salt []byte, kind string, names ...string) string {
	h := sha256.New()
	h.Write(salt)
	h.Write([]byte(kind))
	for _, n := range names {
		h.Write([]byte{0})
		h.Write([]byte(n))
	}
	return hex.EncodeToString(h.Sum(nil)[:4])
}

// declarationOnly stands in for the estate and the report runner while the
// vocabulary is built: the tools that need them are declared, and nothing is
// ever called.
type declarationOnly struct{}

var errDeclarationOnly = errors.New("mcp: a declaration-only server answers nothing")

func (declarationOnly) Run(ctx context.Context, args ...string) (ReportOutput, error) {
	return ReportOutput{}, errDeclarationOnly
}

func (declarationOnly) Members() []multirepo.EstateMember {
	return nil
}

func (declarationOnly) Unreadable(ctx context.Context) map[string]string {
	return nil
}

func (declarationOnly) Links(ctx context.Context) (*multirepo.Report, error) {
	return nil, errDeclarationOnly
}

func (declarationOnly) Callers(ctx context.Context, symbol, path string, limit int) (*multirepo.SystemCallersReport, multirepo.SymbolPick, error) {
	return nil, multirepo.SymbolPick{}, errDeclarationOnly
}

func (declarationOnly) Impact(ctx context.Context, symbol, path string, opts multirepo.ImpactOptions) (*multirepo.SystemImpactReport, multirepo.SymbolPick, error) {
	return nil, multirepo.SymbolPick{}, errDeclarationOnly
}

func (declarationOnly) Find(ctx context.Context, name string, limit int) ([]multirepo.Fused, map[string]string, error) {
	return nil, nil, errDeclarationOnly
}
