package infra

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// CloudFormation (and SAM, which is CloudFormation with a transform) is read
// for its inventory and its wiring: every entry under Resources is a unit
// named by its logical ID and typed by its resource type, and a resource that
// names another — `!Ref Bucket`, `!GetAtt Role.Arn`, `${Queue}` inside a
// `!Sub`, or `DependsOn` — depends on it.
//
// KEYS ONLY. Properties are walked to find intrinsic functions, and what is
// kept from them is a name that is already a KEY of this template's Resources
// mapping. A Ref to a parameter, a pseudo parameter (`AWS::Region`) or any
// other text matches no logical ID and is dropped, so no property value has a
// path into the output. Parameter NAMES become a key set, as Terraform
// variables do; their defaults are never read. Outputs, Mappings and
// Conditions are not reported, for the reason Terraform outputs are not.

// cfnMaxRefs bounds the dependencies one resource reports.
const cfnMaxRefs = 128

// isCloudFormationDoc reports whether a decoded document is a template: it
// says AWSTemplateFormatVersion, or its Resources mapping holds at least one
// resource typed AWS::Service::Resource.
func isCloudFormationDoc(w *walk, doc *yaml.Node) bool {
	if doc == nil || doc.Kind != yaml.MappingNode {
		return false
	}
	if w.field(doc, "AWSTemplateFormatVersion") != nil {
		return true
	}
	for _, r := range w.entries(w.field(doc, "Resources")) {
		if isAWSType(text(w.field(r.val, "Type"))) {
			return true
		}
	}
	return false
}

func isAWSType(t string) bool {
	parts := strings.Split(t, "::")
	return len(parts) == 3 && parts[0] == "AWS" && parts[1] != "" && parts[2] != ""
}

// looksCloudFormation is the text sniff for a template too broken to decode.
func looksCloudFormation(src []byte) bool {
	return strings.Contains(string(src), "AWSTemplateFormatVersion")
}

// parseCloudFormationFile reads a file named like a JSON template. JSON is
// YAML, so the same decoder reads it; a file under such a name that is not a
// template is not a manifest.
func parseCloudFormationFile(path string, src []byte) (File, bool) {
	docs, problems := documents(src)
	if len(docs) > 0 && isCloudFormationDoc(newWalk(), docs[0]) {
		return parseCloudFormation(path, docs[0], problems), true
	}
	if len(problems) > 0 && looksCloudFormation(src) {
		return File{Path: path, Format: FormatCloudFormation, Problems: problems}, true
	}
	return File{}, false
}

func parseCloudFormation(path string, doc *yaml.Node, problems []Problem) File {
	f := File{Path: path, Format: FormatCloudFormation, Problems: problems}
	w := newWalk()

	params := KeySet{Name: "Parameters", Type: "cfn-parameters"}
	for _, p := range w.entries(w.field(doc, "Parameters")) {
		if k, ok := newEnvKey(p.key, p.line, SourceLiteral, ""); ok {
			if params.Line == 0 {
				params.Line = p.line
			}
			params.Keys = append(params.Keys, k)
		}
	}
	if len(params.Keys) > 0 {
		f.KeySets = append(f.KeySets, params)
	}

	resources := w.entries(w.field(doc, "Resources"))
	ids := map[string]bool{}
	for _, r := range resources {
		if name, ok := cleanName(r.key); ok {
			ids[name] = true
		}
	}
	for _, r := range resources {
		if len(f.Units) >= maxUnits {
			f.Problems = append(f.Problems, Problem{Reason: ReasonLimit})
			break
		}
		name, ok := cleanName(r.key)
		if !ok {
			continue
		}
		typ, ok := cleanName(text(w.field(r.val, "Type")))
		if !ok {
			typ = "unknown"
		}
		u := Unit{Name: name, Type: "resource:" + typ, Line: r.line}
		seen := map[string]bool{name: true}
		add := func(ref string) {
			if i := strings.Index(ref, "."); i >= 0 {
				ref = ref[:i]
			}
			if ids[ref] && !seen[ref] && len(u.DependsOn) < cfnMaxRefs {
				seen[ref] = true
				u.DependsOn = append(u.DependsOn, ref)
			}
		}
		dep := w.field(r.val, "DependsOn")
		if dep != nil && dep.Kind == yaml.ScalarNode {
			add(text(dep))
		}
		for _, d := range w.items(dep) {
			add(text(d))
		}
		cfnRefs(w, w.field(r.val, "Properties"), 0, add)
		f.Units = append(f.Units, u)
	}
	if w.exhausted() {
		f.Problems = append(f.Problems, Problem{Reason: ReasonLimit})
	}
	return f
}

// cfnRefs walks a node for intrinsic functions, short form (`!Ref X`, a YAML
// tag) and long form (`{Ref: X}`, `{"Fn::GetAtt": [X, Arn]}`), and hands
// every name they reference to add. add keeps only logical IDs.
func cfnRefs(w *walk, n *yaml.Node, depth int, add func(string)) {
	n = w.deref(n)
	if n == nil || depth > yamlMaxDepth || !w.spend() {
		return
	}
	switch tag(n) {
	case "!Ref":
		add(text(n))
		return
	case "!GetAtt":
		if n.Kind == yaml.ScalarNode {
			add(text(n))
		} else if items := w.items(n); len(items) > 0 {
			add(text(items[0]))
		}
		return
	case "!Sub":
		if n.Kind == yaml.ScalarNode {
			subRefs(text(n), add)
		} else if items := w.items(n); len(items) > 0 {
			subRefs(text(items[0]), add)
			for _, it := range items[1:] {
				cfnRefs(w, it, depth+1, add)
			}
		}
		return
	}
	switch n.Kind {
	case yaml.MappingNode:
		es := w.entries(n)
		if len(es) == 1 {
			switch es[0].key {
			case "Ref":
				add(text(w.deref(es[0].val)))
				return
			case "Fn::GetAtt":
				v := w.deref(es[0].val)
				if v != nil && v.Kind == yaml.ScalarNode {
					add(text(v))
				} else if items := w.items(v); len(items) > 0 {
					add(text(items[0]))
				}
				return
			case "Fn::Sub":
				v := w.deref(es[0].val)
				if v != nil && v.Kind == yaml.ScalarNode {
					subRefs(text(v), add)
				} else if items := w.items(v); len(items) > 0 {
					subRefs(text(items[0]), add)
					for _, it := range items[1:] {
						cfnRefs(w, it, depth+1, add)
					}
				}
				return
			}
		}
		for _, e := range es {
			cfnRefs(w, e.val, depth+1, add)
		}
	case yaml.SequenceNode:
		for _, it := range w.items(n) {
			cfnRefs(w, it, depth+1, add)
		}
	}
}

// subRefs hands add every `${Name}` and `${Name.Attr}` in a Fn::Sub string.
// `${!Literal}` is an escaped literal and `${AWS::Region}` a pseudo
// parameter; neither names a resource, and add drops them anyway.
func subRefs(s string, add func(string)) {
	for {
		i := strings.Index(s, "${")
		if i < 0 {
			return
		}
		s = s[i+2:]
		j := strings.Index(s, "}")
		if j < 0 {
			return
		}
		if name := s[:j]; !strings.HasPrefix(name, "!") {
			add(name)
		}
		s = s[j+1:]
	}
}
