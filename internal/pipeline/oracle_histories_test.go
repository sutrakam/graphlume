package pipeline

import "testing"

// history turns a base tree and a list of steps into the trees of each state.
func history(base map[string]string, steps ...[]equivOp) []map[string]string {
	out := []map[string]string{base}
	for _, s := range steps {
		out = append(out, applyOps(out[len(out)-1], s))
	}
	return out
}

var goHistory = history(map[string]string{
	"go.mod": "module example.com/h\n\ngo 1.22\n",
	"p/a.go": "package p\n\nfunc A() int { return B(1) }\n",
	"p/b.go": "package p\n\nfunc B(x int) int { return x + 1 }\n",
	"p/c.go": "package p\n\nfunc C() int { return B(2) + A() }\n",
	"q/q.go": "package q\n\nimport \"example.com/h/p\"\n\nfunc Q() int { return p.A() }\n",
},
	// 1 body only, and B moves down a line
	[]equivOp{writeOp("p/b.go", "package p\n\n// B adds two.\nfunc B(x int) int { return x + 2 }\n")},
	// 2 rename B to Bee; callers now dangle
	[]equivOp{writeOp("p/b.go", "package p\n\nfunc Bee(x int) int { return x + 2 }\n")},
	// 3 callers follow, and Bee takes two parameters
	[]equivOp{
		writeOp("p/b.go", "package p\n\nfunc Bee(x, y int) int { return x + y }\n"),
		writeOp("p/a.go", "package p\n\nfunc A() int { return Bee(1, 2) }\n"),
		writeOp("p/c.go", "package p\n\nfunc C() int { return Bee(2, 3) + A() }\n"),
	},
	// 4 a same-name definition in a sibling package
	[]equivOp{writeOp("r/a.go", "package r\n\nfunc A() int { return 0 }\n")},
	// 5 a caller file is deleted
	[]equivOp{removeOp("p/c.go")},
)

var javaHistory = history(map[string]string{
	"pom.xml":                       "<project></project>\n",
	"src/main/java/com/x/Base.java": "package com.x;\n\npublic class Base {\n    public void run() {}\n}\n",
	"src/main/java/com/x/Svc.java":  "package com.x;\n\nimport com.y.Util;\n\npublic class Svc extends Base {\n    public void go() { run(); Util.help(); helper(); }\n    void helper() {}\n}\n",
	"src/main/java/com/y/Util.java": "package com.y;\n\npublic class Util {\n    public static void help() {}\n}\n",
},
	// 1 helper becomes private
	[]equivOp{writeOp("src/main/java/com/x/Svc.java", "package com.x;\n\nimport com.y.Util;\n\npublic class Svc extends Base {\n    public void go() { run(); Util.help(); helper(); }\n    private void helper() {}\n}\n")},
	// 2 Util.help is no longer static
	[]equivOp{writeOp("src/main/java/com/y/Util.java", "package com.y;\n\npublic class Util {\n    public void help() {}\n}\n")},
	// 3 Svc no longer extends Base
	[]equivOp{writeOp("src/main/java/com/x/Svc.java", "package com.x;\n\nimport com.y.Util;\n\npublic class Svc {\n    public void go() { run(); Util.help(); helper(); }\n    private void helper() {}\n}\n")},
	// 4 the import goes
	[]equivOp{writeOp("src/main/java/com/x/Svc.java", "package com.x;\n\npublic class Svc {\n    public void go() { run(); Util.help(); helper(); }\n    private void helper() {}\n}\n")},
)

var pythonHistory = history(map[string]string{
	"pyproject.toml":  "[project]\nname = \"h\"\n",
	"pkg/__init__.py": "",
	"pkg/a.py":        "from pkg.b import helper\n\ndef run():\n    return helper()\n",
	"pkg/b.py":        "def helper():\n    return 1\n",
},
	// 1 rename the definition
	[]equivOp{writeOp("pkg/b.py", "def assist():\n    return 1\n")},
	// 2 a new module defines the old name
	[]equivOp{writeOp("pkg/c.py", "def helper():\n    return 2\n")},
	// 3 the project marker moves into the package
	[]equivOp{renameOp("pyproject.toml", "pkg/pyproject.toml")},
	// 4 the package marker goes
	[]equivOp{removeOp("pkg/__init__.py")},
)

func TestOracleHistories(t *testing.T) {
	for _, hc := range []struct {
		name  string
		trees []map[string]string
	}{
		{"go", goHistory},
		{"java", javaHistory},
		{"python", pythonHistory},
		{"go-types", history(goTypesFiles,
			[]equivOp{writeOp("p/w2.go", "package p\n\nfunc (W) Run() string { return \"w\" }\n")},
			[]equivOp{removeOp("p/w2.go")})},
		// A file of a package stops parsing, then parses again: what a watch
		// session sees on every edit that is mid-keystroke.
		{"go-types-syntax-error", history(map[string]string{
			"go.mod": "module example.com/inc\n\ngo 1.22\n",
			"p/p.go": "package p\n\nfunc F() int { return 1 }\n",
			"p/o.go": "package p\n\nfunc Other() int { return 2 }\n",
			"q/q.go": "package q\n\nimport \"example.com/inc/p\"\n\nfunc G() int { return p.F() }\n",
		},
			[]equivOp{writeOp("p/o.go", "package p\n\nfunc Other() int { return 2 \n")},
			[]equivOp{writeOp("p/o.go", "package p\n\nfunc Other() int { return 2 }\n")})},
	} {
		t.Run(hc.name, func(t *testing.T) {
			replay(t, "histories/"+hc.name, len(hc.trees), func(i int) map[string]string { return hc.trees[i] })
		})
	}
}

// TestOracleEquivalenceCases runs every existing equivalence case through the
// oracle: each is a history of two trees.
func TestOracleEquivalenceCases(t *testing.T) {
	for _, tc := range equivalenceCases {
		t.Run(tc.name, func(t *testing.T) {
			trees := []map[string]string{tc.tree, applyOps(tc.tree, tc.ops)}
			replay(t, "cases/"+tc.name, 2, func(i int) map[string]string { return trees[i] })
		})
	}
}
