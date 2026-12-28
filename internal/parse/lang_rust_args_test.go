package parse

import "testing"

// TestRustArgumentTypes: a Rust call records the types of its arguments the
// source shows, and nothing for one it does not.
func TestRustArgumentTypes(t *testing.T) {
	src := `const LONG: &[u8] = b"long";
fn helper(v: Vec<u8>) -> u8 { 0 }
fn all(given: String, n: usize, gen: impl Into<String>) {
    let bytes = b"abc";
    let list = vec![1u8, 2];
    let mut text: String = make();
    let twice = "a";
    let twice = twice.len();
    let opaque = make();
    literal("a", b"b", true, 'c', 5u8, 5);
    slices(&b"abc"[..], &bytes[1..], &"abc"[..2], bytes[0], &list[..]);
    macros(vec![0; 8], format!("{}", 1), other![1]);
    convert("a".to_string(), b"a".to_vec(), text.into_bytes(), text.as_bytes(), opaque.to_vec());
    made(Bytes::from("a"), wire::Blob::new(), Self::new(), Bytes::copy(list), Point { x: 1 });
    locals(list, list.clone(), &list, given, n, LONG, gen, opaque, twice);
    let blob = Blob::new();
    plain(blob, blob.clone(), &blob);
    nested(|list| closed(list), 1 as u16);
    if let Some(given) = make() { shadowed(given); }
    helper(helper);
}
`
	want := map[string]string{
		"literal":  "args(&str,&[u8;],bool,char,u8,_)",
		"slices":   "args(&[u8],&[u8],&str,_,_)",
		"macros":   "args(Vec,String,_)",
		"convert":  "args(String,Vec,Vec,&[u8],_)",
		"made":     "args(Bytes,Blob,_,_,Point)",
		"locals":   "args(_,_,_,_,usize,&[u8],_,_,_)",
		"plain":    "args(Blob,Blob,&Blob)",
		"nested":   "args(_,u16)",
		"closed":   "",
		"shadowed": "",
		"helper":   "",
	}
	res := parseAs(t, "rust", "a.rs", src)
	seen := map[string]bool{}
	for _, r := range res.References {
		if w, ok := want[r.Name]; ok && r.Kind == "reference.call" {
			seen[r.Name] = true
			if r.TypeArgs != w {
				t.Errorf("%s: arguments %q, want %q", r.Name, r.TypeArgs, w)
			}
		}
	}
	for n := range want {
		if !seen[n] {
			t.Errorf("no call of %s was read", n)
		}
	}
}
