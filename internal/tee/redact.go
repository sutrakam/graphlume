package tee

import (
	"bytes"
	"errors"
	"io"

	"github.com/satyendrakumarsingh/graphlume/internal/compress"
)

// redactChunk is how much output is redacted at a time. A chunk ends at a
// line's end, and never inside a key block, so that no secret is cut in two.
const redactChunk = 1 << 20

var (
	blockBegin = []byte("-----BEGIN ")
	blockEnd   = []byte("-----END ")
)

// redactingCopy copies src to dst with credentials redacted as it streams,
// by the redactor the shown output goes through.
func redactingCopy(dst io.Writer, src io.Reader) error {
	return chunks(src, func(b []byte) error {
		_, err := io.WriteString(dst, compress.ScrubSecrets(string(b)))
		return err
	})
}

// chunks hands src to f in pieces of at most redactChunk bytes cut where
// chunkEnd says.
func chunks(src io.Reader, f func([]byte) error) error {
	buf := make([]byte, 0, redactChunk)
	read := make([]byte, 64<<10)
	eof := false
	for {
		for !eof && len(buf) < redactChunk {
			n, err := src.Read(read[:min(len(read), redactChunk-len(buf))])
			buf = append(buf, read[:n]...)
			if errors.Is(err, io.EOF) {
				eof = true
			} else if err != nil {
				return err
			}
		}
		if len(buf) == 0 {
			return nil
		}
		cut := len(buf)
		if !eof {
			cut = chunkEnd(buf)
		}
		if err := f(buf[:cut]); err != nil {
			return err
		}
		buf = append(buf[:0], buf[cut:]...)
	}
}

// chunkEnd is where a full buffer is cut: after its last line, and before a
// key block that has begun and not ended. A buffer with neither is taken
// whole; a single line longer than the buffer is redacted in pieces.
func chunkEnd(b []byte) int {
	cut := bytes.LastIndexByte(b, '\n') + 1
	if cut == 0 {
		return len(b)
	}
	if begin := bytes.LastIndex(b[:cut], blockBegin); begin >= 0 && bytes.LastIndex(b[:cut], blockEnd) < begin {
		if line := bytes.LastIndexByte(b[:begin], '\n') + 1; line > 0 {
			return line
		}
	}
	return cut
}

// IsLogName reports a name this package gives a log.
func IsLogName(name string) bool { return logName.MatchString(name) }

// IsRedacted reports output in which the redactor finds nothing left to
// redact, judged in the chunks redactingCopy writes. A log written before logs
// were redacted, or changed since, answers false.
func IsRedacted(src io.Reader) (bool, error) {
	clean := true
	err := chunks(src, func(b []byte) error {
		if s := string(b); compress.ScrubSecrets(s) != s {
			clean = false
			return errStop
		}
		return nil
	})
	if errors.Is(err, errStop) {
		err = nil
	}
	return clean && err == nil, err
}

var errStop = errors.New("stop")
