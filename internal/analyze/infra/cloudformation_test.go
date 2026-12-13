package infra

import (
	"testing"

	"gopkg.in/yaml.v3"
)

func TestApplicationTagsAreKept(t *testing.T) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte("a: !Ref Bucket\nb: !GetAtt [Role, Arn]\nc: plain\nd: !!str x\n"), &doc); err != nil {
		t.Fatal(err)
	}
	w := newWalk()
	root := doc.Content[0]
	if got := tag(w.field(root, "a")); got != "!Ref" || text(w.field(root, "a")) != "Bucket" {
		t.Errorf("a: tag %q text %q", got, text(w.field(root, "a")))
	}
	if b := w.field(root, "b"); tag(b) != "!GetAtt" || b.Kind != yaml.SequenceNode {
		t.Errorf("b: tag %q kind %v", tag(b), b.Kind)
	}
	for _, k := range []string{"c", "d"} {
		if got := tag(w.field(root, k)); got != "" {
			t.Errorf("%s: YAML's own tag %q reported as an application tag", k, got)
		}
	}
}
