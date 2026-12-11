package observed

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// maxProfileBytes bounds a decompressed profile. A profile is untrusted input
// and gzip expands by orders of magnitude.
const maxProfileBytes = 256 << 20

// pbReader walks a protobuf message. Only the wire types a profile uses are
// understood; anything else is an error, not a guess.
type pbReader struct {
	b []byte
}

func (r *pbReader) done() bool { return len(r.b) == 0 }

func (r *pbReader) varint() (uint64, error) {
	var v uint64
	for i := 0; i < 10 && i < len(r.b); i++ {
		c := r.b[i]
		v |= uint64(c&0x7f) << (7 * uint(i))
		if c < 0x80 {
			r.b = r.b[i+1:]
			return v, nil
		}
	}
	return 0, errors.New("truncated varint")
}

// field returns the next field's number and wire type, and its payload:
// varint is set for wire type 0, data for wire type 2.
func (r *pbReader) field() (num int, wire int, varint uint64, data []byte, err error) {
	tag, err := r.varint()
	if err != nil {
		return 0, 0, 0, nil, err
	}
	num, wire = int(tag>>3), int(tag&7)
	switch wire {
	case 0:
		varint, err = r.varint()
	case 1:
		if len(r.b) < 8 {
			return 0, 0, 0, nil, errors.New("truncated fixed64")
		}
		r.b = r.b[8:]
	case 5:
		if len(r.b) < 4 {
			return 0, 0, 0, nil, errors.New("truncated fixed32")
		}
		r.b = r.b[4:]
	case 2:
		var n uint64
		n, err = r.varint()
		if err == nil {
			if n > uint64(len(r.b)) {
				return 0, 0, 0, nil, errors.New("truncated field")
			}
			data, r.b = r.b[:n], r.b[n:]
		}
	default:
		err = fmt.Errorf("unsupported protobuf wire type %d", wire)
	}
	return num, wire, varint, data, err
}

// ints reads a repeated integer field, packed or not.
func ints(wire int, varint uint64, data []byte) ([]int64, error) {
	if wire == 0 {
		return []int64{int64(varint)}, nil //nolint:gosec // G115: protobuf int64 fields are encoded as their two's-complement varint
	}
	var out []int64
	pr := &pbReader{b: data}
	for !pr.done() {
		v, err := pr.varint()
		if err != nil {
			return nil, err
		}
		out = append(out, int64(v)) //nolint:gosec // G115: as above
	}
	return out, nil
}

type pprofSample struct {
	locs   []int64
	values []int64
}

func parsePprof(b []byte) ([]Call, error) {
	if len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("read pprof gzip: %w", err)
		}
		raw, err := io.ReadAll(io.LimitReader(zr, maxProfileBytes+1))
		if err != nil {
			return nil, fmt.Errorf("read pprof gzip: %w", err)
		}
		if len(raw) > maxProfileBytes {
			return nil, errors.New("pprof profile is larger than 256 MiB uncompressed")
		}
		b = raw
	}

	var (
		samples   []pprofSample
		strs      []string
		types     [][2]int64 // type, unit string indexes
		locFrames = map[int64][]int64{}
		funcName  = map[int64]int64{}
		funcFile  = map[int64]int64{}
	)
	r := &pbReader{b: b}
	for !r.done() {
		num, wire, v, data, err := r.field()
		if err != nil {
			return nil, fmt.Errorf("decode pprof: %w", err)
		}
		switch {
		case num == 6 && wire == 2:
			strs = append(strs, string(data))
		case num == 1 && wire == 2:
			var t [2]int64
			sr := &pbReader{b: data}
			for !sr.done() {
				n, _, sv, _, err := sr.field()
				if err != nil {
					return nil, fmt.Errorf("decode pprof: %w", err)
				}
				switch n {
				case 1:
					t[0] = int64(sv) //nolint:gosec // G115: as above
				case 2:
					t[1] = int64(sv) //nolint:gosec // G115: as above
				}
			}
			types = append(types, t)
		case num == 2 && wire == 2:
			var s pprofSample
			sr := &pbReader{b: data}
			for !sr.done() {
				n, w, sv, sd, err := sr.field()
				if err != nil {
					return nil, fmt.Errorf("decode pprof: %w", err)
				}
				switch n {
				case 1:
					xs, err := ints(w, sv, sd)
					if err != nil {
						return nil, err
					}
					s.locs = append(s.locs, xs...)
				case 2:
					xs, err := ints(w, sv, sd)
					if err != nil {
						return nil, err
					}
					s.values = append(s.values, xs...)
				}
			}
			samples = append(samples, s)
		case num == 4 && wire == 2:
			var id int64
			var frames []int64
			lr := &pbReader{b: data}
			for !lr.done() {
				n, w, sv, sd, err := lr.field()
				if err != nil {
					return nil, fmt.Errorf("decode pprof: %w", err)
				}
				switch {
				case n == 1 && w == 0:
					id = int64(sv) //nolint:gosec // G115: as above
				case n == 4 && w == 2:
					ln := &pbReader{b: sd}
					for !ln.done() {
						m, _, lv, _, err := ln.field()
						if err != nil {
							return nil, fmt.Errorf("decode pprof: %w", err)
						}
						if m == 1 {
							frames = append(frames, int64(lv)) //nolint:gosec // G115: as above
						}
					}
				}
			}
			locFrames[id] = frames
		case num == 5 && wire == 2:
			var id, name, file int64
			fr := &pbReader{b: data}
			for !fr.done() {
				n, _, fv, _, err := fr.field()
				if err != nil {
					return nil, fmt.Errorf("decode pprof: %w", err)
				}
				switch n {
				case 1:
					id = int64(fv) //nolint:gosec // G115: as above
				case 2:
					name = int64(fv) //nolint:gosec // G115: as above
				case 4:
					file = int64(fv) //nolint:gosec // G115: as above
				}
			}
			funcName[id], funcFile[id] = name, file
		}
		_ = v
	}
	if len(samples) == 0 {
		return nil, errors.New("pprof profile has no samples")
	}
	str := func(i int64) string {
		if i < 0 || int(i) >= len(strs) {
			return ""
		}
		return strs[i]
	}

	// The weight is CPU time when the profile has it, else its last value
	// column; the call count is the first column (samples).
	wcol := len(types) - 1
	for i, t := range types {
		if str(t[0]) == "cpu" {
			wcol = i
		}
	}
	if wcol < 0 {
		wcol = 0
	}

	type frame struct{ name, file string }
	var calls []Call
	for _, s := range samples {
		var stack []frame // leaf first, inlined frames expanded
		for _, l := range s.locs {
			for _, fn := range locFrames[l] {
				name := shortGoName(str(funcName[fn]))
				if name == "" {
					continue
				}
				stack = append(stack, frame{name, str(funcFile[fn])})
			}
		}
		var n, w int64
		if len(s.values) > 0 {
			n = s.values[0]
			w = n
			if wcol < len(s.values) {
				w = s.values[wcol]
			}
		}
		if n < 0 || w < 0 {
			continue
		}
		for i := 0; i+1 < len(stack); i++ {
			callee, caller := stack[i], stack[i+1]
			calls = append(calls, Call{
				CallerName: caller.name, CallerFile: caller.file,
				CalleeName: callee.name, CalleeFile: callee.file,
				Calls: n, Weight: w,
			})
		}
	}
	return merge(calls), nil
}

var goClosure = regexp.MustCompile(`^((func|gowrap)\d+|\d+)$`)

// shortGoName reduces a Go symbol such as "github.com/x/y.(*T).Run" to "Run".
// A closure ("Run.func1") is named for the function that contains it, the
// name the index holds.
func shortGoName(full string) string {
	if full == "" {
		return ""
	}
	if i := strings.Index(full, "["); i > 0 { // generic instantiation
		full = full[:i]
	}
	if i := strings.LastIndex(full, "/"); i >= 0 {
		full = full[i+1:]
	}
	parts := strings.Split(full, ".")
	for len(parts) > 1 && goClosure.MatchString(parts[len(parts)-1]) {
		parts = parts[:len(parts)-1]
	}
	return parts[len(parts)-1]
}
