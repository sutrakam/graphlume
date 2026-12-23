package format

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTableFormatRoundTrip(t *testing.T) {
	in := Table{
		Columns:       []string{"name", "path", "line"},
		Total:         42,
		TotalRelation: TotalGte,
		Rows: [][]string{
			{"a\tb", "internal/mcp/server.go", "10"},
			{"line1\nline2", "internal/mcp/tools.go", "20"},
			{`back\slash`, "@weird/path", "3"},
			{"", "internal/mcp/format/table.go", "4"},
		},
	}
	for i := 0; i < 20; i++ {
		in.Rows = append(in.Rows, []string{fmt.Sprint("sym", i), "internal/mcp/format/sub/file.go", "1"})
	}
	opt := Options{PathColumns: []string{"path"}}
	out, err := Decode(Encode(in, opt), opt)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip mismatch:\n in=%v\nout=%v", in, out)
	}
	if enc := Encode(in, opt); !strings.Contains(enc, "#total\t42\tgte") {
		t.Fatalf("total relation not marked: %q", enc)
	}
}

func TestPrefixDictOnlyWhenSaves(t *testing.T) {
	opt := Options{PathColumns: []string{"path"}}
	small := Table{Columns: []string{"path"}, Total: -1, Rows: [][]string{{"a/b/c.go"}, {"a/b/d.go"}}}
	if strings.Contains(Encode(small, opt), "#dict") {
		t.Fatal("dictionary used where it saves under 64 bytes")
	}
	big := Table{Columns: []string{"path"}, Total: -1}
	for i := 0; i < 30; i++ {
		big.Rows = append(big.Rows, []string{fmt.Sprintf("internal/very/long/shared/directory/name/f%d.go", i)})
	}
	enc := Encode(big, opt)
	if !strings.Contains(enc, "#dict") {
		t.Fatal("dictionary not used where it saves a lot")
	}
	if len(enc) >= len(render(big, map[int]bool{0: true}, nil)) {
		t.Fatal("dictionary output is not smaller")
	}
	// Low relative saving: long non-shared values, one short shared prefix.
	low := Table{Columns: []string{"path"}, Total: -1}
	for i := 0; i < 20; i++ {
		low.Rows = append(low.Rows, []string{fmt.Sprintf("pkg/%s.go", strings.Repeat(string(rune('a'+i)), 60))})
	}
	if strings.Contains(Encode(low, opt), "#dict") {
		t.Fatal("dictionary used below the 15% threshold")
	}
}

func TestTableSmallerThanJSONOnGoldenSet(t *testing.T) {
	opt := Options{PathColumns: []string{"path"}}
	dirs := []string{"internal/mcp", "internal/graph/store", "cmd/graphlume", "internal/pipeline/resolve"}
	var jsonTok, tableTok int
	for a := 0; a < 10; a++ {
		tb := Table{Columns: []string{"name", "kind", "path", "line", "confidence"}, Total: 25 + a, TotalRelation: TotalEq}
		var objs []map[string]any
		for i := 0; i < 15+a; i++ {
			d := dirs[(a+i)%len(dirs)]
			row := []string{fmt.Sprintf("Func%d_%d", a, i), "function", fmt.Sprintf("%s/file%d.go", d, i%5), fmt.Sprint(10 + i), "exact"}
			tb.Rows = append(tb.Rows, row)
			objs = append(objs, map[string]any{"name": row[0], "kind": row[1], "path": row[2], "line": 10 + i, "confidence": row[4]})
		}
		j, _ := json.Marshal(map[string]any{"total": tb.Total, "total_relation": "eq", "results": objs})
		jsonTok += len(j) / 4
		tableTok += len(Encode(tb, opt)) / 4
	}
	if tableTok*100 > jsonTok*80 {
		t.Fatalf("table saves less than 20%%: json=%d table=%d", jsonTok, tableTok)
	}
}
