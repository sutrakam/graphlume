package registry

import (
	"reflect"
	"testing"

	"github.com/sutrakam/graphlume/pkg/model"
)

// signatureExempt are the SymbolIndexEntry fields that are not a judgement about
// the definition, each with why a change to it cannot change what a reference
// in ANOTHER file binds to without some other rule selecting that file.
var signatureExempt = map[string]string{
	"ID":       "row identity: kept ids keep bindings, and a removed id resets its references (rule 2)",
	"FileID":   "row identity of the defining file",
	"FilePath": "a modified file keeps its path; a moved one is a delete plus an add, selected by layout (rule 4)",
	"Language": "per file: changedNames counts every definition of both versions when the language changes",
	"Line":     "orders candidates within one file only (CandidateBefore); the order of a file's definitions is in its summary hash",
	"Col":      "as Line",
	"Generic":  "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (a type parameter)",
	"Extends":  "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the receiver type)",
	// The receiver type parameter and the declared return type, both in the signature.
	"ReturnsReceiver": "read from the declaration's signature, whose change SymbolSignature.SigHash already carries",
	// C# `static` and an extension method's `this`, both in the signature.
	"Static":     "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the static modifier)",
	"Extension":  "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the this parameter)",
	"ThisType":   "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the this parameter's type)",
	"ThisClosed": "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the this parameter's type arguments)",
	// Kotlin `expect` and `actual`, both in the signature.
	"KotlinExpect": "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the expect modifier)",
	"KotlinActual": "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the actual modifier)",
	// Swift `extension T`, in the signature.
	"SwiftExtension":     "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the extension keyword)",
	"SwiftExtensionInit": "read from the declaration's signature column, which the candidate query extends with the extension's own initialisers",
	// Swift argument labels, in the signature or appended to it from the same declaration.
	"SwiftLabels":   "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the parameter list)",
	"SwiftSelector": "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the @objc attribute)",
	"SwiftHolds":    "read from the declaration's parameter types, as SwiftLabels, and from the Swift typealiases they name, a change to which re-resolves every Swift file (pipeline reresolve.go)",
	"RustParams":    "read from the declaration's signature, whose change SymbolSignature.SigHash already carries (the parameter types)",
}

// TestSymbolSignatureCoversEveryJudgedField fails when SymbolIndexEntry gains a
// field the resolver can judge a candidate by and SymbolSignature does not
// carry it (M8). Add the field to SymbolSignature, Key, SignatureOf and
// setFlags, or exempt it above with the reason it cannot change a binding.
func TestSymbolSignatureCoversEveryJudgedField(t *testing.T) {
	sig := reflect.TypeOf(SymbolSignature{})
	entry := reflect.TypeOf(SymbolIndexEntry{})
	for i := 0; i < entry.NumField(); i++ {
		f := entry.Field(i)
		if _, ok := signatureExempt[f.Name]; ok {
			continue
		}
		if _, ok := sig.FieldByName(f.Name); !ok {
			t.Errorf("SymbolIndexEntry.%s has no counterpart in SymbolSignature", f.Name)
		}
	}
	for name := range signatureExempt {
		if _, ok := entry.FieldByName(name); !ok {
			t.Errorf("exemption %q names no SymbolIndexEntry field; remove it", name)
		}
	}
}

// TestSymbolSignatureKeyReadsEveryField: Key changes when any one field does.
func TestSymbolSignatureKeyReadsEveryField(t *testing.T) {
	base := SymbolSignature{Name: "n", Kind: "function", FQN: "a.go:n", ParamCount: 2, ReturnType: "T"}
	typ := reflect.TypeOf(base)
	for i := 0; i < typ.NumField(); i++ {
		mut := base
		f := reflect.ValueOf(&mut).Elem().Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString(f.String() + "x")
		case reflect.Bool:
			f.SetBool(!f.Bool())
		case reflect.Int, reflect.Int64:
			f.SetInt(f.Int() + 1)
		default:
			t.Fatalf("SymbolSignature.%s has kind %s; teach this test to change it", typ.Field(i).Name, f.Kind())
		}
		if mut.Key() == base.Key() {
			t.Errorf("Key() ignores SymbolSignature.%s", typ.Field(i).Name)
		}
	}
}

// TestSignatureOfCopiesEveryFlag: the parser's symbol and the stored row give
// the same signature, flags included.
func TestSignatureOfCopiesEveryFlag(t *testing.T) {
	s := model.Symbol{
		Name: "n", Kind: model.KindFunction, FQN: "a.go:n", Exported: true, ParamCount: model.Arity(3),
		ReturnType: "T", Private: true, Trait: true, Singleton: true, Conditional: true, RefImpl: true,
	}
	var fromRow SymbolSignature
	fromRow.Name, fromRow.Kind, fromRow.FQN, fromRow.Exported = s.Name, string(s.Kind), s.FQN, true
	fromRow.ParamCount, fromRow.ReturnType = int(s.ParamCount), s.ReturnType
	fromRow.setFlags(s.Flags())
	if got := SignatureOf(s); got != fromRow {
		t.Errorf("SignatureOf = %+v, the stored row reads %+v", got, fromRow)
	}
}
