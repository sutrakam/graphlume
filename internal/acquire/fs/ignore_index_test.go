package fs

import (
	"strings"
	"testing"
)

// refMatch and refCoversDir are the matcher as it was before paths were split
// once and rules indexed by name: scope by string prefix, then split the
// subpath for every rule. Kept here as the oracle the faster form must agree
// with.
func refMatch(p *pattern, rel string, isDir bool) bool {
	if p.dirOnly && !isDir {
		return false
	}
	sub, ok := refScope(p, rel)
	if !ok || sub == "" {
		return false
	}
	return matchComps(p.comps, strings.Split(sub, "/"))
}

func refScope(p *pattern, rel string) (string, bool) {
	if p.base == "" {
		return rel, true
	}
	if !strings.HasPrefix(rel, p.base) || len(rel) <= len(p.base) || rel[len(p.base)] != '/' {
		return "", false
	}
	return rel[len(p.base)+1:], true
}

func refCoversDir(p *pattern, rel string) bool {
	if refMatch(p, rel, true) {
		return true
	}
	if !p.contentsOnly {
		return false
	}
	base := p.comps[:len(p.comps)-2]
	if len(base) == 0 {
		return true
	}
	sub, ok := refScope(p, rel)
	if !ok || sub == "" {
		return false
	}
	return matchComps(base, strings.Split(sub, "/"))
}

func refIgnored(pats []pattern, rel string, isDir bool) bool {
	for i := len(pats) - 1; i >= 0; i-- {
		if refMatch(&pats[i], rel, isDir) {
			return !pats[i].negate
		}
	}
	return false
}

func refPrunes(pats []pattern, rel string) bool {
	for i := len(pats) - 1; i >= 0; i-- {
		if refCoversDir(&pats[i], rel) {
			return !pats[i].negate
		}
	}
	return false
}

// TestIndexedRulesDecideAsTheScan: nested ignore files layered root to leaf
// (as the walk layers them, through extend, which indexes) decide every path
// exactly as the per-rule scan did, for files and directories, ignore and
// prune: literal names, globs, anchored and unanchored rules, "dir/**",
// negations that re-include and are overridden again, and the same name
// appearing at several depths so the last match must win across the index's
// two lists.
func TestIndexedRulesDecideAsTheScan(t *testing.T) {
	files := []struct{ base, body string }{
		{"", "node_modules\ndist/\n*.log\n!keep.log\nbuild/**\n/vendor\n.env\nThumbs.db\n[abc\n"},
		{"src", "gen\n!dist\n*.tmp\ndocs/build\n!.env\n**/cache/\n"},
		{"src/app", "keep.log\n!gen\nnode_modules/\n*\n!*.go\n!*/\n"},
		{"a/b", "x/**/y\n!a.log\nc\n"},
	}
	var rs ruleSet
	var all []pattern
	for _, f := range files {
		pats := parseIgnoreFile([]byte(f.body), f.base)
		all = append(all, pats...)
		rs = rs.extend(pats)
	}
	if rs.idx == nil {
		t.Fatal("extend built no index; the test would not exercise it")
	}

	dirs := []string{"", "src", "src/app", "src/app/deep", "a", "a/b", "a/b/x/z", "vendor", "other", "src/docs"}
	names := []string{"node_modules", "dist", "keep.log", "a.log", "build", "vendor", ".env", "Thumbs.db",
		"[abc", "gen", "x.tmp", "main.go", "cache", "y", "c", "docs", "plain.txt", "abc"}
	n := 0
	for _, d := range dirs {
		for _, name := range names {
			rel := name
			if d != "" {
				rel = d + "/" + name
			}
			for _, isDir := range []bool{false, true} {
				n++
				if got, want := rs.ignored(rel, isDir), refIgnored(all, rel, isDir); got != want {
					t.Errorf("ignored(%q, dir=%v) = %v, the scan said %v", rel, isDir, got, want)
				}
				plain := ruleSet{pats: all}
				if got, want := plain.ignored(rel, isDir), refIgnored(all, rel, isDir); got != want {
					t.Errorf("unindexed ignored(%q, dir=%v) = %v, the scan said %v", rel, isDir, got, want)
				}
			}
			if got, want := rs.prunes(rel), refPrunes(all, rel); got != want {
				t.Errorf("prunes(%q) = %v, the scan said %v", rel, got, want)
			}
			for i := range all {
				p := &all[i]
				if got, want := p.match(rel, false), refMatch(p, rel, false); got != want {
					t.Errorf("rule %q (base %q) match(%q) = %v, was %v", p.raw, p.base, rel, got, want)
				}
				if got, want := p.coversDir(rel), refCoversDir(p, rel); got != want {
					t.Errorf("rule %q (base %q) coversDir(%q) = %v, was %v", p.raw, p.base, rel, got, want)
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no paths checked")
	}
}
