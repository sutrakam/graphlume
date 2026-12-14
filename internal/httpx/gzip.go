// Package httpx holds HTTP middleware shared by GraphLume's servers.
package httpx

import (
	"bytes"
	"compress/gzip"
	"net/http"
	"strconv"
	"strings"
)

// gzipMinBytes is the size a JSON body must exceed before it is compressed;
// smaller bodies cost more to compress than they save.
const gzipMinBytes = 1024

// Gzip compresses JSON bodies over 1 KB and server-sent event streams for
// clients that send Accept-Encoding: gzip. Event streams are compressed from
// the first byte and flushed with every Flush, so a live feed stays live.
// Other content types, and requests that do not accept gzip, pass untouched.
func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !acceptsGzip(r) || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Add("Vary", "Accept-Encoding")
		gw := &gzipWriter{ResponseWriter: w}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.ToLower(params), " ", "")
		if v, ok := strings.CutPrefix(q, "q="); ok {
			f, err := strconv.ParseFloat(v, 64)
			return err != nil || f > 0
		}
		return true
	}
	return false
}

// AcceptsGzip reports whether r accepts a gzip-encoded response: the same
// test Gzip makes, for a handler that keeps its own precompressed copy.
func AcceptsGzip(r *http.Request) bool { return acceptsGzip(r) }

type gzipWriter struct {
	http.ResponseWriter
	status  int
	started bool // headers sent
	zw      *gzip.Writer
	buf     bytes.Buffer // JSON held back until its size is known
}

func (g *gzipWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }

func (g *gzipWriter) WriteHeader(code int) {
	if g.status == 0 {
		g.status = code
	}
}

func (g *gzipWriter) kind() string {
	h := g.Header()
	if h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" {
		return ""
	}
	ct := strings.ToLower(h.Get("Content-Type"))
	switch {
	case strings.HasPrefix(ct, "text/event-stream"):
		return "stream"
	case strings.HasPrefix(ct, "application/json"):
		return "json"
	}
	return ""
}

func (g *gzipWriter) Write(p []byte) (int, error) {
	if g.started {
		if g.zw != nil {
			return g.zw.Write(p)
		}
		return g.ResponseWriter.Write(p)
	}
	switch g.kind() {
	case "stream":
		g.begin(true)
		return g.zw.Write(p)
	case "json":
		g.buf.Write(p)
		if g.buf.Len() > gzipMinBytes {
			g.begin(true)
			_, err := g.zw.Write(g.buf.Bytes())
			g.buf.Reset()
			return len(p), err
		}
		return len(p), nil
	}
	g.begin(false)
	return g.ResponseWriter.Write(p)
}

// begin sends the headers, compressing when asked.
func (g *gzipWriter) begin(compress bool) {
	g.started = true
	h := g.Header()
	if compress {
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
	}
	status := g.status
	if status == 0 {
		status = http.StatusOK
	}
	g.ResponseWriter.WriteHeader(status)
	if compress {
		g.zw = gzip.NewWriter(g.ResponseWriter)
	}
}

// Flush pushes buffered output to the client. A held-back JSON body is sent
// as it is: a handler that flushes wants it delivered now. An event stream
// flushed before its first write (to send its headers) is compressed from
// the start, as one written first is.
func (g *gzipWriter) Flush() {
	if !g.started {
		switch k := g.kind(); {
		case k == "stream":
			g.begin(true)
		case k == "" && g.buf.Len() == 0:
			// Nothing written yet and not a compressible type: leave the
			// decision to the first Write.
			return
		default:
			g.begin(false)
			_, _ = g.ResponseWriter.Write(g.buf.Bytes())
			g.buf.Reset()
		}
	}
	if g.zw != nil {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) finish() {
	if !g.started {
		// A short JSON body, or no body: send it as it is.
		g.begin(false)
		_, _ = g.ResponseWriter.Write(g.buf.Bytes())
		return
	}
	if g.zw != nil {
		_ = g.zw.Close()
	}
}
