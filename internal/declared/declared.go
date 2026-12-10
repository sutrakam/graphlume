// Package declared reads .graphlume/links.yml: relationships a person states
// that no parser can see (a call through a plugin table, a service reached by
// configuration), and edges a person says are wrong.
//
// The file is the source of truth. Nothing here touches the index; the
// registry turns the entries into edges at the end of each resolve pass, so a
// declared edge is rebuilt every run and goes stale by itself when an endpoint
// disappears.
package declared

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
	"github.com/satyendrakumarsingh/graphlume/pkg/model"
)

// Path is where the file lives, relative to the repository root.
const Path = ".graphlume/links.yml"

const maxBytes = 1 << 20

// Link is one declared relationship. From and To are qualified names (as
// `graphlume symbol` prints them) or a bare name that is unique in the index.
type Link struct {
	From   string `yaml:"from"`
	To     string `yaml:"to"`
	Kind   string `yaml:"kind"`
	Reason string `yaml:"reason"`
}

// Dispute hides every edge from From to To from answers.
type Dispute struct {
	From   string `yaml:"from"`
	To     string `yaml:"to"`
	Reason string `yaml:"reason"`
}

// File is the parsed links.yml.
type File struct {
	Links    []Link    `yaml:"links"`
	Disputed []Dispute `yaml:"disputed"`
}

// Parse validates and returns the file's entries.
func Parse(data []byte) (File, error) {
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("%s: %w", Path, err)
	}
	for i := range f.Links {
		l := &f.Links[i]
		l.Kind = strings.ToUpper(strings.TrimSpace(l.Kind))
		if strings.TrimSpace(l.From) == "" || strings.TrimSpace(l.To) == "" {
			return File{}, fmt.Errorf("%s: link %d needs both from and to", Path, i+1)
		}
		if !knownKind(l.Kind) {
			return File{}, fmt.Errorf("%s: link %d (%s -> %s): kind %q is not an edge kind", Path, i+1, l.From, l.To, l.Kind)
		}
		if strings.TrimSpace(l.Reason) == "" {
			return File{}, fmt.Errorf("%s: link %d (%s -> %s) needs a reason", Path, i+1, l.From, l.To)
		}
	}
	for i, d := range f.Disputed {
		if strings.TrimSpace(d.From) == "" || strings.TrimSpace(d.To) == "" {
			return File{}, fmt.Errorf("%s: disputed %d needs both from and to", Path, i+1)
		}
	}
	return f, nil
}

func knownKind(k string) bool {
	switch model.EdgeKind(k) {
	case model.EdgeContains, model.EdgeImports, model.EdgeReferences, model.EdgeCalls,
		model.EdgeDocuments, model.EdgeInstantiates, model.EdgeExtends, model.EdgeImplements,
		model.EdgeDependsOn, model.EdgeExposes, model.EdgeReads, model.EdgeWrites,
		model.EdgePublishes, model.EdgeConsumes, model.EdgeTestedBy, model.EdgeConfigures,
		model.EdgeTracesTo:
		return true
	}
	return false
}

// Load reads root/.graphlume/links.yml. A missing file is an empty File.
func Load(root string) (File, error) {
	data, err := security.ReadRegularFile(root+"/"+Path, maxBytes)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return File{}, nil
		}
		return File{}, fmt.Errorf("%s: %w", Path, err)
	}
	return Parse(data)
}

// Marshal renders the file with a stable layout.
func (f File) Marshal() ([]byte, error) {
	return yaml.Marshal(f)
}

// AddDispute returns f with the dispute recorded; disputing a pair again
// replaces its reason rather than listing it twice.
func (f File) AddDispute(d Dispute) File {
	out := f
	out.Disputed = append([]Dispute(nil), f.Disputed...)
	for i := range out.Disputed {
		if out.Disputed[i].From == d.From && out.Disputed[i].To == d.To {
			out.Disputed[i] = d
			return out
		}
	}
	out.Disputed = append(out.Disputed, d)
	return out
}
