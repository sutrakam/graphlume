package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// heritageCase is one language's supertype fixture: the files, and the edges
// they must produce as "KIND src -> dst" with the file-relative symbol names.
type heritageCase struct {
	files map[string]string
	want  []string
}

// checkHeritage indexes a fixture through the whole pipeline and checks that
// each supertype edge is there, under its kind, and that none is `exact`: a
// supertype read from syntax is a graded claim, never a proved one.
func checkHeritage(t *testing.T, tc heritageCase) {
	t.Helper()
	got := map[string]model.Confidence{}
	var all []string
	for _, e := range langEdges(t, tc.files) {
		if e.Kind != model.EdgeExtends && e.Kind != model.EdgeImplements {
			continue
		}
		key := strings.ToUpper(string(e.Kind)) + " " + e.Src + " -> " + e.Dst
		got[key] = e.Confidence
		all = append(all, key+" ("+string(e.Confidence)+")")
		if e.Confidence == model.ConfidenceExact {
			t.Errorf("%s is exact; a supertype read from syntax is graded", key)
		}
	}
	for _, w := range tc.want {
		if _, ok := got[w]; !ok {
			t.Errorf("missing %s\n all supertype edges: %v", w, all)
		}
	}
	if len(got) != len(tc.want) {
		t.Errorf("%d supertype edges, want %d: %v", len(got), len(tc.want), all)
	}
}

// TestSwiftAndDartHeritageEdges checks that the supertypes Swift and Dart
// write become EXTENDS and IMPLEMENTS edges between the declarations.
func TestSwiftAndDartHeritageEdges(t *testing.T) {
	cases := map[string]heritageCase{
		"swift": {
			files: map[string]string{"Shapes.swift": `protocol Drawable {}
protocol Shape: Drawable {}
class Base {}
class Circle: Base, Shape {}
struct Point: Shape {}
`},
			want: []string{
				"EXTENDS Shapes.swift:Shape -> Shapes.swift:Drawable",
				"EXTENDS Shapes.swift:Circle -> Shapes.swift:Base",
				"IMPLEMENTS Shapes.swift:Circle -> Shapes.swift:Shape",
				"IMPLEMENTS Shapes.swift:Point -> Shapes.swift:Shape",
			},
		},
		"dart": {
			files: map[string]string{"shapes.dart": `abstract class Drawable {}
mixin Loggable {}
class Base {}
class Circle extends Base with Loggable implements Drawable {}
mixin Tracing on Base {}
enum Color implements Drawable { red }
`},
			want: []string{
				"EXTENDS shapes.dart:Circle -> shapes.dart:Base",
				"EXTENDS shapes.dart:Circle -> shapes.dart:Loggable",
				"IMPLEMENTS shapes.dart:Circle -> shapes.dart:Drawable",
				"EXTENDS shapes.dart:Tracing -> shapes.dart:Base",
				"IMPLEMENTS shapes.dart:Color -> shapes.dart:Drawable",
			},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) { checkHeritage(t, tc) })
	}
}
