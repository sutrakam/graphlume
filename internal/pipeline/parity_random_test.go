package pipeline

// A randomized parity harness: seeded random edit sequences over a small
// multi-language tree, and after every step the incremental update (Refresh,
// the path `graphlume index` takes on an existing index, sometimes in slices
// of one or two files with a resolve cap) is compared with a full index of the
// same tree on every core oracle section: files, symbols, edges, references,
// imports, side tables, file text and the full-text index.
//
// GRAPHLUME_PARITY_SEEDS=n runs n seeds (default 4); GRAPHLUME_PARITY_SEED=s
// runs only seed s; GRAPHLUME_PARITY_STEPS=n sets the steps per seed (default
// 6). A mismatch prints the seed, every edit applied so far, the pass options,
// the differing rows, and the step reduced to the fewest per-path changes that
// still differ.

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/satyendrakumarsingh/graphlume/internal/config"
	"github.com/satyendrakumarsingh/graphlume/internal/registry"
)

// parityMaxBytes is the size limit both sides index under, small so that an
// oversized file is cheap to write.
const parityMaxBytes = 8 << 10

func parityConfig(c *config.Config) { c.MaxFileBytes = parityMaxBytes }

var parityBase = map[string]string{
	"go.mod":               "module fx\n\ngo 1.25\n",
	"cmd/main.go":          "package main\n\nimport \"fx/lib\"\n\nfunc main() {\n\tlib.Hello()\n\thelper()\n}\n\nfunc helper() {}\n",
	"lib/lib.go":           "package lib\n\n// Hello greets.\nfunc Hello() string { return greet(\"x\") }\n\nfunc greet(s string) string { return s }\n",
	"py/app.py":            "from py.util import util_fn\n\n\nclass App:\n    def run(self):\n        return util_fn(1)\n",
	"py/util.py":           "def util_fn(x):\n    return x + 1\n\n\ndef unused():\n    return util_fn(2)\n",
	"web/index.ts":         "import { add } from \"./math\";\n\nexport function main(): number {\n  return add(1, 2);\n}\n",
	"web/math.ts":          "export function add(a: number, b: number): number {\n  return a + b;\n}\n",
	"web/App.vue":          "<template>\n  <div>{{ msg }}</div>\n</template>\n\n<script setup lang=\"ts\">\nimport { add } from \"./math\";\nconst msg = add(1, 2);\n</script>\n",
	"java/com/x/Main.java": "package com.x;\n\npublic class Main {\n  public static void main(String[] args) {\n    Util.twice(2);\n  }\n}\n",
	"java/com/x/Util.java": "package com.x;\n\npublic class Util {\n  public static int twice(int n) {\n    return n * 2;\n  }\n}\n",
	"c/util.h":             "#ifndef UTIL_H\n#define UTIL_H\nint square(int x);\n#endif\n",
	"c/util.c":             "#include \"util.h\"\n\nint square(int x) { return x * x; }\n",
	"c/main.c":             "#include \"util.h\"\n\nint main(void) { return square(3); }\n",
	"config/app.yaml":      "server:\n  port: 8080\n  host: localhost\n",
	"data/sample.json":     "{\"name\": \"fx\", \"items\": [1, 2, 3]}\n",
	"assets/logo.png":      "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01",
	".gitignore":           "build/\n",
	"build/out.go":         "package build\n\nfunc Out() {}\n",
}

// parityCallees are names the fixture defines; new code calls them so that
// edits move edges as well as symbols.
var parityCallees = []string{"Hello", "greet", "helper", "util_fn", "add", "main", "twice", "square", "run"}

// parityEdit is one applied edit, for the report.
type parityEdit struct {
	Step int
	Desc string
}

type paritySeed struct {
	r     *rand.Rand
	tree  map[string]string
	n     int // a counter for fresh names
	edits []parityEdit
}

func (s *paritySeed) fresh(prefix string) string {
	s.n++
	return prefix + strconv.Itoa(s.n)
}

// textPaths are the tree's paths, sorted, that pass keep.
func (s *paritySeed) paths(keep func(p, body string) bool) []string {
	var out []string
	for p, b := range s.tree {
		if keep == nil || keep(p, b) {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func (s *paritySeed) pick(keep func(p, body string) bool) (string, bool) {
	ps := s.paths(keep)
	if len(ps) == 0 {
		return "", false
	}
	return ps[s.r.IntN(len(ps))], true
}

func (s *paritySeed) dirs() []string {
	set := map[string]bool{}
	for p := range s.tree {
		if d := path.Dir(p); d != "." && !strings.Contains(d, ".graphlume") {
			set[d] = true
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

var parityExts = []string{".go", ".py", ".ts", ".js", ".java", ".c", ".h", ".cpp", ".m", ".vue", ".yaml", ".json", ".rb", ".md", ".sh", ".txt", ".toml", ".sql"}

// paritySource is a small source file in the language of ext defining name
// and calling callee.
func paritySource(ext, name, callee string) string {
	switch ext {
	case ".go":
		return fmt.Sprintf("package p\n\nfunc %s() { %s() }\n", name, callee)
	case ".py":
		return fmt.Sprintf("def %s():\n    return %s()\n", name, callee)
	case ".ts", ".js":
		return fmt.Sprintf("export function %s() {\n  return %s();\n}\n", name, callee)
	case ".java":
		cls := strings.ToUpper(name[:1]) + name[1:]
		return fmt.Sprintf("package com.y;\n\npublic class %s {\n  static int %s() { return Util.%s(1); }\n}\n", cls, name, callee)
	case ".c", ".h":
		return fmt.Sprintf("int %s(void) { return %s(1); }\n", name, callee)
	case ".vue":
		return fmt.Sprintf("<template><p>{{ x }}</p></template>\n<script setup lang=\"ts\">\nfunction %s() { return %s(); }\nconst x = %s();\n</script>\n", name, callee, name)
	case ".yaml":
		return fmt.Sprintf("%s:\n  calls: %s\n", name, callee)
	case ".json":
		return fmt.Sprintf("{\"%s\": \"%s\"}\n", name, callee)
	case ".rb":
		return fmt.Sprintf("def %s\n  %s\nend\n", name, callee)
	case ".cpp":
		return fmt.Sprintf("namespace n {\nint %s() { return %s(1); }\n}\n", name, callee)
	case ".m":
		return fmt.Sprintf("@interface %s\n- (int)%s;\n@end\n", strings.ToUpper(name), callee)
	case ".sh":
		return fmt.Sprintf("#!/bin/sh\n%s() {\n  %s\n}\n", name, callee)
	case ".sql":
		return fmt.Sprintf("CREATE TABLE %s (id INT, %s TEXT);\n", name, callee)
	case ".toml":
		return fmt.Sprintf("[%s]\ncalls = \"%s\"\n", name, callee)
	default:
		return fmt.Sprintf("# %s\n\nCalls %s.\n", name, callee)
	}
}

// parityAppend is a definition to append to (or splice into) body, in the
// language of p.
func parityAppend(p, body, name, callee string) string {
	ext := path.Ext(p)
	switch ext {
	case ".go":
		return body + fmt.Sprintf("\nfunc %s() { %s() }\n", name, callee)
	case ".py":
		return body + fmt.Sprintf("\n\ndef %s():\n    return %s()\n", name, callee)
	case ".ts", ".js":
		return body + fmt.Sprintf("\nexport function %s() {\n  return %s();\n}\n", name, callee)
	case ".java":
		if i := strings.LastIndex(body, "}"); i >= 0 {
			return body[:i] + fmt.Sprintf("  static int %s() { return Util.%s(1); }\n", name, callee) + body[i:]
		}
	case ".c", ".h":
		return body + fmt.Sprintf("\nint %s(void) { return %s(2); }\n", name, callee)
	case ".vue":
		if i := strings.LastIndex(body, "</script>"); i >= 0 {
			return body[:i] + fmt.Sprintf("function %s() { return %s(); }\n", name, callee) + body[i:]
		}
	case ".yaml":
		return body + fmt.Sprintf("%s: %s\n", name, callee)
	case ".json":
		return fmt.Sprintf("{\"%s\": \"%s\", \"prev\": %q}\n", name, callee, body)
	}
	return body + "\n" + name + " " + callee + "\n"
}

func isParityBinary(body string) bool { return strings.ContainsRune(body, 0) }

func notHidden(p, _ string) bool { return !strings.Contains(p, ".graphlume/") }

func textFile(p, body string) bool {
	return notHidden(p, body) && !isParityBinary(body) && len(body) < parityMaxBytes &&
		path.Base(p) != ".gitignore" && path.Base(p) != ".graphlumeignore"
}

// parityKinds is every kind of edit, by name. Each returns a description, or
// "" when the tree offers nothing to apply it to.
var parityKinds = []struct {
	name  string
	apply func(s *paritySeed) string
}{
	{"add", func(s *paritySeed) string {
		dirs := append(s.dirs(), "new", "py", "web")
		d := dirs[s.r.IntN(len(dirs))]
		ext := parityExts[s.r.IntN(len(parityExts))]
		name := s.fresh("f")
		p := d + "/" + name + ext
		s.tree[p] = paritySource(ext, name, parityCallees[s.r.IntN(len(parityCallees))])
		return "add " + p
	}},
	{"modify-append", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok {
			return ""
		}
		name := s.fresh("g")
		s.tree[p] = parityAppend(p, s.tree[p], name, parityCallees[s.r.IntN(len(parityCallees))])
		return "append " + name + " to " + p
	}},
	{"modify-delete-line", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok {
			return ""
		}
		lines := strings.SplitAfter(s.tree[p], "\n")
		if len(lines) < 2 {
			return ""
		}
		i := s.r.IntN(len(lines))
		s.tree[p] = strings.Join(slices.Delete(lines, i, i+1), "")
		return fmt.Sprintf("delete line %d of %s", i+1, p)
	}},
	{"delete", func(s *paritySeed) string {
		p, ok := s.pick(notHidden)
		if !ok {
			return ""
		}
		delete(s.tree, p)
		return "delete " + p
	}},
	{"rename", func(s *paritySeed) string {
		p, ok := s.pick(notHidden)
		if !ok || path.Base(p) == ".gitignore" {
			return ""
		}
		to := path.Join(path.Dir(p), s.fresh("r")+path.Ext(p))
		s.tree[to] = s.tree[p]
		delete(s.tree, p)
		return "rename " + p + " -> " + to
	}},
	{"move-file", func(s *paritySeed) string {
		p, ok := s.pick(notHidden)
		if !ok {
			return ""
		}
		dirs := append(s.dirs(), "moved")
		d := dirs[s.r.IntN(len(dirs))]
		to := d + "/" + path.Base(p)
		if _, taken := s.tree[to]; taken || to == p {
			return ""
		}
		s.tree[to] = s.tree[p]
		delete(s.tree, p)
		return "move " + p + " -> " + to
	}},
	{"move-folder", func(s *paritySeed) string {
		dirs := s.dirs()
		if len(dirs) == 0 {
			return ""
		}
		from := dirs[s.r.IntN(len(dirs))]
		to := s.fresh("dir") + "/" + path.Base(from)
		for _, p := range s.paths(nil) {
			if strings.HasPrefix(p, from+"/") {
				s.tree[to+strings.TrimPrefix(p, from)] = s.tree[p]
				delete(s.tree, p)
			}
		}
		return "move folder " + from + " -> " + to
	}},
	{"line-endings", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok {
			return ""
		}
		lf := strings.ReplaceAll(strings.ReplaceAll(s.tree[p], "\r\n", "\n"), "\r", "\n")
		mode := []string{"LF", "CRLF", "CR", "mixed"}[s.r.IntN(4)]
		switch mode {
		case "LF":
			s.tree[p] = lf
		case "CRLF":
			s.tree[p] = strings.ReplaceAll(lf, "\n", "\r\n")
		case "CR":
			s.tree[p] = strings.ReplaceAll(lf, "\n", "\r")
		default:
			lines := strings.SplitAfter(lf, "\n")
			for i := range lines {
				if i%2 == 1 {
					lines[i] = strings.Replace(lines[i], "\n", "\r", 1)
				}
			}
			s.tree[p] = strings.Join(lines, "")
		}
		return "line endings " + mode + " in " + p
	}},
	{"bom", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok || strings.HasPrefix(s.tree[p], "\uFEFF") {
			return ""
		}
		s.tree[p] = "\uFEFF" + s.tree[p]
		return "BOM on " + p
	}},
	{"nul", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok {
			return ""
		}
		b := s.tree[p]
		i := s.r.IntN(len(b) + 1)
		s.tree[p] = b[:i] + "\x00" + b[i:]
		return fmt.Sprintf("NUL at %d in %s", i, p)
	}},
	{"invalid-utf8", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok {
			return ""
		}
		b := s.tree[p]
		i := s.r.IntN(len(b) + 1)
		bad := []string{"\xff", "\xc3\x28", "\xe2\x82", "\xed\xa0\x80"}[s.r.IntN(4)]
		s.tree[p] = b[:i] + bad + b[i:]
		return fmt.Sprintf("invalid UTF-8 %q at %d in %s", bad, i, p)
	}},
	{"oversize", func(s *paritySeed) string {
		p, ok := s.pick(textFile)
		if !ok {
			return ""
		}
		s.tree[p] += strings.Repeat("// padding padding padding padding\n", parityMaxBytes/30)
		return "oversize " + p
	}},
	{"undersize", func(s *paritySeed) string {
		p, ok := s.pick(func(p, b string) bool { return notHidden(p, b) && len(b) >= parityMaxBytes })
		if !ok {
			return ""
		}
		s.tree[p] = s.tree[p][:strings.Index(s.tree[p], "// padding")]
		return "back under the limit " + p
	}},
	{"manifest", func(s *paritySeed) string {
		dirs := append(s.dirs(), "deploy")
		d := dirs[s.r.IntN(len(dirs))]
		svc := s.fresh("svc")
		if s.r.IntN(2) == 0 {
			p := d + "/docker-compose.yml"
			s.tree[p] = fmt.Sprintf("services:\n  %s:\n    image: nginx\n    ports:\n      - \"8080:80\"\n    environment:\n      - DB_URL\n", svc)
			return "compose file " + p
		}
		p := d + "/Dockerfile"
		s.tree[p] = "FROM alpine AS " + svc + "\nEXPOSE 80\nENV PORT=80\n"
		return "Dockerfile " + p
	}},
	{"sql-dump", func(s *paritySeed) string {
		dirs := append(s.dirs(), "db")
		p := dirs[s.r.IntN(len(dirs))] + "/" + s.fresh("dump") + ".sql"
		s.tree[p] = strings.Repeat("INSERT INTO t VALUES (1, 'a');\n", 20+s.r.IntN(40))
		return "SQL export " + p
	}},
	{"grow-oversized", func(s *paritySeed) string {
		p, ok := s.pick(func(p, b string) bool { return notHidden(p, b) && len(b) >= parityMaxBytes })
		if !ok {
			return ""
		}
		s.tree[p] += strings.Repeat("// more\n", 1+s.r.IntN(200))
		return "grow oversized " + p
	}},
	{"gitignore-add", func(s *paritySeed) string {
		var rule string
		switch s.r.IntN(3) {
		case 0:
			ds := s.dirs()
			if len(ds) == 0 {
				return ""
			}
			rule = ds[s.r.IntN(len(ds))] + "/"
		case 1:
			rule = "*" + parityExts[s.r.IntN(len(parityExts))]
		default:
			p, ok := s.pick(notHidden)
			if !ok {
				return ""
			}
			rule = "/" + p
		}
		where := ".gitignore"
		if s.r.IntN(4) == 0 {
			where = ".graphlumeignore"
		}
		if ds := s.dirs(); s.r.IntN(3) == 0 && len(ds) > 0 {
			d := ds[s.r.IntN(len(ds))]
			where = d + "/.gitignore"
			if strings.HasPrefix(rule, d+"/") {
				rule = "/" + strings.TrimPrefix(rule, d+"/")
			}
		}
		s.tree[where] += rule + "\n"
		return "ignore " + rule + " in " + where
	}},
	{"gitignore-remove", func(s *paritySeed) string {
		p, ok := s.pick(func(p, _ string) bool { return path.Base(p) == ".gitignore" || path.Base(p) == ".graphlumeignore" })
		if !ok {
			return ""
		}
		lines := strings.SplitAfter(s.tree[p], "\n")
		lines = slices.DeleteFunc(lines, func(l string) bool { return l == "" })
		if len(lines) == 0 {
			delete(s.tree, p)
			return "remove empty " + p
		}
		i := s.r.IntN(len(lines))
		rule := strings.TrimSpace(lines[i])
		s.tree[p] = strings.Join(slices.Delete(lines, i, i+1), "")
		return "unignore " + rule + " in " + p
	}},
	{"gitignore-negate", func(s *paritySeed) string {
		p, ok := s.pick(func(p, b string) bool { return notHidden(p, b) && path.Base(p) != ".gitignore" })
		if !ok {
			return ""
		}
		s.tree[".gitignore"] += path.Dir(p) + "/\n!" + p + "\n"
		return "ignore " + path.Dir(p) + "/ then negate " + p
	}},
	{"nested-index", func(s *paritySeed) string {
		if p, ok := s.pick(func(p, _ string) bool { return strings.Contains(p, ".graphlume/") }); ok && s.r.IntN(2) == 0 {
			delete(s.tree, p)
			return "remove nested index " + p
		}
		d := s.fresh("nested")
		s.tree[d+"/.graphlume/index.db"] = "SQLite format 3\x00"
		s.tree[d+"/inner.go"] = paritySource(".go", s.fresh("Inner"), "Hello")
		s.tree[d+"/.gitignore"] = "*.tmp\n"
		s.tree[d+"/skip.tmp"] = "ignored\n"
		return "nested index in " + d
	}},
	{"switch-language", func(s *paritySeed) string {
		p, ok := s.pick(func(p, b string) bool { return notHidden(p, b) && path.Ext(p) != "" })
		if !ok {
			return ""
		}
		ext := parityExts[s.r.IntN(len(parityExts))]
		to := strings.TrimSuffix(p, path.Ext(p)) + ext
		if _, taken := s.tree[to]; taken {
			return ""
		}
		s.tree[to] = s.tree[p]
		delete(s.tree, p)
		return "switch language " + p + " -> " + to
	}},
	{"to-binary", func(s *paritySeed) string {
		p, ok := s.pick(notHidden)
		if !ok {
			return ""
		}
		s.tree[p] = "\x89PNG\r\n\x1a\n\x00" + strconv.Itoa(s.r.IntN(1000))
		return "binary " + p
	}},
	{"empty", func(s *paritySeed) string {
		p, ok := s.pick(notHidden)
		if !ok {
			return ""
		}
		s.tree[p] = ""
		return "empty " + p
	}},
}

// parityPass is how one step's incremental pass runs.
type parityPass struct {
	Rehash bool
	// Trust, when not zero, runs the pass as one that begins long after
	// every write: files written by the step are stamped with this time (a
	// time no earlier write had), and the run is marked as verified far
	// later, so an unchanged file is trusted by size and time and not read.
	// Without it every file was written within the racy window and is read.
	Trust int64
	Batch int
	Cap   int
}

func (o parityPass) String() string {
	return fmt.Sprintf("rehash=%v trust=%v batch=%d resolve-cap=%d", o.Rehash, o.Trust != 0, o.Batch, o.Cap)
}

// refreshPass turns the harness's tree from `from` into `to` and runs Refresh
// with o.
func (h *harness) refreshPass(from, to map[string]string, o parityPass) {
	h.t.Helper()
	for p := range from {
		if _, ok := to[p]; !ok {
			h.remove(p)
		}
	}
	for p, body := range to {
		if old, ok := from[p]; !ok || old != body {
			h.write(p, body)
			if o.Trust != 0 {
				at := time.Unix(o.Trust, 0)
				if err := os.Chtimes(filepath.Join(h.root, filepath.FromSlash(p)), at, at); err != nil {
					h.t.Fatal(err)
				}
			}
		}
	}
	if o.Trust != 0 {
		if err := h.reg.MarkUpdated(context.Background(), h.runID, time.Now().Unix()+1<<20); err != nil {
			h.t.Fatal(err)
		}
	}
	stats, err := Refresh(context.Background(), h.reg, h.runID, h.walker, RefreshOptions{
		RunningAs: harnessBuild, Rehash: o.Rehash, Engine: oracleEngine(),
		Batch: o.Batch, ResolveCap: o.Cap, BacklogDir: h.t.TempDir(),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if stats.Remaining != 0 {
		h.t.Fatalf("refresh left %d files with no budget", stats.Remaining)
	}
}

// parityDiff is the core oracle sections that differ, with their rows; "" when
// none do.
func parityDiff(got, want *harness) string {
	g, w := got.oracle(registry.OracleOptions{}), want.oracle(registry.OracleOptions{})
	core, _ := registry.OracleSectionNames()
	var b strings.Builder
	for _, sec := range g.Diff(w) {
		if slices.Contains(core, sec) {
			b.WriteString(rowDiff(sec, got.oracleRows(sec, registry.OracleOptions{}), want.oracleRows(sec, registry.OracleOptions{})))
		}
	}
	return b.String()
}

// parityStep reports whether refreshing an index of from into to with o
// leaves what a full index of to holds.
func parityStep(t *testing.T, from, to map[string]string, o parityPass) string {
	t.Helper()
	inc := newHarnessWithConfig(t, from, parityConfig)
	inc.fullResolve(false)
	inc.refreshPass(from, to, o)
	full := newHarnessWithConfig(t, to, parityConfig)
	full.fullResolve(false)
	return parityDiff(inc, full)
}

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

func TestRandomizedIncrementalParity(t *testing.T) {
	seeds := make([]uint64, 0, 16)
	if v, err := strconv.ParseUint(os.Getenv("GRAPHLUME_PARITY_SEED"), 10, 64); err == nil {
		seeds = append(seeds, v)
	} else {
		for i := range envInt("GRAPHLUME_PARITY_SEEDS", 4) {
			seeds = append(seeds, uint64(i+1))
		}
	}
	steps := envInt("GRAPHLUME_PARITY_STEPS", 6)
	for _, seed := range seeds {
		t.Run("seed="+strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()
			runParitySeed(t, seed, steps)
		})
	}
}

func runParitySeed(t *testing.T, seed uint64, steps int) {
	s := &paritySeed{r: rand.New(rand.NewPCG(seed, 0x9e3779b97f4a7c15)), tree: map[string]string{}}
	maps.Copy(s.tree, parityBase)
	inc := newHarnessWithConfig(t, s.tree, parityConfig)
	inc.fullResolve(false)
	prev := cloneTree(s.tree)
	for step := 1; step <= steps; step++ {
		for range 1 + s.r.IntN(3) {
			k := parityKinds[s.r.IntN(len(parityKinds))]
			if d := k.apply(s); d != "" {
				s.edits = append(s.edits, parityEdit{Step: step, Desc: d})
			}
		}
		var o parityPass
		switch s.r.IntN(3) {
		case 0:
			o.Rehash = true
		case 1:
			o.Trust = time.Now().Unix() + int64(step)*1000
		}
		if s.r.IntN(2) == 0 {
			o.Batch, o.Cap = 1+s.r.IntN(2), 1+s.r.IntN(2)
		}
		cur := cloneTree(s.tree)
		inc.refreshPass(prev, cur, o)
		full := newHarnessWithConfig(t, cur, parityConfig)
		full.fullResolve(false)
		if d := parityDiff(inc, full); d != "" {
			var log strings.Builder
			for _, e := range s.edits {
				fmt.Fprintf(&log, "  step %d: %s\n", e.Step, e.Desc)
			}
			all := stepOps(prev, cur)
			reduced := all
			note := ""
			if parityStep(t, prev, cur, o) == "" {
				note = " (the step alone does not differ from a fresh index of the tree before it: the cause is in an earlier step)"
			} else {
				reduced = ddmin(all, func(ops []equivOp) bool {
					return parityStep(t, prev, applyOps(prev, ops), o) != ""
				})
			}
			var ops strings.Builder
			for _, op := range reduced {
				if op.remove != "" {
					fmt.Fprintf(&ops, "  remove %s\n", op.remove)
				} else {
					body := op.body
					if len(body) > 300 {
						body = body[:300] + fmt.Sprintf("... (%d bytes)", len(op.body))
					}
					fmt.Fprintf(&ops, "  write %s = %q\n", op.write, body)
				}
			}
			t.Fatalf("seed %d step %d (%s): the incremental index differs from a full index\nedits:\n%s%s\nreduced step (from the tree before step %d)%s:\n%s",
				seed, step, o, log.String(), d, step, note, ops.String())
		}
		prev = cur
	}
}

func cloneTree(m map[string]string) map[string]string { return maps.Clone(m) }
