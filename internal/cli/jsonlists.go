package cli

import (
	"encoding"
	"encoding/json"
	"reflect"
)

// The CLI's JSON contract writes an empty list as [] and an empty map as {}:
// a consumer iterates a list field without first testing it for null.
// encoding/json writes a nil slice or map as null, and the reports printed
// here are built in many packages, most of which leave an empty result nil.
// emitJSON therefore passes every document through emptyCollections first,
// once, rather than each report initialising each of its fields.
//
// null stays the value of a nil pointer or interface, which is how a report
// says a value is unknown. A field with omitempty is left out whether its
// collection is nil or empty, so those fields are unchanged.

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// maxCollectionDepth bounds the walk. encoding/json refuses a cyclic value on
// its own; the bound keeps the walk from recursing without end before it does.
const maxCollectionDepth = 512

// emptyCollections returns a copy of v in which every nil slice and nil map
// reachable through exported fields, slice and array elements, map values,
// pointers and interfaces is replaced by an empty one. v itself is not
// changed. A value whose type encodes itself (json.Marshaler,
// encoding.TextMarshaler) and a byte slice, which encodes as a string, are
// copied as they are.
func emptyCollections(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	out := emptyCollectionsValue(rv, 0)
	if !out.IsValid() || !out.CanInterface() {
		return v
	}
	return out.Interface()
}

func encodesItself(t reflect.Type) bool {
	return t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) ||
		reflect.PointerTo(t).Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType)
}

func emptyCollectionsValue(v reflect.Value, depth int) reflect.Value {
	if !v.IsValid() || depth > maxCollectionDepth {
		return v
	}
	t := v.Type()
	if t.Kind() != reflect.Interface && t.Kind() != reflect.Pointer && encodesItself(t) {
		return v
	}
	switch t.Kind() {
	case reflect.Pointer:
		if v.IsNil() || encodesItself(t.Elem()) {
			return v
		}
		p := reflect.New(t.Elem())
		p.Elem().Set(emptyCollectionsValue(v.Elem(), depth+1))
		return p
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		inner := emptyCollectionsValue(v.Elem(), depth+1)
		out := reflect.New(t).Elem()
		out.Set(inner)
		return out
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return v
		}
		if v.IsNil() {
			return reflect.MakeSlice(t, 0, 0)
		}
		out := reflect.MakeSlice(t, v.Len(), v.Len())
		for i := range v.Len() {
			out.Index(i).Set(emptyCollectionsValue(v.Index(i), depth+1))
		}
		return out
	case reflect.Array:
		out := reflect.New(t).Elem()
		for i := range v.Len() {
			out.Index(i).Set(emptyCollectionsValue(v.Index(i), depth+1))
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return reflect.MakeMap(t)
		}
		out := reflect.MakeMapWithSize(t, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			out.SetMapIndex(iter.Key(), emptyCollectionsValue(iter.Value(), depth+1))
		}
		return out
	case reflect.Struct:
		out := reflect.New(t).Elem()
		out.Set(v)
		for i := range t.NumField() {
			f := out.Field(i)
			if !f.CanSet() {
				continue
			}
			f.Set(emptyCollectionsValue(v.Field(i), depth+1))
		}
		return out
	}
	return v
}
