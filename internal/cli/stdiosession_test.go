package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type rpcErr struct {
	ID    json.RawMessage `json:"id"`
	Error struct {
		Code int `json:"code"`
	} `json:"error"`
}

func repliesFor(t *testing.T, input string) (replies []rpcErr, passed string) {
	t.Helper()
	var out lockedBuf
	sess := newStdioSession(&out)
	got, err := io.ReadAll(newSessionFilter(strings.NewReader(input), sess, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var r rpcErr
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("reply is not JSON: %q", line)
		}
		replies = append(replies, r)
	}
	return replies, string(got)
}

func TestSessionAnswersWhatTheSDKWouldHangUpOn(t *testing.T) {
	parallelTest(t)
	t.Run("empty batch", func(t *testing.T) {
		r, passed := repliesFor(t, "[]\n")
		if len(r) != 1 || r[0].Error.Code != -32600 || string(r[0].ID) != "null" || strings.TrimSpace(passed) != "" {
			t.Errorf("replies %+v passed %q", r, passed)
		}
	})
	t.Run("malformed JSON", func(t *testing.T) {
		r, _ := repliesFor(t, "{not json\n")
		if len(r) != 1 || r[0].Error.Code != -32700 || string(r[0].ID) != "null" {
			t.Errorf("replies %+v", r)
		}
	})
	t.Run("no method", func(t *testing.T) {
		r, passed := repliesFor(t, `{"jsonrpc":"2.0","id":5}`+"\n")
		if len(r) != 1 || r[0].Error.Code != -32600 || string(r[0].ID) != "5" || strings.TrimSpace(passed) != "" {
			t.Errorf("replies %+v passed %q", r, passed)
		}
	})
	t.Run("valid frames pass through", func(t *testing.T) {
		// The notification has no id, so nothing waits for it.
		r, passed := repliesFor(t, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
		if len(r) != 0 || !strings.Contains(passed, "initialized") {
			t.Errorf("replies %+v passed %q", r, passed)
		}
	})
}

// End of input must not end the session while a request is unanswered.
func TestSessionEndOfInputWaitsForAnswers(t *testing.T) {
	parallelTest(t)
	var out lockedBuf
	sess := newStdioSession(&out)
	f := newSessionFilter(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n"), sess, nil)

	buf := make([]byte, 4096)
	if _, err := f.Read(buf); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_, err := f.Read(buf) // end of input
		if !errors.Is(err, io.EOF) {
			t.Errorf("want EOF, got %v", err)
		}
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("end of input was reported with a request unanswered")
	case <-time.After(150 * time.Millisecond):
	}
	if _, err := sess.Writer().Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("end of input was never reported after the answer")
	}
}

// repliesAt is repliesFor on a session whose initialize negotiated version
// (empty: before initialize).
func repliesAt(t *testing.T, version, input string) (replies []rpcErr, passed string) {
	t.Helper()
	var out lockedBuf
	sess := newStdioSession(&out)
	sess.negotiated = version
	got, err := io.ReadAll(newSessionFilter(strings.NewReader(input), sess, nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if line == "" {
			continue
		}
		var r rpcErr
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("reply is not JSON: %q", line)
		}
		replies = append(replies, r)
	}
	return replies, string(got)
}

// One well-formed JSON frame the SDK's decoder refuses must be answered, not
// end the session (E2E D2): the SDK turns every read error into an exit.
func TestSessionAnswersFramesTheSDKDecoderRefuses(t *testing.T) {
	parallelTest(t)
	const call = `{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"symbol"}}`
	cases := []struct {
		name, version, input, wantID string
	}{
		{"batch at 2025-06-18", "2025-06-18", "[" + call + "]\n", "null"},
		{"batch of one notification at 2025-06-18", "2025-06-18", `[{"jsonrpc":"2.0","method":"notifications/initialized"}]` + "\n", "null"},
		{"object id", "", `{"jsonrpc":"2.0","id":{"a":1},"method":"tools/call"}` + "\n", "null"},
		{"array id", "", `{"jsonrpc":"2.0","id":[1],"method":"tools/call"}` + "\n", "null"},
		{"bool id", "", `{"jsonrpc":"2.0","id":true,"method":"tools/call"}` + "\n", "null"},
		{"version 1.0", "", `{"jsonrpc":"1.0","id":51,"method":"tools/call"}` + "\n", "51"},
		{"no version", "", `{"id":52,"method":"tools/call"}` + "\n", "52"},
		{"bad element in an allowed batch", "2025-03-26", `[{"jsonrpc":"1.0","id":7,"method":"ping"}]` + "\n", "null"},
		{"duplicate ids in an allowed batch", "2025-03-26", `[{"jsonrpc":"2.0","id":7,"method":"ping"},{"jsonrpc":"2.0","id":7,"method":"ping"}]` + "\n", "null"},
		// E2E D10: ids the SDK would alter or drop are refused, echoing the
		// client's own id so it can match the answer.
		{"fractional id", "", `{"jsonrpc":"2.0","id":1.5,"method":"ping"}` + "\n", "1.5"},
		{"id beyond int64", "", `{"jsonrpc":"2.0","id":1180591620717411303424,"method":"ping"}` + "\n", "1180591620717411303424"},
		{"exponent id", "", `{"jsonrpc":"2.0","id":1e2,"method":"ping"}` + "\n", "1e2"},
		{"negative zero id", "", `{"jsonrpc":"2.0","id":-0,"method":"ping"}` + "\n", "-0"},
		{"null id on a request", "", `{"jsonrpc":"2.0","id":null,"method":"ping"}` + "\n", "null"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, passed := repliesAt(t, c.version, c.input)
			if len(r) != 1 || r[0].Error.Code != -32600 || string(r[0].ID) != c.wantID {
				t.Fatalf("want one -32600 reply with id %s, got %+v", c.wantID, r)
			}
			if strings.TrimSpace(passed) != "" {
				t.Errorf("the refused frame reached the SDK: %q", passed)
			}
		})
	}
	t.Run("batch at 2025-03-26 passes", func(t *testing.T) {
		// A notification, so end of input does not wait for an answer.
		const note = `[{"jsonrpc":"2.0","method":"notifications/initialized"}]`
		r, passed := repliesAt(t, "2025-03-26", note+"\n")
		if len(r) != 0 || !strings.Contains(passed, note) {
			t.Errorf("replies %+v passed %q", r, passed)
		}
	})
}

// A second request with an id still in flight is refused with that id, and
// the refusal does not count as the first request's answer (E2E D10).
func TestSessionRefusesAnIDStillInFlight(t *testing.T) {
	parallelTest(t)
	var out lockedBuf
	sess := newStdioSession(&out)
	const req = `{"jsonrpc":"2.0","id":7,"method":"ping"}`
	if !sess.admit([]byte(req)) {
		t.Fatal("the first request was refused")
	}
	if sess.admit([]byte(req)) {
		t.Fatal("a second request with an id in flight reached the SDK")
	}
	var r rpcErr
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &r); err != nil || r.Error.Code != -32600 || string(r.ID) != "7" {
		t.Fatalf("want one -32600 reply with id 7, got %q", out.String())
	}
	sess.mu.Lock()
	_, still := sess.pending["7"]
	sess.mu.Unlock()
	if !still {
		t.Fatal("the refusal was taken for the answer to the request in flight")
	}
	_, _ = sess.Writer().Write([]byte(`{"jsonrpc":"2.0","id":7,"result":{}}` + "\n"))
	if !sess.admit([]byte(req)) {
		t.Fatal("the id was not free again once its request was answered")
	}
	// A batch that reuses an id in flight is refused whole, and claims nothing.
	sess2 := newStdioSession(io.Discard)
	sess2.negotiated = "2025-03-26"
	sess2.admit([]byte(req))
	if sess2.admit([]byte(`[{"jsonrpc":"2.0","id":8,"method":"ping"},` + req + `]`)) {
		t.Fatal("a batch reusing an id in flight reached the SDK")
	}
	if _, claimed := sess2.pending["8"]; claimed {
		t.Fatal("a refused batch claimed its other ids")
	}
}

// The version an initialize asks for is the one the SDK negotiates when it
// supports it, and a newer one otherwise; the first initialize decides.
func TestSessionNotesTheNegotiatedVersion(t *testing.T) {
	parallelTest(t)
	for asked, want := range map[string]string{
		"2025-03-26": "2025-03-26", "2024-11-05": "2024-11-05", "2025-06-18": "2025-06-18",
		"2025-11-25": "2025-11-25", "1999-01-01": batchlessProtocolVersion, "": batchlessProtocolVersion,
	} {
		sess := newStdioSession(io.Discard)
		sess.noteInitialize(json.RawMessage(`{"protocolVersion":"` + asked + `"}`))
		sess.noteInitialize(json.RawMessage(`{"protocolVersion":"2024-11-05"}`))
		if got := sess.protocolVersion(); got != want {
			t.Errorf("asked %q: negotiated %q, want %q", asked, got, want)
		}
	}
}
