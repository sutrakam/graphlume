package auditfile

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	otlpQueue   = 1024
	otlpBatch   = 256
	otlpTimeout = 5 * time.Second
	otlpFlush   = time.Second
)

// otlpAttr is one OTLP attribute: key and a typed value.
type otlpAttr struct {
	Key   string         `json:"key"`
	Value map[string]any `json:"value"`
}

// BuildOTLP is audit JSON lines as an OTLP/HTTP JSON logs request body
// (ExportLogsServiceRequest). Each line is one log record: the body is the
// line, the time is its time field, the severity follows the outcome (ok is
// INFO, tool_error WARN, protocol_error ERROR) and every top-level field is an
// attribute named graphlume.<field>; integers are intValue, booleans
// boolValue, strings stringValue, anything nested a JSON stringValue.
func BuildOTLP(lines [][]byte, service string) ([]byte, error) {
	records := make([]map[string]any, 0, len(lines))
	for _, raw := range lines {
		raw = bytes.TrimRight(raw, "\r\n")
		var f map[string]any
		if json.Unmarshal(raw, &f) != nil {
			continue
		}
		ts := time.Now()
		if s, ok := f["time"].(string); ok {
			if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
				ts = t
			}
		}
		sevNum, sevText := 9, "INFO"
		switch f["outcome"] {
		case "tool_error":
			sevNum, sevText = 13, "WARN"
		case "protocol_error":
			sevNum, sevText = 17, "ERROR"
		}
		keys := make([]string, 0, len(f))
		for k := range f {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		attrs := make([]otlpAttr, 0, len(keys))
		for _, k := range keys {
			attrs = append(attrs, otlpAttr{Key: "graphlume." + k, Value: otlpValue(f[k])})
		}
		records = append(records, map[string]any{
			"timeUnixNano":         strconv.FormatInt(ts.UnixNano(), 10),
			"observedTimeUnixNano": strconv.FormatInt(time.Now().UnixNano(), 10),
			"severityNumber":       sevNum,
			"severityText":         sevText,
			"body":                 map[string]any{"stringValue": string(raw)},
			"attributes":           attrs,
		})
	}
	req := map[string]any{"resourceLogs": []any{map[string]any{
		"resource": map[string]any{"attributes": []otlpAttr{
			{Key: "service.name", Value: map[string]any{"stringValue": service}},
		}},
		"scopeLogs": []any{map[string]any{
			"scope":      map[string]any{"name": "graphlume.audit"},
			"logRecords": records,
		}},
	}}}
	return json.Marshal(req)
}

func otlpValue(v any) map[string]any {
	switch x := v.(type) {
	case string:
		return map[string]any{"stringValue": x}
	case bool:
		return map[string]any{"boolValue": x}
	case float64:
		if x == float64(int64(x)) {
			return map[string]any{"intValue": strconv.FormatInt(int64(x), 10)}
		}
		return map[string]any{"doubleValue": x}
	default:
		b, _ := json.Marshal(x)
		return map[string]any{"stringValue": string(b)}
	}
}

// OTLPSink posts audit lines to an OTLP/HTTP collector's logs endpoint. Lines
// are queued and sent in batches by one goroutine; a full queue or a failed
// post drops the lines (Dropped counts them), never the tool call.
type OTLPSink struct {
	url, service string
	client       *http.Client
	ch           chan []byte
	done         chan struct{}

	mu     sync.RWMutex
	closed bool
	drops  dropCount
}

// NewOTLPSink returns a sink for endpoint, the collector's base URL
// (http://host:4318): lines go to its /v1/logs. An endpoint that already ends
// in /v1/logs is used as given.
func NewOTLPSink(endpoint, service string) (*OTLPSink, error) {
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		return nil, fmt.Errorf("otlp endpoint %q: want an http:// or https:// URL", endpoint)
	}
	u := strings.TrimRight(endpoint, "/")
	if !strings.HasSuffix(u, "/v1/logs") {
		u += "/v1/logs"
	}
	s := &OTLPSink{url: u, service: service, client: &http.Client{Timeout: otlpTimeout},
		ch: make(chan []byte, otlpQueue), done: make(chan struct{})}
	go s.loop()
	return s, nil
}

// Emit queues each line. It never blocks.
func (s *OTLPSink) Emit(lines []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range bytes.Split(bytes.TrimRight(lines, "\n"), []byte("\n")) {
		if len(bytes.TrimSpace(l)) == 0 {
			continue
		}
		if s.closed {
			s.drops.add(1)
			continue
		}
		select {
		case s.ch <- append([]byte(nil), l...):
		default:
			s.drops.add(1)
		}
	}
}

// Dropped is how many lines were not delivered.
func (s *OTLPSink) Dropped() uint64 { return s.drops.load() }

// SetDropNotice runs f once, on the first line the sink drops.
func (s *OTLPSink) SetDropNotice(f func()) { s.drops.set(f) }

func (s *OTLPSink) loop() {
	defer close(s.done)
	tick := time.NewTicker(otlpFlush)
	defer tick.Stop()
	var batch [][]byte
	flush := func() {
		if len(batch) == 0 {
			return
		}
		if s.post(batch) != nil {
			s.drops.add(uint64(len(batch)))
		}
		batch = batch[:0]
	}
	for {
		select {
		case l, ok := <-s.ch:
			if !ok {
				flush()
				return
			}
			batch = append(batch, l)
			if len(batch) >= otlpBatch {
				flush()
			}
		case <-tick.C:
			flush()
		}
	}
}

func (s *OTLPSink) post(lines [][]byte) error {
	body, err := BuildOTLP(lines, s.service)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), otlpTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("otlp collector answered %s", resp.Status)
	}
	return nil
}

// Close sends what is queued and stops.
func (s *OTLPSink) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
	s.mu.Unlock()
	<-s.done
	return nil
}
