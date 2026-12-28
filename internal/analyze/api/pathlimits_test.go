package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// What is past a limit is shown as unread, never left out.
func TestPathsPastALimitAreUnread(t *testing.T) {
	chain := func(n int) string {
		var b strings.Builder
		b.WriteString("import express from 'express';\nconst app = express();\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "const K%d = K%d + '';\n", i, i+1)
		}
		fmt.Fprintf(&b, "const K%d = '/a';\napp.get(K0, h);\n", n)
		return b.String()
	}
	for _, tc := range []struct {
		name, src string
		read      bool
	}{
		{"constants defined through a few others", chain(8), true},
		{"constants defined through too many others", chain(200), false},
		{"a constant longer than a path", "import express from 'express';\nconst app = express();\nconst K = '/" + strings.Repeat("a", 2*maxRoutePath) + "';\napp.get(K, h);\n", false},
		{"a constant defined through itself", "import express from 'express';\nconst app = express();\nconst K = '/a' + K;\napp.get(K, h);\n", false},
	} {
		routes := Extract("a.js", []byte(tc.src))
		if len(routes) != 1 {
			t.Errorf("%s: %d routes, want 1", tc.name, len(routes))
			continue
		}
		r := routes[0]
		unread := strings.Contains(r.Path, UnreadPart) && r.Unresolved != "" && r.Confidence != model.ConfidenceHigh
		if tc.read && (r.Path != "/a" || r.Confidence != model.ConfidenceHigh) || !tc.read && !unread {
			t.Errorf("%s: got %.40q %s %q", tc.name, r.Path, r.Confidence, r.Unresolved)
		}
	}
}

func TestAPluginRegisteredInItselfIsUnread(t *testing.T) {
	src := `const fastify = require('fastify')();
async function p(app, opts) {
  app.get('/x', h);
  app.register(p, { prefix: '/a' });
}
fastify.register(p, { prefix: '/b' });
fastify.register(async (app) => { app.get('/y', h); }, { prefix: '/c' });
`
	got := map[string]bool{}
	for _, r := range Extract("a.js", []byte(src)) {
		got[r.Path] = r.Unresolved == ""
	}
	if read, ok := got["/"+UnreadPart+"/x"]; !ok || read || !got["/c/y"] || len(got) != 2 {
		t.Errorf("got %v", got)
	}
}

func TestUseTreesAreReadInOnePass(t *testing.T) {
	uses := rustUses("use a::{self, b::{c, d as e, self}, f::*};\nuse crate::users::router;\npub(crate) use x::{ y::z , };\n")
	want := map[string]string{"b": "a::b", "c": "a::b::c", "e": "a::b::d", "router": "crate::users::router", "z": "x::y::z"}
	for name, full := range want {
		if got := strings.Join(uses[name], "::"); got != full {
			t.Errorf("%s: got %q, want %q", name, got, full)
		}
	}
	if len(uses) != len(want) {
		t.Errorf("got %v", uses)
	}
}
