package pipeline

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"github.com/satyendrakumarsingh/graphlume/internal/parse"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
	"github.com/satyendrakumarsingh/graphlume/internal/resolve/infer"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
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
		put("imp", i.Path, i.Alias)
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
