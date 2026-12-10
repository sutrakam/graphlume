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

	// Invalid names each entry LoadForIndex left out, and why. It is never
	// written back: Marshal renders only the entries.
	Invalid []string `yaml:"-"`
}

// Parse validates and returns the file's entries. Any bad entry fails the
// whole file: it is what a command that rewrites the file needs, so it never
// drops an entry it could not read.
func Parse(data []byte) (File, error) {
	f, err := decode(data)
	if err != nil {
		return File{}, err
	}
	if len(f.Invalid) > 0 {
		return File{}, errors.New(f.Invalid[0])
	}
	return f, nil
}

// decode reads the file and sorts its entries: the valid ones stay in Links
// and Disputed, each invalid one becomes a line in Invalid. Only a file that
// is not YAML of this shape at all is an error.
func decode(data []byte) (File, error) {
	var raw File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&raw); err != nil && !errors.Is(err, io.EOF) {
		return File{}, fmt.Errorf("%s: %w", Path, err)
	}
	var f File
	for i, l := range raw.Links {
		l.Kind = strings.ToUpper(strings.TrimSpace(l.Kind))
		switch {
		case strings.TrimSpace(l.From) == "" || strings.TrimSpace(l.To) == "":
			f.Invalid = append(f.Invalid, fmt.Sprintf("%s: link %d needs both from and to", Path, i+1))
		case !model.EdgeKind(l.Kind).Known():
			f.Invalid = append(f.Invalid, fmt.Sprintf("%s: link %d (%s -> %s): kind %q is not an edge kind", Path, i+1, l.From, l.To, l.Kind))
		case strings.TrimSpace(l.Reason) == "":
			f.Invalid = append(f.Invalid, fmt.Sprintf("%s: link %d (%s -> %s) needs a reason", Path, i+1, l.From, l.To))
		default:
			f.Links = append(f.Links, l)
		}
	}
	for i, d := range raw.Disputed {
		if strings.TrimSpace(d.From) == "" || strings.TrimSpace(d.To) == "" {
			f.Invalid = append(f.Invalid, fmt.Sprintf("%s: disputed %d needs both from and to", Path, i+1))
			continue
		}
		f.Disputed = append(f.Disputed, d)
	}
	return f, nil
}

// LoadForIndex reads root/.graphlume/links.yml for indexing and answers. It
// never fails: the file is committed with the repository, so a bad entry
// (or a file that cannot be read at all) must not stop a clone from being
// indexed. Each entry it leaves out is named in Invalid, which the answers
// carry as a note.
func LoadForIndex(root string) File {
	data, err := security.ReadRegularFile(root+"/"+Path, maxBytes)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return File{}
		}
		return File{Invalid: []string{fmt.Sprintf("%s: not read: %v", Path, err)}}
	}
	f, err := decode(data)
	if err != nil {
		return File{Invalid: []string{err.Error() + " (no entry of the file was applied)"}}
	}
	return f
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
