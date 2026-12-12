package shape

import (
	"reflect"
	"testing"
)

func TestResponseFieldsObjectLiteral(t *testing.T) {
	got, ok := ResponseFields(`app.get("/x", (req, res) => { res.json({ id, "name": n, ...rest, total: 3 }); })`, nil)
	if !ok || !reflect.DeepEqual(got, []string{"id", "name", "total"}) {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestResponseFieldsGoStruct(t *testing.T) {
	src := "type R struct {\n\tID int `json:\"id\"`\n\tSecret string `json:\"-\"`\n\tName string\n}"
	got, ok := ResponseFields("func H(w W) {\n\tout := R{}\n\tjson.NewEncoder(w).Encode(out)\n}", func(string) string { return src })
	if !ok || !reflect.DeepEqual(got, []string{"id", "Name"}) {
		t.Fatalf("got %v %v", got, ok)
	}
}

func TestReadsAndCompare(t *testing.T) {
	text := "async function f() {\n  const r = await fetch('/u');\n  const { id, usr } = await r.json();\n  const d = await r.json();\n  return d.user_name + d.ok;\n}\n"
	reads := Reads(text, 2)
	mm := Compare([]string{"id", "userName", "user"}, reads, false)
	if len(mm) != 2 || mm[0].Name != "usr" || mm[0].Renamed != "user" || mm[1].Name != "user_name" || mm[1].Renamed != "userName" {
		t.Fatalf("got %+v from reads %+v", mm, reads)
	}
}

func TestResponseFieldsUnknown(t *testing.T) {
	if _, ok := ResponseFields("func H() { doThing() }", nil); ok {
		t.Fatal("a handler with no response literal must be unknown")
	}
}
