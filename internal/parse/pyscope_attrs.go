package parse

import (
	ts "github.com/odvcencio/gotreesitter"
)

// # What a class's `self.x` holds
//
// `self.chan.send(m)` is a call on whatever the instance's `chan` attribute
// holds. The class says so where it assigns it: `self.chan = Channel()`, a
// class-level annotation `chan: Channel`, a parameter stated as one
// (`def __init__(self, chan: Channel): self.chan = chan`), or a call whose
// definition declares what it returns (`self.chan = self._open()` with
// `def _open(self) -> Channel`, or `self.chan = open_channel()` for a function
// of the same module).
//
// The attribute is typed only when every assignment the class makes to it
// agrees. One method assigning a Channel and another a Pipe, or anything this
// cannot read, leaves the attribute untyped: the call is then bound as it was,
// by name, never at `high` to whichever assignment was read last. A
// class-level annotation is the class's declaration and stands unless an
// assignment of another readable type contradicts it.
//
// All of a class's methods are read before any call in them is, so a method
// written after the call's can still withdraw the type. A class whose base is
// a class of the same file, by its plain name, has the base's attributes as
// well, unless it assigns them differently itself.

// pyAttrRead is what a class's assignments say of one attribute.
type pyAttrRead struct {
	classes map[string]bool
	unknown bool
}

// classSelfAttributes reads every `self.x = ...` in the methods of a class
// body into the class scope's attributes, after collectClassAttributes has
// read its class-level ones.
func (w *pyWalker) classSelfAttributes(classNode, body *ts.Node, cs *pyScope) {
	if body == nil || cs == nil || cs.classAttrs == nil {
		return
	}
	declared := make(map[string]string, len(cs.classAttrs))
	for k, v := range cs.classAttrs {
		declared[k] = v
	}
	methods := w.classMethods(body)
	returns := make(map[string]string, len(methods))
	for _, m := range methods {
		if name := w.field(m, "name"); name != nil {
			returns[w.text(name)] = w.annotationClass(w.field(m, "return_type"))
		}
	}
	reads := map[string]*pyAttrRead{}
	for _, m := range methods {
		params := map[string]string{}
		w.typedParams(w.field(m, "parameters"), params)
		// A local the method constructs (`ch = Channel(); self.ch = ch`)
		// is read as a parameter is; one assigned twice differently is not.
		locals := map[string]string{}
		w.localClasses(w.field(m, "body"), params, returns, locals, 0)
		for k, v := range locals {
			params[k] = v
		}
		w.selfAssignments(w.field(m, "body"), params, returns, reads, 0)
	}
	// The base's attributes, where the base is a class of this file.
	if classNode != nil {
		if supers := w.field(classNode, "superclasses"); supers != nil {
			for i := 0; i < supers.NamedChildCount(); i++ {
				b := supers.NamedChild(i)
				if b == nil || w.typeOf(b) != "identifier" {
					continue
				}
				for attr, class := range w.classAttrsOf[w.text(b)] {
					if _, own := reads[attr]; own {
						continue
					}
					if _, own := declared[attr]; own {
						continue
					}
					reads[attr] = &pyAttrRead{classes: map[string]bool{class: true}}
				}
			}
		}
	}
	for attr, r := range reads {
		decl, hasDecl := declared[attr]
		switch {
		case hasDecl && decl != "":
			for class := range r.classes {
				if class != decl {
					delete(cs.classAttrs, attr)
				}
			}
		case len(r.classes) == 1 && !r.unknown && !hasDecl:
			for class := range r.classes {
				cs.classAttrs[attr] = class
			}
		default:
			delete(cs.classAttrs, attr)
		}
	}
	if classNode != nil {
		if name := w.field(classNode, "name"); name != nil {
			if w.classAttrsOf == nil {
				w.classAttrsOf = map[string]map[string]string{}
			}
			n := w.text(name)
			if _, twice := w.classAttrsOf[n]; twice {
				// Two classes of the name in one file: neither is the base.
				w.classAttrsOf[n] = nil
			} else {
				w.classAttrsOf[n] = cs.classAttrs
			}
		}
	}
}

// classMethods are the function definitions directly in a class body,
// decorated or not.
func (w *pyWalker) classMethods(body *ts.Node) []*ts.Node {
	var out []*ts.Node
	for i := 0; i < body.NamedChildCount(); i++ {
		c := body.NamedChild(i)
		if c != nil && w.typeOf(c) == "decorated_definition" {
			c = w.field(c, "definition")
		}
		if c != nil && w.typeOf(c) == "function_definition" {
			out = append(out, c)
		}
	}
	return out
}

// typedParams records the class each stated parameter is.
func (w *pyWalker) typedParams(params *ts.Node, out map[string]string) {
	if params == nil {
		return
	}
	for i := 0; i < params.NamedChildCount(); i++ {
		c := params.NamedChild(i)
		if c == nil {
			continue
		}
		switch w.typeOf(c) {
		case "typed_parameter":
			if first := c.NamedChild(0); first != nil && w.typeOf(first) == "identifier" {
				out[w.text(first)] = w.annotationClass(w.field(c, "type"))
			}
		case "typed_default_parameter":
			if name := w.field(c, "name"); name != nil {
				out[w.text(name)] = w.annotationClass(w.field(c, "type"))
			}
		}
	}
}

// selfAssignments reads the `self.x = value` statements of a method body,
// not entering the definitions nested in it.
func (w *pyWalker) selfAssignments(n *ts.Node, params, returns map[string]string, reads map[string]*pyAttrRead, depth int) {
	if n == nil || depth > pyMaxDepth {
		return
	}
	switch w.typeOf(n) {
	case "function_definition", "class_definition", "lambda":
		return
	case "assignment", "augmented_assignment":
		if left := w.field(n, "left"); left != nil && w.typeOf(left) == "attribute" {
			obj, attr := w.field(left, "object"), w.field(left, "attribute")
			if obj != nil && attr != nil && w.typeOf(obj) == "identifier" && w.text(obj) == "self" {
				class := ""
				if w.typeOf(n) == "assignment" {
					class = w.assignedClass(n, params, returns)
				}
				r := reads[w.text(attr)]
				if r == nil {
					r = &pyAttrRead{classes: map[string]bool{}}
					reads[w.text(attr)] = r
				}
				if class == "" {
					r.unknown = true
				} else {
					r.classes[class] = true
				}
			}
		}
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		w.selfAssignments(n.NamedChild(i), params, returns, reads, depth+1)
	}
}

// assignedClass is the class an assignment states its value is, or "".
func (w *pyWalker) assignedClass(n *ts.Node, params, returns map[string]string) string {
	if t := w.field(n, "type"); t != nil {
		return w.annotationClass(t)
	}
	right := w.field(n, "right")
	if right == nil {
		return ""
	}
	if class := w.constructedClass(right); class != "" {
		return class
	}
	switch w.typeOf(right) {
	case "identifier":
		return params[w.text(right)]
	case "call":
		fn := w.field(right, "function")
		if fn == nil {
			return ""
		}
		switch w.typeOf(fn) {
		case "identifier":
			return w.moduleReturns[w.text(fn)]
		case "attribute":
			obj, attr := w.field(fn, "object"), w.field(fn, "attribute")
			if obj != nil && attr != nil && w.typeOf(obj) == "identifier" && w.text(obj) == "self" {
				return returns[w.text(attr)]
			}
		}
	}
	return ""
}

// collectModuleReturns reads what each module-level function declares it
// returns, once per file. A name defined twice declares nothing.
func (w *pyWalker) collectModuleReturns(root *ts.Node) {
	w.moduleReturns = map[string]string{}
	seen := map[string]bool{}
	for i := 0; i < root.NamedChildCount(); i++ {
		c := root.NamedChild(i)
		if c != nil && w.typeOf(c) == "decorated_definition" {
			c = w.field(c, "definition")
		}
		if c == nil || w.typeOf(c) != "function_definition" {
			continue
		}
		name := w.field(c, "name")
		if name == nil {
			continue
		}
		n := w.text(name)
		if seen[n] {
			w.moduleReturns[n] = ""
			continue
		}
		seen[n] = true
		w.moduleReturns[n] = w.annotationClass(w.field(c, "return_type"))
	}
}

// localClasses reads the plain names a method body assigns, with the class
// each assignment states; a name assigned with two classes, or with one this
// cannot read, has none.
func (w *pyWalker) localClasses(n *ts.Node, params, returns, out map[string]string, depth int) {
	if n == nil || depth > pyMaxDepth {
		return
	}
	switch w.typeOf(n) {
	case "function_definition", "class_definition", "lambda":
		return
	case "assignment":
		if left := w.field(n, "left"); left != nil && w.typeOf(left) == "identifier" {
			name := w.text(left)
			class := w.assignedClass(n, params, returns)
			if prev, seen := out[name]; seen && prev != class {
				class = ""
			}
			out[name] = class
		}
	}
	for i := 0; i < n.NamedChildCount(); i++ {
		w.localClasses(n.NamedChild(i), params, returns, out, depth+1)
	}
}
