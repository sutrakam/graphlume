package compat

import (
	"fmt"
	"path"
	"strings"

	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// signatureKinds are the exported declarations whose shape callers depend on.
var signatureKinds = map[model.EntityKind]bool{
	model.KindFunction: true, model.KindMethod: true, model.KindClass: true,
	model.KindInterface: true, model.KindTypeAlias: true,
}

func signatureLang(p string) bool {
	switch strings.ToLower(path.Ext(p)) {
	case ".go", ".ts", ".tsx", ".java":
		return true
	}
	return false
}

type symKey struct {
	path, fqn string
	kind      model.EntityKind
}

func exportedBySymKey(s Side) map[symKey]model.Symbol {
	m := map[symKey]model.Symbol{}
	for _, sym := range s.Symbols {
		p := s.Paths[sym.FileID]
		if !sym.Exported || !signatureKinds[sym.Kind] || !signatureLang(p) || strings.HasSuffix(p, "_test.go") {
			continue
		}
		m[symKey{p, sym.FQN, sym.Kind}] = sym
	}
	return m
}

func normSig(s string) string { return strings.Join(strings.Fields(s), " ") }

func signatureChanges(base, head Side, idx *readers) []Change {
	b, h := exportedBySymKey(base), exportedBySymKey(head)
	var out []Change
	keys := func(m map[symKey]model.Symbol) []symKey {
		var ks []symKey
		for k := range m {
			ks = append(ks, k)
		}
		sortSymKeys(ks)
		return ks
	}
	for _, k := range keys(b) {
		bs := b[k]
		subj := fmt.Sprintf("%s %s", bs.Kind, bs.Name)
		hs, ok := h[k]
		c := Change{Rule: RuleSignature, Subject: subj, Path: k.path, Line: bs.Range.Start.Line}
		c.Readers, c.ReadersCapped = idx.of(bs.FQN)
		switch {
		case !ok:
			if len(c.Readers) > 0 {
				c.Verdict, c.Message = Breaking, "exported declaration removed while code still uses it"
			} else {
				c.Verdict, c.Message = Risky, "exported declaration removed; no user in this repository was found, but other modules may import it"
			}
		case normSig(hs.Signature) != normSig(bs.Signature):
			c.Line = hs.Range.Start.Line
			c.Message = fmt.Sprintf("signature changed from %q to %q", normSig(bs.Signature), normSig(hs.Signature))
			if len(c.Readers) > 0 {
				c.Verdict = Breaking
			} else {
				c.Verdict = Risky
			}
		default:
			continue
		}
		out = append(out, c)
	}
	for _, k := range keys(h) {
		if _, ok := b[k]; !ok {
			hs := h[k]
			out = append(out, Change{Rule: RuleSignature, Verdict: Safe, Subject: fmt.Sprintf("%s %s", hs.Kind, hs.Name),
				Message: "exported declaration added", Path: k.path, Line: hs.Range.Start.Line})
		}
	}
	return out
}
