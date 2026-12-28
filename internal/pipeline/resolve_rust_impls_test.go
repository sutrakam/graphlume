package pipeline

import (
	"strings"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// rustImplsTree is one type with several `from`, in two files, and calls whose
// argument types the source shows or does not.
var rustImplsTree = map[string]string{
	"Cargo.toml": "[package]\nname = \"blobs\"\nversion = \"0.1.0\"\n",
	"src/lib.rs": "pub mod blob;\npub mod more;\npub mod use_it;\n",
	"src/blob.rs": `pub struct Blob { pub n: usize }

impl From<&'static [u8]> for Blob {
    fn from(s: &'static [u8]) -> Blob { Blob { n: s.len() } }
}
impl From<Vec<u8>> for Blob {
    fn from(v: Vec<u8>) -> Blob { Blob { n: v.len() } }
}
impl Blob {
    pub fn only(n: usize) -> Blob { Blob { n } }
}

pub struct Pair { pub n: usize }

impl From<Vec<u8>> for Pair {
    fn from(v: Vec<u8>) -> Pair { Pair { n: v.len() } }
}
impl From<Vec<String>> for Pair {
    fn from(v: Vec<String>) -> Pair { Pair { n: v.len() } }
}
`,
	"src/more.rs": `use crate::blob::Blob;

impl From<String> for Blob {
    fn from(s: String) -> Blob { Blob { n: s.len() } }
}
`,
	"src/use_it.rs": `use crate::blob::{Blob, Pair};

pub fn of_slice() -> Blob { Blob::from(&b"abc"[..]) }
pub fn of_vec() -> Blob { Blob::from(vec![1, 2]) }
pub fn of_local() -> Blob { let v = vec![0u8; 4]; Blob::from(v.clone()) }
pub fn of_string() -> Blob { Blob::from("a".to_string()) }
pub fn of_unknown() -> Blob { let v = read(); Blob::from(v) }
pub fn of_other() -> Blob { Blob::from(5u8) }
pub fn of_pair() -> Pair { Pair::from(vec![1]) }
pub fn of_only() -> Blob { Blob::only(3) }
`,
}

// TestRustArgumentTypeDecidesTheImpl: `impl From<A> for T` and `impl From<B>
// for T` are two functions. A call is bound at high where its argument is of
// one of the two types, and otherwise at low with a reason that says so.
func TestRustArgumentTypeDecidesTheImpl(t *testing.T) {
	got := langEdges(t, rustImplsTree)
	for _, w := range []struct {
		src, dst string
		line     int
		conf     model.Confidence
	}{
		{"of_slice", "src/blob.rs:Blob.from", 4, model.ConfidenceHigh},
		{"of_vec", "src/blob.rs:Blob.from", 7, model.ConfidenceHigh},
		{"of_local", "src/blob.rs:Blob.from", 7, model.ConfidenceHigh},
		{"of_string", "src/more.rs:Blob.from", 4, model.ConfidenceHigh},
		{"of_only", "src/blob.rs:Blob.only", 10, model.ConfidenceHigh},
		// Not known, or the type of no parameter, or of two that differ only in
		// their type arguments: a choice.
		{"of_unknown", "src/blob.rs:Blob.from", 4, model.ConfidenceLow},
		{"of_other", "src/blob.rs:Blob.from", 4, model.ConfidenceLow},
		{"of_pair", "src/blob.rs:Pair.from", 16, model.ConfidenceLow},
	} {
		n := 0
		for _, e := range got {
			if e.Src != "src/use_it.rs:"+w.src || !strings.Contains(e.Dst, ".") || e.Kind != model.EdgeCalls {
				continue
			}
			n++
			if e.Dst != w.dst || e.DstLine != w.line || e.Confidence != w.conf {
				t.Errorf("%s calls %s:%d at %s (%s), want %s:%d at %s", w.src, e.Dst, e.DstLine, e.Confidence, e.Reason, w.dst, w.line, w.conf)
			}
			if w.conf == model.ConfidenceLow && !strings.Contains(e.Reason, "overloaded") {
				t.Errorf("%s: the reason does not say the name is overloaded: %s", w.src, e.Reason)
			}
		}
		if n != 1 {
			t.Errorf("%s has %d calls bound, want 1", w.src, n)
		}
	}
}
