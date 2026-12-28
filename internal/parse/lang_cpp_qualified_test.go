package parse

import (
	"context"
	"strings"
	"testing"
)

// TestCppClassDefinedOutsideItsScope: a class defined with a qualified name is a
// definition, and a use of such a name is not.
func TestCppClassDefinedOutsideItsScope(t *testing.T) {
	src := `namespace leveldb {
class Block::Iter : public Iterator {
 public:
  void Seek() { Next(); }
};
struct DBImpl::Writer { int n; };
struct a::b::Deep { int n; };
template <> struct std::hash<Key> { int operator()(const Key& k) const { return 1; } };

class Block::Declared;
class Holder { friend class Block::Friend; };
struct Block::Used used;
void f(struct Block::Param* p) { struct Block::Local l; Block::Plain q; }
}
`
	res, err := NewRegistry().ForFile("table/block.cc").Parse(context.Background(), "table/block.cc", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range res.Symbols {
		if s.Kind == "class" {
			got[s.Name] = strings.TrimPrefix(s.FQN, "table/block.cc:")
		}
	}
	want := map[string]string{"Iter": "Block.Iter", "Writer": "DBImpl.Writer", "Deep": "b.Deep", "hash": "std.hash", "Holder": ""}
	for name, fqn := range want {
		if q, ok := got[name]; !ok || q != fqn {
			t.Errorf("class %s is %q, want %q", name, got[name], fqn)
		}
		delete(got, name)
	}
	for name := range got {
		t.Errorf("%s is a use of a class, not a definition", name)
	}
}
