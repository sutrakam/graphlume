package sourcemap

import (
	"errors"
	"reflect"
	"testing"
)

func TestVLQ(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int64
	}{{"A", 0}, {"C", 1}, {"D", -1}, {"gB", 16}, {"2H", 123}, {"3H", -123}} {
		got, next, err := vlq(tc.in, 0)
		if err != nil || got != tc.want || next != len(tc.in) {
			t.Errorf("vlq(%q) = %d, %d, %v; want %d, %d, nil", tc.in, got, next, err, tc.want, len(tc.in))
		}
	}
}

func TestDecodeAccumulatesAcrossLines(t *testing.T) {
	got, err := Decode("AAAA;AACA,EAAE;;C")
	if err != nil {
		t.Fatal(err)
	}
	want := [][]Segment{
		{{GenCol: 0, HasSource: true, Line: 0, Col: 0}},
		{{GenCol: 0, HasSource: true, Line: 1, Col: 0}, {GenCol: 2, HasSource: true, Line: 1, Col: 2}},
		nil,
		{{GenCol: 1}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Decode = %+v\nwant     %+v", got, want)
	}
}

func TestDecodeRefusesMalformedMappings(t *testing.T) {
	// "gggggggB" is a value longer than a 32-bit VLQ; "C,F" moves the
	// generated column to -1.
	for _, in := range []string{"A$", "AA", "AAAAAA", "g", "AAAD", "gggggggB", "C,F"} {
		if _, err := Decode(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("Decode(%q) err = %v, want ErrInvalid", in, err)
		}
	}
}

func TestParseAndExact(t *testing.T) {
	m, err := Parse([]byte(`{"version":3,"sources":["Counter.svelte"],"names":[],"mappings":"AAAA,CAAC;AACA"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Sources) != 1 || m.Sources[0] != "Counter.svelte" {
		t.Fatalf("sources %v", m.Sources)
	}
	if s, ok := m.Exact(0, 1); !ok || s != (Segment{GenCol: 1, HasSource: true, Line: 0, Col: 1}) {
		t.Errorf("Exact(0,1) = %+v, %v", s, ok)
	}
	if s, ok := m.Exact(1, 0); !ok || s != (Segment{GenCol: 0, HasSource: true, Line: 1, Col: 1}) {
		t.Errorf("Exact(1,0) = %+v, %v", s, ok)
	}
	// No segment of its own: the one before it is not stretched to cover it.
	for _, p := range [][2]int32{{0, 2}, {2, 0}, {-1, 0}} {
		if s, ok := m.Exact(p[0], p[1]); ok {
			t.Errorf("Exact(%d,%d) = %+v, want none", p[0], p[1], s)
		}
	}
}

func TestExactRefusesDisagreeingSegments(t *testing.T) {
	m, err := Parse([]byte(`{"version":3,"sources":["a"],"mappings":"AAAA,AACA"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := m.Exact(0, 0); ok {
		t.Errorf("two segments at one column that disagree gave %+v", s)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, in := range []string{
		`not json`,
		`{"version":2,"sources":["a"],"mappings":"AAAA"}`,
		`{"version":3,"sections":[{"offset":{"line":0,"column":0},"map":{}}]}`,
		`{"version":3,"sources":["a"],"mappings":"AEAA"}`,
	} {
		if _, err := Parse([]byte(in)); !errors.Is(err, ErrInvalid) {
			t.Errorf("Parse(%s) err = %v, want ErrInvalid", in, err)
		}
	}
}
