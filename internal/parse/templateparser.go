package parse

import (
	"context"

	"github.com/satyendrakumarsingh/graphlume/internal/langdetect"
	"github.com/satyendrakumarsingh/graphlume/internal/parse/templates"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// templateLanguages are the languages a view template can be written in. Most
// files in them are not templates (an ordinary .html page); the file name
// decides, in templates.Handles.
var templateLanguages = map[string]bool{
	"html": true, "embedded_template": true, "heex": true, "blade": true,
}

// templateParser adds the identifiers a view template's expressions use to
// what the language's own parser found. The grammar for these languages either
// reads the markup and leaves the embedded code opaque or has no definition
// query at all, so without this a method that only a template calls has no
// caller and is reported unused.
type templateParser struct {
	Parser
}

func (p *templateParser) Parse(ctx context.Context, path string, src []byte) (*Result, error) {
	res, err := p.Parser.Parse(ctx, path, src)
	if err != nil || res == nil || !templates.Handles(path) {
		return res, err
	}
	res.References = append(res.References, TemplateReferences(path, src)...)
	return res, nil
}

// TemplateReferences turns the uses a template makes into references. Only a
// call, or a member of an owner the file proves, becomes one: a value the
// controller hands the view (a Blade `$title`, a Rails `@item`) names no
// symbol, and a reference to it could only bind by accident.
func TemplateReferences(path string, src []byte) []Reference {
	var out []Reference
	for _, u := range templates.For(path, normalizeLoneCR(langdetect.BlankBOM(src))) {
		if u.Kind == templates.KindVar {
			continue
		}
		ref := Reference{
			Name:         u.Name,
			Kind:         "reference.call",
			ReceiverKind: model.ReceiverBare,
			ArgCount:     model.ArityUnknown,
			Range: model.Range{
				Start: model.Position{Line: u.Line, Col: u.Col},
				End:   model.Position{Line: u.Line, Col: u.Col + len(u.Name)},
			},
		}
		if u.Typed && u.Owner != "" {
			ref.Receiver, ref.ReceiverKind = u.Owner, model.ReceiverType
		}
		out = append(out, ref)
	}
	return out
}
