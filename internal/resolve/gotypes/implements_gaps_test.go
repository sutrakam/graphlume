package gotypes

import (
	"context"
	"os"
	"testing"
)

// implsOf renders every implementation as "Type -> Iface".
func implsOf(res *Result) map[string]Impl {
	out := map[string]Impl{}
	for _, im := range res.Impls {
		out[im.Type.Name+" -> "+im.Iface.Name] = im
	}
	return out
}

// TestAGenericTypeImplementsWhatEveryInstantiationDoes: Box[T] has Name()
// string whatever T is, so it implements Namer; its Get() T is Get() int only
// for Box[int], so no claim is made for Getter. A generic interface is never
// judged.
func TestAGenericTypeImplementsWhatEveryInstantiationDoes(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module example.com/g\n\ngo 1.22\n",
		"g.go": `package g

type Box[T any] struct{ v T }

func (b Box[T]) Name() string { return "" }

func (b Box[T]) Get() T { return b.v }

type Namer interface{ Name() string }

type Getter interface{ Get() int }

type GNamer[T any] interface{ Name() string }

type Plain struct{}

func (Plain) Name() string { return "" }
`,
	})
	got := implsOf(checkTree(t, root, nil))
	im, ok := got["Box -> Namer"]
	if !ok {
		t.Fatalf("missing Box -> Namer; have %v", got)
	}
	if len(im.Methods) != 1 || im.Methods[0].Concrete.Qualified() != "Box.Name" || im.Methods[0].Iface.Qualified() != "Namer.Name" {
		t.Errorf("Box -> Namer methods = %+v, want Box.Name => Namer.Name", im.Methods)
	}
	if _, ok := got["Box -> Getter"]; ok {
		t.Error("Box -> Getter claimed, but only Box[int] implements Getter")
	}
	for k := range got {
		if k == "Box -> GNamer" || k == "Plain -> GNamer" {
			t.Errorf("a generic interface was judged: %s", k)
		}
	}
	if _, ok := got["Plain -> Namer"]; !ok {
		t.Error("missing Plain -> Namer")
	}
}

// TestAnEmbeddedInterfaceMethodFromAnotherPackageNamesItsOwnInterface: Shape
// embeds base.Named, so Shape's Name is declared in base/base.go by Named, and
// the method reference must say Named.Name at that line, not Shape.Name.
func TestAnEmbeddedInterfaceMethodFromAnotherPackageNamesItsOwnInterface(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":       "module example.com/e\n\ngo 1.22\n",
		"base/base.go": "package base\n\ntype Named interface{ Name() string }\n",
		"app/app.go": `package app

import "example.com/e/base"

type Shape interface {
	base.Named
	Area() int
}

type Circle struct{}

func (Circle) Name() string { return "" }

func (Circle) Area() int { return 0 }
`,
	})
	im, ok := implsOf(checkTree(t, root, nil))["Circle -> Shape"]
	if !ok {
		t.Fatal("missing Circle -> Shape")
	}
	var found bool
	for _, m := range im.Methods {
		if m.Concrete.Name != "Name" {
			continue
		}
		found = true
		if m.Iface.Recv != "Named" || m.Iface.File != "base/base.go" {
			t.Errorf("Circle.Name implements %s at %s, want Named.Name at base/base.go", m.Iface.Qualified(), m.Iface.File)
		}
	}
	if !found {
		t.Errorf("no method implementation for Name in %+v", im.Methods)
	}
}

// TestTestTypesImplementThePackageInterfacesTheyWereCheckedWith: a fake in an
// in-package test and one in the external test implement Store, whose method
// mentions the package's own Item. The test variants see the package as
// another types.Package than the plain check, so Item is another type there,
// and the fakes must be judged against that package object's Store.
func TestTestTypesImplementThePackageInterfacesTheyWereCheckedWith(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod": "module example.com/s\n\ngo 1.22\n",
		"store/store.go": `package store

type Item struct{}

type Store interface{ Get() Item }
`,
		"store/store_test.go": `package store

type fakeStore struct{}

func (fakeStore) Get() Item { return Item{} }
`,
		"store/ext_test.go": `package store_test

import "example.com/s/store"

type extFake struct{}

func (extFake) Get() store.Item { return store.Item{} }
`,
	})
	got := implsOf(checkTree(t, root, nil))
	for _, want := range []string{"fakeStore -> Store", "extFake -> Store"} {
		im, ok := got[want]
		if !ok {
			t.Errorf("missing %s; have %v", want, got)
			continue
		}
		if len(im.Methods) != 1 || im.Methods[0].Iface.Qualified() != "Store.Get" || im.Methods[0].Iface.File != "store/store.go" {
			t.Errorf("%s methods = %+v, want one implementing Store.Get in store/store.go", want, im.Methods)
		}
	}
	// Recorded once, although more than one pass can prove it.
	n := 0
	for _, im := range checkTree(t, root, nil).Impls {
		if im.Type.Name == "fakeStore" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("fakeStore -> Store recorded %d times, want 1", n)
	}
}

// TestListedFilesStillSeeTheWorkspaceModules: with Options.Files naming only
// module a's file, a's import of the sibling workspace module b must resolve
// to b's real package, not a stub.
func TestListedFilesStillSeeTheWorkspaceModules(t *testing.T) {
	needGoroot(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.work":  "go 1.22\n\nuse (\n\t./a\n\t./b\n)\n",
		"a/go.mod": "module example.com/a\n\ngo 1.22\n",
		"a/a.go":   "package a\n\nimport \"example.com/b\"\n\nfunc Run() string { return b.Name() }\n",
		"b/go.mod": "module example.com/b\n\ngo 1.22\n",
		"b/b.go":   "package b\n\nfunc Name() string { return \"\" }\n",
	})
	res, err := Check(context.Background(), Options{Root: root, Env: os.Getenv, Files: []string{"a/a.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stats.WithStubs != 0 || res.Stats.MissingCount != 0 {
		t.Errorf("WithStubs=%d MissingCount=%d: the workspace module b was stubbed", res.Stats.WithStubs, res.Stats.MissingCount)
	}
	if !has(useLines(res), "a/a.go:5 Name CALLS <- Run") {
		t.Errorf("a's call of b.Name is not a fact; uses: %v", useLines(res))
	}
}
