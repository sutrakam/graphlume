package model

import (
	"reflect"
	"testing"
)

func TestRustTypeKey(t *testing.T) {
	for in, want := range map[string]string{
		"&'static [u8]":           "&[u8]",
		"&'a mut [u8]":            "&mut [u8]",
		"&str":                    "&str",
		"Vec<u8>":                 "Vec",
		"Box<[u8]>":               "Box",
		"std::string::String":     "String",
		"::std::string::String":   "String",
		"[u8; 4]":                 "[u8;]",
		"&[MaybeUninit<u8>]":      "&[MaybeUninit]",
		"T":                       "",
		"&&'a T":                  "",
		"Self":                    "",
		"Self::Item":              "",
		"T::Item":                 "",
		"impl Into<String>":       "",
		"dyn Fn(u8)":              "",
		"&dyn Read":               "",
		"(u8, u8)":                "",
		"*const u8":               "",
		"<T as Trait>::Out":       "",
		"Vec<u8>::Item":           "",
		"&'a":                     "",
		"_":                       "",
		"fn(u8) -> Vec<u8>":       "",
		"HashMap<String, Vec<T>>": "HashMap",
	} {
		if got := RustTypeKey(in); got != want {
			t.Errorf("RustTypeKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRustParameterKeys(t *testing.T) {
	for _, c := range []struct {
		sig, name string
		want      []string
		ok        bool
	}{
		{"fn from(slice: &'static [u8]) -> Bytes", "from", []string{"&[u8]"}, true},
		{"pub const fn cmp(&self, other: &Vec<u8>, n: usize) -> bool", "cmp", []string{"&Vec", "usize"}, true},
		{"fn take(mut self: Box<Self>, x: HashMap<u8, Vec<u8>>,) -> u8", "take", []string{"HashMap"}, true},
		{"fn extend<Items: Iterator<Item = u8>>(&mut self, iter: Items)", "extend", []string{""}, true},
		{"fn on(f: Box<dyn Fn(u8) -> u8>, s: String)", "on", []string{"Box", "String"}, true},
		{"fn none()", "none", []string{}, true},
		{"fn cut(a: Vec<u8", "cut", nil, false},
		{"fn other(a: u8)", "from", nil, false},
	} {
		got, ok := RustParameterKeys(c.sig, c.name)
		if ok != c.ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("RustParameterKeys(%q) = %q, %v, want %q, %v", c.sig, got, ok, c.want, c.ok)
		}
	}
}

func TestRustCallArguments(t *testing.T) {
	if got := RustCallArguments([]string{"", ""}); got != "" {
		t.Errorf("no known argument is written as %q", got)
	}
	text := RustCallArguments([]string{"&[u8]", "", "Vec"})
	if text != "args(&[u8],_,Vec)" {
		t.Errorf("RustCallArguments = %q", text)
	}
	if got, ok := RustArgumentKeys(text); !ok || !reflect.DeepEqual(got, []string{"&[u8]", "", "Vec"}) {
		t.Errorf("RustArgumentKeys(%q) = %q, %v", text, got, ok)
	}
	if _, ok := RustArgumentKeys("labels(_:)"); ok {
		t.Error("a Swift call's labels were read as Rust arguments")
	}
}
