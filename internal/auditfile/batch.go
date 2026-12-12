package auditfile

import (
	"bytes"
	"errors"
	"sync"
	"time"
)

// batchQueue bounds the lines waiting for the writer goroutine; a Write past
// it is dropped and counted, as a lock timeout is.
const batchQueue = 4096

// batchMax caps the bytes written under one lock acquisition.
const batchMax = 256 << 10

// Batcher writes lines on one goroutine, as many as are waiting under one
// lock acquisition, so a burst of tool calls costs one lock, not one each.
// Every line is either written or counted in the Writer's Dropped: a line the
// queue cannot take, a batch whose lock stayed busy, and a Write after Close.
type Batcher struct {
	w    *Writer
	ch   chan []byte
	done chan struct{}

	mu     sync.RWMutex // read-held by Write, so Close never races a send
	closed bool
}

// NewBatcher starts a batcher over w.
func NewBatcher(w *Writer) *Batcher {
	b := &Batcher{w: w, ch: make(chan []byte, batchQueue), done: make(chan struct{})}
	go b.loop()
	return b
}

// Write queues one whole line. It never blocks.
func (b *Batcher) Write(p []byte) (int, error) {
	line := append([]byte(nil), p...)
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		b.w.dropped.Add(1)
		return len(p), nil
	}
	select {
	case b.ch <- line:
	default:
		b.w.dropped.Add(1)
	}
	return len(p), nil
}

func (b *Batcher) loop() {
	defer close(b.done)
	var buf bytes.Buffer
	for line := range b.ch {
		buf.Reset()
		buf.Write(line)
	more:
		for buf.Len() < batchMax {
			select {
			case l, ok := <-b.ch:
				if !ok {
					break more
				}
				buf.Write(l)
			default:
				break more
			}
		}
		// A failed batch is already counted in Dropped by WriteBatch.
		_, _ = b.w.WriteBatch(buf.Bytes())
	}
}

// Close writes what is queued, records the drops in the shared count and
// stops. It is safe to call more than once.
func (b *Batcher) Close() error {
	b.mu.Lock()
	if !b.closed {
		b.closed = true
		close(b.ch)
	}
	b.mu.Unlock()
	<-b.done
	// Flush needs the lock too, and may meet the same contention that
	// dropped lines. A count of tries scales with LockWait, which can be a
	// few milliseconds; a peer's batch on a loaded machine outlasts that, so
	// Close keeps trying for closeFlushWait before the count is given up.
	deadline := time.Now().Add(closeFlushWait)
	for {
		err := b.w.Flush()
		if err == nil || !errors.Is(err, ErrLockTimeout) || !time.Now().Before(deadline) {
			return err
		}
	}
}

// closeFlushWait bounds how long Close tries to record the drop count past a
// busy lock.
const closeFlushWait = 5 * time.Second
