package observed

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"
)

// A cProfile dump is a Python marshal of the pstats dict:
// {(file, line, name): (cc, nc, tt, ct, {caller_key: (cc, nc, tt, ct)})}.
// Only the marshal types that dict is made of are read; code objects and
// anything else are an error, so a crafted file cannot do more than fail.

const (
	marshalMaxDepth = 64
	marshalMaxItems = 4 << 20
)

type marshalReader struct {
	b     []byte
	refs  []any
	items int
}

func (m *marshalReader) take(n int) ([]byte, error) {
	if n < 0 || n > len(m.b) {
		return nil, errors.New("truncated marshal data")
	}
	out := m.b[:n]
	m.b = m.b[n:]
	return out, nil
}

func (m *marshalReader) u32() (int, error) {
	b, err := m.take(4)
	if err != nil {
		return 0, err
	}
	return int(int32(binary.LittleEndian.Uint32(b))), nil //nolint:gosec // G115: the marshal format's signed 32-bit integer, two's complement
}

type pyDict struct {
	keys []any
	vals []any
}

func (m *marshalReader) read(depth int) (any, error) {
	if depth > marshalMaxDepth {
		return nil, errors.New("marshal data nested too deeply")
	}
	if m.items++; m.items > marshalMaxItems {
		return nil, errors.New("marshal data too large")
	}
	tb, err := m.take(1)
	if err != nil {
		return nil, err
	}
	t := tb[0]
	flagged := t&0x80 != 0
	t &^= 0x80
	slot := -1
	reserve := func() {
		if flagged {
			slot = len(m.refs)
			m.refs = append(m.refs, nil)
		}
	}
	set := func(v any) any {
		if slot >= 0 {
			m.refs[slot] = v
		}
		return v
	}
	switch t {
	case '0':
		return nil, nil
	case 'N', 'F', 'T', '.':
		reserve()
		return set(nil), nil
	case 'i':
		reserve()
		n, err := m.u32()
		return set(int64(n)), err
	case 'I':
		reserve()
		b, err := m.take(8)
		if err != nil {
			return nil, err
		}
		return set(int64(binary.LittleEndian.Uint64(b))), nil //nolint:gosec // G115: the marshal format's signed 64-bit integer, two's complement
	case 'g':
		reserve()
		b, err := m.take(8)
		if err != nil {
			return nil, err
		}
		return set(math.Float64frombits(binary.LittleEndian.Uint64(b))), nil
	case 'f':
		reserve()
		lb, err := m.take(1)
		if err != nil {
			return nil, err
		}
		if _, err := m.take(int(lb[0])); err != nil {
			return nil, err
		}
		return set(0.0), nil
	case 's', 't', 'u', 'a', 'A':
		reserve()
		n, err := m.u32()
		if err != nil {
			return nil, err
		}
		b, err := m.take(n)
		if err != nil {
			return nil, err
		}
		return set(string(b)), nil
	case 'z', 'Z':
		reserve()
		lb, err := m.take(1)
		if err != nil {
			return nil, err
		}
		b, err := m.take(int(lb[0]))
		if err != nil {
			return nil, err
		}
		return set(string(b)), nil
	case 'r':
		n, err := m.u32()
		if err != nil {
			return nil, err
		}
		if n < 0 || n >= len(m.refs) {
			return nil, errors.New("marshal reference out of range")
		}
		return m.refs[n], nil
	case '(', ')':
		reserve()
		var n int
		if t == '(' {
			n, err = m.u32()
		} else {
			var lb []byte
			lb, err = m.take(1)
			if err == nil {
				n = int(lb[0])
			}
		}
		if err != nil {
			return nil, err
		}
		if n < 0 || n > len(m.b) {
			return nil, errors.New("marshal tuple longer than the data")
		}
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			v, err := m.read(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return set(out), nil
	case '{':
		reserve()
		d := &pyDict{}
		set(d)
		for {
			if len(m.b) > 0 && m.b[0] == '0' {
				m.b = m.b[1:]
				return d, nil
			}
			k, err := m.read(depth + 1)
			if err != nil {
				return nil, err
			}
			v, err := m.read(depth + 1)
			if err != nil {
				return nil, err
			}
			d.keys, d.vals = append(d.keys, k), append(d.vals, v)
		}
	}
	return nil, fmt.Errorf("unsupported marshal type %q", t)
}

func num(v any) float64 {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return 0
}

// pyFunc names a (file, line, name) key. Built-ins are ("~", 0, "<...>").
func pyFunc(v any) (name, file string, ok bool) {
	t, isT := v.([]any)
	if !isT || len(t) != 3 {
		return "", "", false
	}
	f, _ := t[0].(string)
	n, _ := t[2].(string)
	if n == "" || f == "~" || strings.HasPrefix(n, "<") && !strings.HasPrefix(n, "<lambda") {
		return "", "", false
	}
	return n, f, true
}

func parseCProfile(b []byte) ([]Call, error) {
	m := &marshalReader{b: b}
	root, err := m.read(0)
	if err != nil {
		return nil, fmt.Errorf("decode cProfile: %w", err)
	}
	d, ok := root.(*pyDict)
	if !ok {
		return nil, errors.New("decode cProfile: the dump is not a stats dict")
	}
	var calls []Call
	for i, k := range d.keys {
		callee, calleeFile, ok := pyFunc(k)
		if !ok {
			continue
		}
		row, ok := d.vals[i].([]any)
		if !ok || len(row) < 5 {
			continue
		}
		callers, ok := row[4].(*pyDict)
		if !ok {
			continue
		}
		for j, ck := range callers.keys {
			caller, callerFile, ok := pyFunc(ck)
			if !ok {
				continue
			}
			st, ok := callers.vals[j].([]any)
			if !ok || len(st) < 4 {
				continue
			}
			calls = append(calls, Call{
				CallerName: caller, CallerFile: callerFile,
				CalleeName: callee, CalleeFile: calleeFile,
				Calls:  int64(num(st[1])),
				Weight: int64(num(st[3]) * 1e9),
			})
		}
	}
	return merge(calls), nil
}
