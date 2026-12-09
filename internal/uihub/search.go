package uihub

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/satyendrakumarsingh/graphlume/internal/restapi"
)

const (
	// hubSearchFanOut is how many projects one hub search asks at a time.
	// Each one asked holds a runtime from the pool for its answer, so a hub
	// with many attached projects does not open them all at once.
	hubSearchFanOut = 6
	// hubSearchRRFK is the reciprocal rank fusion constant: an item's score
	// is the sum of 1/(k+rank) over the lists it is in. A large k keeps one
	// project's first hit from drowning every other project's answer.
	hubSearchRRFK = 60
	// hubSearchDefaultLimit and hubSearchMaxLimit bound the merged answer;
	// each project is asked for the same number.
	hubSearchDefaultLimit = 20
	hubSearchMaxLimit     = 100
)

// hubSearchItem is one project's search item with where it came from and its
// fused score. The item's own fields are kept as the project sent them.
type hubSearchItem struct {
	project string
	rank    int
	score   float64
	order   int // the project's position in the catalog, for stable ties
	fields  map[string]json.RawMessage
}

func (i hubSearchItem) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(i.fields)+3)
	for k, v := range i.fields {
		out[k] = v
	}
	out["project"] = i.project
	out["rank"] = i.rank
	out["score"] = i.score
	return json.Marshal(out)
}

// hubSearchProject is how one project answered: how many items it gave with
// its own framing of them (truncated, index status, notes, verdict), or its
// refusal code and message (no_index, path_missing, unknown_tool, …).
type hubSearchProject struct {
	Project         string          `json:"project"`
	Count           int             `json:"count"`
	Code            string          `json:"code,omitempty"`
	Error           string          `json:"error,omitempty"`
	Truncated       bool            `json:"truncated,omitempty"`
	TruncatedReason string          `json:"truncated_reason,omitempty"`
	IndexStatus     string          `json:"index_status,omitempty"`
	Notes           []string        `json:"notes,omitempty"`
	Verdict         json.RawMessage `json:"verdict,omitempty"`
}

// search answers GET /api/v1/hub/search?q=…&limit=…: the search tool asked of
// the attached projects, at most hubSearchFanOut at a time and each through
// the runtime pool like a page's own request, with the lists merged by
// reciprocal rank fusion. A project that cannot answer is named in projects
// with its code; the others still answer.
//
// No more projects are asked than the pool keeps open, those already open
// first (searchOrder): asking every one of a larger set would open each and
// close the others, on every query. A project left out is named with the
// code not_searched and the answer is truncated.
func (s *server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeErr(w, http.StatusBadRequest, "say what to search for: /api/v1/hub/search?q=<terms>", map[string]any{"code": "bad_request"})
		return
	}
	limit := hubSearchDefaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, "limit must be a whole number from 1 to "+strconv.Itoa(hubSearchMaxLimit), map[string]any{"code": "bad_request"})
			return
		}
		limit = min(n, hubSearchMaxLimit)
	}
	ps, err := s.Catalog.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}
	var ids []string
	for _, p := range ps {
		if p.Attached {
			ids = append(ids, p.ID)
		}
	}
	ids, skipped := s.searchOrder(ids)
	args, err := json.Marshal(map[string]any{"query": q, "limit": limit})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error(), nil)
		return
	}

	answers := make([]hubSearchProject, len(ids))
	lists := make([][]map[string]json.RawMessage, len(ids))
	sem := make(chan struct{}, hubSearchFanOut)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// net/http recovers only its own handler goroutine, so a panic
			// here (serveAPI re-panics one that began its answer) would end
			// the hub. One project's failure stays that project's answer.
			defer func() {
				if v := recover(); v != nil {
					answers[i] = hubSearchProject{Project: id, Code: "internal", Error: fmt.Sprintf("%s: internal error: %v", id, v)}
					lists[i] = nil
				}
			}()
			select {
			case sem <- struct{}{}:
			case <-r.Context().Done():
				answers[i] = hubSearchProject{Project: id, Code: "canceled", Error: r.Context().Err().Error()}
				return
			}
			defer func() { <-sem }()
			answers[i], lists[i] = s.searchOne(r, id, args)
		}()
	}
	wg.Wait()

	items := fuseRanks(ids, lists)
	// The merged answer is complete only when every project's was: each was
	// asked for limit items, so one that stopped there may hold more.
	truncated := len(items) > limit
	if truncated {
		items = items[:limit]
	}
	for _, a := range answers {
		truncated = truncated || a.Truncated
	}
	for _, id := range skipped {
		answers = append(answers, hubSearchProject{Project: id, Code: "not_searched",
			Error: fmt.Sprintf("%s was not searched: more projects are attached than the hub keeps open (%d); open it, or search inside it", id, s.Runtimes.Max())})
		truncated = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"query":     q,
		"items":     items,
		"projects":  answers,
		"truncated": truncated,
	})
}

// searchOrder splits the attached projects into those a hub search asks and
// those it leaves out: the ones with an open runtime first, then the rest in
// catalog order, up to the number of runtimes the pool keeps open.
func (s *server) searchOrder(ids []string) (asked, skipped []string) {
	keep := s.Runtimes.Max()
	if len(ids) <= keep {
		return ids, nil
	}
	var open, cold []string
	for _, id := range ids {
		if s.Runtimes.Open(id) {
			open = append(open, id)
		} else {
			cold = append(cold, id)
		}
	}
	all := append(open, cold...)
	return all[:keep], all[keep:]
}

// searchOne asks one project's search tool through serveAPI, so the project
// gets the same checks, pool and refusals as a page's own request.
func (s *server) searchOne(r *http.Request, id string, args []byte) (hubSearchProject, []map[string]json.RawMessage) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, restapi.BasePath+"/tools/search", bytes.NewReader(args))
	if err != nil {
		return hubSearchProject{Project: id, Code: "internal", Error: err.Error()}, nil
	}
	req.Host = r.Host
	req.RemoteAddr = r.RemoteAddr
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	rec := &bufferWriter{header: http.Header{}, code: http.StatusOK}
	s.serveAPI(rec, restapi.WithPrefix(req, "/p/"+url.PathEscape(id)), id, req.URL.Path)

	var body struct {
		Result struct {
			Items           []map[string]json.RawMessage `json:"items"`
			Truncated       bool                         `json:"truncated"`
			TruncatedReason string                       `json:"truncated_reason"`
			IndexStatus     string                       `json:"index_status"`
			Notes           []string                     `json:"notes"`
			Verdict         json.RawMessage              `json:"verdict"`
		} `json:"result"`
		IsError bool            `json:"is_error"`
		Text    string          `json:"text"`
		Code    string          `json:"code"`
		Error   json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(rec.buf.Bytes(), &body); err != nil {
		return hubSearchProject{Project: id, Code: "bad_answer", Error: "the project's answer is not JSON"}, nil
	}
	if rec.code != http.StatusOK {
		code, msg := errorCode(body.Code, body.Error, rec.code)
		return hubSearchProject{Project: id, Code: code, Error: msg}, nil
	}
	if body.IsError {
		return hubSearchProject{Project: id, Code: "tool_error", Error: body.Text}, nil
	}
	res := body.Result
	return hubSearchProject{
		Project: id, Count: len(res.Items),
		Truncated: res.Truncated, TruncatedReason: res.TruncatedReason,
		IndexStatus: res.IndexStatus, Notes: res.Notes, Verdict: res.Verdict,
	}, res.Items
}

// errorCode is the code and message of a refusal: a hub error carries them
// as "code" and "error": "…", a tool endpoint error as "error": {"code",
// "message"}. A refusal that names no code is "http_<status>", so it never
// reads as a project with no matches.
func errorCode(top string, raw json.RawMessage, status int) (code, msg string) {
	code = top
	var s string
	if json.Unmarshal(raw, &s) == nil {
		msg = s
	} else {
		var o struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &o) == nil {
			msg = o.Message
			if code == "" {
				code = o.Code
			}
		}
	}
	if code == "" {
		code = "http_" + strconv.Itoa(status)
	}
	if msg == "" {
		msg = "the project answered " + strconv.Itoa(status)
	}
	return code, msg
}

// fuseRanks merges ranked lists by reciprocal rank fusion. Lists from
// different projects never share an item, so an item's score is 1/(k+rank)
// in its own list; a repeat inside one list adds to the first. Ties go to the
// earlier rank, then the project listed first.
func fuseRanks(ids []string, lists [][]map[string]json.RawMessage) []hubSearchItem {
	var out []hubSearchItem
	for pi, list := range lists {
		seen := map[string]int{}
		for i, fields := range list {
			rank := i + 1
			score := 1.0 / float64(hubSearchRRFK+rank)
			key := string(fields["kind"]) + "\x00" + string(fields["path"]) + "\x00" + string(fields["name"]) + "\x00" + string(fields["line"])
			if j, ok := seen[key]; ok {
				out[j].score += score
				continue
			}
			seen[key] = len(out)
			out = append(out, hubSearchItem{project: ids[pi], rank: rank, score: score, order: pi, fields: fields})
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].score != out[b].score {
			return out[a].score > out[b].score
		}
		if out[a].rank != out[b].rank {
			return out[a].rank < out[b].rank
		}
		return out[a].order < out[b].order
	})
	return out
}

// bufferWriter keeps a response in memory, for an answer the hub reads
// before it sends its own.
type bufferWriter struct {
	header http.Header
	code   int
	buf    bytes.Buffer
	wrote  bool
}

func (b *bufferWriter) Header() http.Header { return b.header }

func (b *bufferWriter) WriteHeader(code int) {
	if !b.wrote {
		b.code, b.wrote = code, true
	}
}

func (b *bufferWriter) Write(p []byte) (int, error) {
	b.wrote = true
	return b.buf.Write(p)
}
