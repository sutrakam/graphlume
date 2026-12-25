// Package repeats finds the part of a tool result the same agent was already
// shown, line for line, and leaves it out.
//
// A block is left out only when at least MinLines lines in a row, and MinBytes
// bytes, are exactly the lines of one earlier result, in the same order. A
// changed, missing or moved line ends the block and is shown, so what is
// new in a result is never hidden.
package repeats

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

const (
	// MinLines and MinBytes are the smallest block left out: below them the
	// note would cost about what it saves, and a block of common lines could
	// be a coincidence.
	MinLines = 20
	MinBytes = 1 << 10
	// MaxAge is how long a result is taken to be still in front of the agent.
	MaxAge = 30 * time.Minute

	maxLines  = 1 << 16 // lines remembered of one agent
	maxPlaces = 8       // places one line is looked for at, the latest
	maxSteps  = 1 << 21 // comparisons made for one result
	minStart  = 4       // a shorter line does not start a block
	saltLen   = 16
)

// block is one stretch of text an agent was shown.
type block struct {
	at    int64 // Unix seconds
	lines []uint64
}

// Memory is what one agent has been shown, as salted hashes of its lines.
type Memory struct {
	salt   [saltLen]byte
	blocks []block
	total  int
	// repeated holds the commands last answered with a part left out, by
	// hash: run again, they are answered whole.
	repeated map[uint64]int64
}

// New is an empty memory.
func New() *Memory {
	m := &Memory{repeated: map[uint64]int64{}}
	_, _ = rand.Read(m.salt[:])
	return m
}

func (m *Memory) hash(line string) uint64 {
	var buf [256]byte
	h := sha256.Sum256(append(append(buf[:0], m.salt[:]...), line...))
	return binary.LittleEndian.Uint64(h[:8])
}

func (m *Memory) hashes(lines []string) []uint64 {
	out := make([]uint64, len(lines))
	for i, l := range lines {
		out[i] = m.hash(strings.TrimSuffix(l, "\r"))
	}
	return out
}

// Shown remembers text the agent was shown.
func (m *Memory) Shown(text string, now time.Time) {
	if text = strings.TrimRight(text, "\n"); text != "" {
		m.add(m.hashes(strings.Split(text, "\n")), now)
	}
}

func (m *Memory) add(lines []uint64, now time.Time) {
	if len(lines) < MinLines || len(lines) > maxLines {
		return // a block is within one result, so a shorter one never matches
	}
	m.blocks = append(m.blocks, block{now.Unix(), lines})
	m.total += len(lines)
	for m.total > maxLines {
		m.total -= len(m.blocks[0].lines)
		m.blocks = m.blocks[1:]
	}
}

// Fold is text without the blocks the agent was already shown, and the bytes
// left out, net of the notes in their place. command is what printed it: run
// again after an answer with a part left out, it is answered whole, and the
// bytes are what that showed a second time, below zero. What Fold returns is
// remembered as shown.
func (m *Memory) Fold(command, text string, now time.Time) (string, int) {
	key := m.hash("\x00" + command)
	body := strings.TrimRight(text, "\n")
	if body == "" {
		return text, 0
	}
	lines := strings.Split(body, "\n")
	hs := m.hashes(lines)
	if at, ok := m.repeated[key]; ok {
		delete(m.repeated, key)
		if now.Unix()-at <= int64(MaxAge/time.Second) {
			twice := 0
			for _, r := range m.find(lines, hs, now) {
				twice += size(lines[r.from : r.from+r.n])
			}
			m.add(hs, now)
			return text, -twice
		}
	}
	runs := m.find(lines, hs, now)
	if len(runs) == 0 {
		m.add(hs, now)
		return text, 0
	}
	var b strings.Builder
	at := 0
	for _, r := range runs {
		// The first and the last line stay, to say which block it is.
		for _, l := range lines[at : r.from+1] {
			b.WriteString(l + "\n")
		}
		fmt.Fprintf(&b, "[GraphLume left out %d lines here: the same lines, unchanged, are in %s. Run the same command again to get them.]\n",
			r.n-2, ago(r.back))
		m.add(hs[at:r.from+1], now)
		at = r.from + r.n - 1
	}
	for _, l := range lines[at:] {
		b.WriteString(l + "\n")
	}
	m.add(hs[at:], now)
	out := strings.TrimSuffix(b.String(), "\n") + text[len(body):]
	m.repeated[key] = now.Unix()
	return out, len(text) - len(out)
}

func ago(back int) string {
	if back <= 1 {
		return "the output just before this one"
	}
	return "an earlier output in this conversation"
}

type run struct{ from, n, back int }

// find is the blocks of lines already shown, first to last, none overlapping.
func (m *Memory) find(lines []string, hs []uint64, now time.Time) []run {
	if len(lines) < MinLines {
		return nil
	}
	want := make(map[uint64]bool, len(hs))
	for _, h := range hs {
		want[h] = true
	}
	type place struct{ block, line int }
	at := map[uint64][]place{}
	since := now.Add(-MaxAge).Unix()
	for b := len(m.blocks) - 1; b >= 0 && m.blocks[b].at >= since; b-- {
		for i, h := range m.blocks[b].lines {
			if want[h] && len(at[h]) < maxPlaces {
				at[h] = append(at[h], place{b, i})
			}
		}
	}
	var out []run
	steps := 0
	for i := 0; i+MinLines <= len(hs) && steps < maxSteps; {
		best, back := 0, 0
		if len(strings.TrimSpace(lines[i])) >= minStart {
			for _, p := range at[hs[i]] {
				had := m.blocks[p.block].lines[p.line:]
				n := 0
				for n < len(had) && i+n < len(hs) && had[n] == hs[i+n] {
					n++
				}
				steps += n + 1
				if n > best {
					best, back = n, len(m.blocks)-p.block
				}
			}
		}
		if best >= MinLines && size(lines[i:i+best]) >= MinBytes {
			out = append(out, run{i, best, back})
			i += best
			continue
		}
		i++
	}
	return out
}

func size(lines []string) (n int) {
	for _, l := range lines {
		n += len(l) + 1
	}
	return n
}
