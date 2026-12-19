package pipeline

import (
	"strings"
	"testing"
)

// `f = File.open(path); f.each_line {...}` is a call on a core File (or on
// what the block returns). With one repository class defining each_line, the
// call was bound to it at medium by the name alone. A class of the builtin's
// name that the repository reopens with the member keeps the binding, and a
// local of a repository type is bound by it as before.
func TestRubyALocalMadeByACoreClassIsNoRepositoryValue(t *testing.T) {
	got := langEdges(t, map[string]string{
		"lib/sink.rb":    "class Sink\n  def write(x)\n    x\n  end\n  def each_line\n  end\n  def mtime\n  end\nend\n",
		"lib/ext/dir.rb": "class Dir\n  def children_sorted\n  end\nend\n",
		"lib/use.rb": `class Use
  def run(path)
    f = File.open(path)
    f.each_line { |l| l }
    t = Time.now
    t.mtime
    d = Dir.new(path)
    d.children_sorted
    s = Sink.new
    s.write(1)
  end
end
`,
	})
	var sinkWrite, dirExt bool
	for _, e := range got {
		if !strings.HasPrefix(e.Src, "lib/use.rb") {
			continue
		}
		switch e.Dst {
		case "lib/sink.rb:Sink.each_line", "lib/sink.rb:Sink.mtime":
			t.Errorf("%s -> %s %s (%s): the receiver is a value of a core class", e.Src, e.Dst, e.Confidence, e.Reason)
		case "lib/sink.rb:Sink.write":
			sinkWrite = true
		case "lib/ext/dir.rb:Dir.children_sorted":
			dirExt = true
		}
	}
	if !sinkWrite {
		t.Errorf("s.write is not bound to Sink.write; edges: %+v", got)
	}
	if !dirExt {
		t.Errorf("d.children_sorted is not bound to the repository's reopened Dir; edges: %+v", got)
	}
}
