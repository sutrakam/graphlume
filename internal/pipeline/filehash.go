package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/sutrakam/graphlume/internal/analyze"
	"github.com/sutrakam/graphlume/internal/parse"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/internal/resolve/infer"
	"github.com/sutrakam/graphlume/pkg/model"
)

// SummaryHash is a file's declarations as the incremental selection sees
// them: the language, each definition's signature in source order, the
// imports in order, and each supertype reference with the definition that
// makes it. No line numbers: an edit that only moves code keeps the hash.
// Two files with the same summary select the same other files, so a modified
// file whose summary did not change needs no selection beyond itself.
func SummaryHash(language string, symbols []model.Symbol, imports []registry.Import, refs []parse.Reference) string {
	h := sha256.New()
	put := func(parts ...string) {
		for _, p := range parts {
			h.Write([]byte(strconv.Itoa(len(p))))
			h.Write([]byte{':'})
			h.Write([]byte(p))
		}
		h.Write([]byte{'\n'})
	}
	put("lang", language)
	var defs []model.Symbol
	for _, s := range symbols {
		if string(s.Kind) == registry.FileCallerKind {
			continue
		}
		defs = append(defs, s)
		put("def", registry.SignatureOf(s).Key())
	}
	for _, i := range imports {
		put("imp", i.Path, i.Alias, strconv.Itoa(len(i.Scopes)))
	}
	for _, r := range refs {
		switch infer.EdgeKindFor(r.Kind) {
		case model.EdgeExtends, model.EdgeImplements:
			put("sup", ownerName(defs, r.Range.Start.Line), r.Name, r.Kind, r.Receiver)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ownerName is the name of the innermost definition whose lines contain line,
// "" at file level.
func ownerName(defs []model.Symbol, line int) string {
	best, span := "", -1
	for _, d := range defs {
		if d.Range.Start.Line <= line && line <= d.Range.End.Line {
			if s := d.Range.End.Line - d.Range.Start.Line; span < 0 || s < span {
				best, span = d.Name, s
			}
		}
	}
	return best
}

// ormTablenameVerb marks an access that is really a declaration: a SQLAlchemy
// model naming its table (registry.ormModels reads exactly these).
const ormTablenameVerb = "sqlalchemy.__tablename__"

// prismaModelVerb marks a Prisma schema model declaring its table
// (registry.prismaModels reads these): renaming the model re-binds every client
// query that names it, though the table symbol itself is unchanged.
const prismaModelVerb = "prisma.model"

// gormTableNameVerb starts the verb of a Go TableName method, which names its
// receiver's table for every other file of the run.
const gormTableNameVerb = "gorm.TableName"

// inheritingModelVerbs mark a model of an ORM whose models inherit across
// files: whether a class is a model, and whose table it uses, is worked out
// from its bases' declarations (registry.resolveInherited).
var inheritingModelVerbs = map[string]bool{"django.model": true, "activerecord.model": true}

// modelBases are the words a Django or Rails class that others inherit a
// table from is declared with.
var modelBases = []string{"Model", "ApplicationRecord", "ActiveRecord::Base"}

// noneHash is the hash of an empty declaration side. It differs from "" (not
// computed), so a file with no declarations compares equal to itself.
const noneHash = "none"

// FamilyHashes is the declaration side of each run-wide fact family for one
// file: what a binder joins the use rows of OTHER files to. Positions are left
// out, as in SummaryHash; the order of declarations is kept where a binder
// picks the first (tables), so reordering two declarations of one name moves
// the hash.
//
//	tables:       table symbols, columns, and the model classes that name a table
//	config:       configuration key symbols
//	client calls: endpoint symbols and the exposures that route to handlers
func FamilyHashes(facts FileFacts, symbols []model.Symbol) registry.FileHashes {
	hash := func(parts []string, ordered bool) string {
		if len(parts) == 0 {
			return noneHash
		}
		if !ordered {
			sort.Strings(parts)
		}
		h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
		return hex.EncodeToString(h[:])
	}
	ordered := append([]model.Symbol(nil), symbols...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Range.Start.Line < ordered[j].Range.Start.Line })
	var tables, config, endpoints []string
	for _, s := range ordered {
		switch s.Kind {
		case model.KindTable:
			tables = append(tables, "table\x1f"+s.Name+"\x1f"+s.FQN)
		case model.KindConfiguration:
			config = append(config, s.Name+"\x1f"+s.FQN)
		case model.KindEndpoint:
			endpoints = append(endpoints, s.Name+"\x1f"+s.FQN+"\x1f"+s.Signature)
		}
	}
	inherits := false
	inheriting := strings.HasSuffix(facts.File.Path, ".py") || strings.HasSuffix(facts.File.Path, ".rb")
	for _, a := range facts.Analysis.Accesses {
		inherits = inherits || inheritingModelVerbs[a.Verb]
	}
	for _, s := range ordered {
		if !inheriting || s.Kind != model.KindClass || s.Signature == "" {
			continue
		}
		named := inherits
		for _, b := range modelBases {
			named = named || strings.Contains(s.Signature, b)
		}
		if named {
			tables = append(tables, "bases\x1f"+s.Name+"\x1f"+s.Signature)
		}
	}
	for _, a := range facts.Analysis.Accesses {
		if strings.HasPrefix(a.Verb, gormTableNameVerb) {
			// Joined to the method whose receiver is the model.
			for _, s := range ordered {
				if s.Kind == model.KindMethod && s.Range.Start.Line <= a.Line && a.Line <= s.Range.End.Line {
					tables = append(tables, "model\x1f"+s.FQN+"\x1f"+strings.ToLower(a.Table))
				}
			}
			continue
		}
		if a.Verb != ormTablenameVerb && a.Verb != prismaModelVerb && !inheritingModelVerbs[a.Verb] {
			continue
		}
		// The class whose lines contain the statement, as ormModels joins it.
		class, span := "", -1
		for _, s := range ordered {
			if s.Kind != model.KindClass || s.Range.Start.Line > a.Line || a.Line > s.Range.End.Line {
				continue
			}
			if n := s.Range.End.Line - s.Range.Start.Line; span < 0 || n < span {
				class, span = s.Name, n
			}
		}
		tables = append(tables, "model\x1f"+class+"\x1f"+strings.ToLower(a.Table))
	}
	for _, c := range facts.Analysis.Columns {
		tables = append(tables, "col\x1f"+fmt.Sprintf("%+v", columnKey(c)))
	}
	for _, e := range facts.Analysis.Exposures {
		endpoints = append(endpoints, "exp\x1f"+fmt.Sprintf("%+v", exposureKey(e)))
	}
	return registry.FileHashes{
		Tables:      hash(tables, true),
		Config:      hash(config, false),
		ClientCalls: hash(endpoints, true),
	}
}

// columnKey is a column fact without its position.
func columnKey(c analyze.ColumnFact) analyze.ColumnFact {
	c.Line = 0
	return c
}

// exposureKey is an exposure without its position.
func exposureKey(e analyze.Exposure) analyze.Exposure {
	e.Line = 0
	return e
}

// withFamilies is h with the declaration hashes of the families merged in.
func withFamilies(h registry.FileHashes, facts FileFacts, symbols []model.Symbol) registry.FileHashes {
	f := FamilyHashes(facts, symbols)
	h.Tables, h.Config, h.ClientCalls = f.Tables, f.Config, f.ClientCalls
	return h
}
