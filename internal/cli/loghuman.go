package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
)

// humanLogHandler writes log records for a person at a terminal: a warning
// reads as every command's warnings read (⚠, yellow, the message first) with
// its fields dim after it, instead of "time=… level=WARN msg=…". It clears
// the current line first, so a record never lands in the middle of a
// spinner. Piped stderr, --json and --verbose keep the structured handler.
type humanLogHandler struct {
	w     io.Writer
	min   slog.Level
	attrs []slog.Attr
	group string
	mu    *sync.Mutex
}

func newHumanLogHandler(w io.Writer, min slog.Level) *humanLogHandler {
	return &humanLogHandler{w: w, min: min, mu: &sync.Mutex{}}
}

func (h *humanLogHandler) Enabled(_ context.Context, l slog.Level) bool { return l >= h.min }

func (h *humanLogHandler) Handle(_ context.Context, r slog.Record) error {
	mark := ansiCyan + "ℹ" + ansiReset
	switch {
	case r.Level >= slog.LevelError:
		mark = ansiRed + "✘" + ansiReset
	case r.Level >= slog.LevelWarn:
		mark = ansiYellow + "⚠" + ansiReset
	case r.Level < slog.LevelInfo:
		mark = ansiDim + "·" + ansiReset
	}
	var fields []string
	add := func(a slog.Attr) {
		a.Value = a.Value.Resolve()
		if a.Equal(slog.Attr{}) {
			return
		}
		key := a.Key
		if h.group != "" {
			key = h.group + "." + key
		}
		fields = append(fields, key+"="+fmt.Sprint(a.Value.Any()))
	}
	for _, a := range h.attrs {
		add(a)
	}
	r.Attrs(func(a slog.Attr) bool { add(a); return true })
	msg := r.Message
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
	}
	line := ansiClear + mark + " " + msg
	if len(fields) > 0 {
		line += " " + dimText("("+strings.Join(fields, ", ")+")")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := io.WriteString(h.w, line+"\n")
	return err
}

func (h *humanLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	c := *h
	c.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &c
}

func (h *humanLogHandler) WithGroup(name string) slog.Handler {
	c := *h
	if c.group != "" {
		name = c.group + "." + name
	}
	c.group = name
	return &c
}
