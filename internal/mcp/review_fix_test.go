package mcp

import (
	"strings"
	"testing"

	acquiregit "github.com/sutrakam/graphlume/internal/acquire/git"
	"github.com/sutrakam/graphlume/internal/registry"
	"github.com/sutrakam/graphlume/pkg/model"
)

func TestReviewDeclarationChanged(t *testing.T) {
	parallelTest(t)
	rng := registry.SymbolHit{StartLine: 10, EndLine: 20}
	body := []reviewHunk{{newStart: 14, newEnd: 15}}
	decl := []reviewHunk{{newStart: 9, newEnd: 10}}
	for _, tc := range []struct {
		name  string
		kind  acquiregit.ChangeKind
		hunks []reviewHunk
		want  bool
	}{
		{"file renamed, contents the same", acquiregit.ChangeRenamed, nil, false},
		{"file renamed, body edited", acquiregit.ChangeRenamed, body, false},
		{"file renamed, declaration edited", acquiregit.ChangeRenamed, decl, true},
		{"modified, body only", acquiregit.ChangeModified, body, false},
		{"modified, declaration line", acquiregit.ChangeModified, decl, true},
		{"deleted", acquiregit.ChangeDeleted, nil, true},
	} {
		if got := declarationChanged(tc.kind, rng, tc.hunks); got != tc.want {
			t.Errorf("%s: declarationChanged = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestReviewBrokenCallerOnlyOnExactOrHigh(t *testing.T) {
	parallelTest(t)
	for _, tc := range []struct {
		conf   model.Confidence
		broken bool
		verify bool
	}{
		{model.ConfidenceExact, true, false},
		{model.ConfidenceHigh, true, false},
		{model.ConfidenceMedium, false, true},
		{model.ConfidenceLow, false, true},
	} {
		broken, why := callerVerdict("leaf", "svc/flow.go", tc.conf, true, false)
		if broken != tc.broken {
			t.Errorf("%s caller of a changed declaration: broken = %v, want %v (%s)", tc.conf, broken, tc.broken, why)
		}
		if strings.Contains(why, "BROKEN CALLER") != tc.broken {
			t.Errorf("%s: why %q", tc.conf, why)
		}
		if tc.verify && !strings.Contains(why, "verify") {
			t.Errorf("%s: a caller below high must say verify: %q", tc.conf, why)
		}
	}
	if broken, _ := callerVerdict("leaf", "svc/flow.go", model.ConfidenceExact, true, true); broken {
		t.Error("a caller in a file the range changes is not left behind")
	}
}
