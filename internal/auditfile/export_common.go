package auditfile

import (
	"bytes"
	"encoding/json"
	"sync/atomic"

	"github.com/satyendrakumarsingh/graphlume/internal/security"
)

// dropCount counts the lines a sink did not deliver and runs its notice once,
// on the first drop, so the operator hears that the export is losing lines
// without a log line per lost line.
type dropCount struct {
	n      atomic.Uint64
	notice atomic.Pointer[func()]
}

func (d *dropCount) add(k uint64) {
	if k == 0 {
		return
	}
	if d.n.Add(k) == k { // the count was zero: this is the first drop
		if f := d.notice.Load(); f != nil {
			(*f)()
		}
	}
}

func (d *dropCount) load() uint64 { return d.n.Load() }

func (d *dropCount) set(f func()) { d.notice.Store(&f) }

// redactLines is p, whole audit lines, with every secret in a string value
// redacted by the redactor the index uses (security.Redact), for the sinks:
// the audit log records no arguments, but free-text fields (a client's user
// agent, a token name) come from the caller, and an export must never carry a
// secret one of them happened to hold. A line with nothing to redact, or one
// that is not a JSON object, is passed through byte for byte.
func redactLines(p []byte) []byte {
	if len(p) == 0 {
		return p
	}
	var out []byte
	changed := false
	for _, l := range bytes.SplitAfter(p, []byte("\n")) {
		if len(l) == 0 {
			continue
		}
		body := bytes.TrimRight(l, "\r\n")
		if r, ok := redactLine(body); ok {
			out = append(out, r...)
			out = append(out, '\n')
			changed = true
			continue
		}
		out = append(out, l...)
	}
	if !changed {
		return p
	}
	return out
}

// redactLine is line with its string values redacted, and whether anything
// was. Numbers keep their exact text (json.Number).
func redactLine(line []byte) ([]byte, bool) {
	if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
		return nil, false
	}
	m, err := decodeObject(line)
	if err != nil {
		return nil, false
	}
	if !redactValue(m) {
		return nil, false
	}
	b, err := marshalCompact(m)
	if err != nil {
		return nil, false
	}
	return b, true
}

// redactValue redacts v's strings in place; it reports whether one changed.
func redactValue(v any) bool {
	changed := false
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if s, ok := e.(string); ok {
				if r, f := security.Redact(s); len(f) > 0 {
					x[k], changed = r, true
				}
				continue
			}
			if redactValue(e) {
				changed = true
			}
		}
	case []any:
		for i, e := range x {
			if s, ok := e.(string); ok {
				if r, f := security.Redact(s); len(f) > 0 {
					x[i], changed = r, true
				}
				continue
			}
			if redactValue(e) {
				changed = true
			}
		}
	}
	return changed
}

func decodeObject(line []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// marshalCompact is v as one line of JSON, without HTML escaping and without
// the trailing newline. Map keys come out sorted, so a field's place is stable.
func marshalCompact(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// DropReporter is what every sink in this package also offers: how many
// lines it dropped, and a notice run once on the first.
type DropReporter interface {
	Dropped() uint64
	SetDropNotice(f func())
}

var (
	_ DropReporter = (*SyslogSink)(nil)
	_ DropReporter = (*OTLPSink)(nil)
	_ DropReporter = (*FileSink)(nil)
)
