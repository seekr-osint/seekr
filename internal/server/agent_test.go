package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// fakeModel answers chat completions with a scripted list of replies.
type fakeModel struct {
	mu       sync.Mutex
	replies  []string // JSON of choices[0].message
	requests []chatRequest
	auth     string
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/chat/completions" {
		http.NotFound(w, r)
		return
	}
	var req chatRequest
	b, _ := io.ReadAll(r.Body)
	json.Unmarshal(b, &req)
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.auth = r.Header.Get("Authorization")
	msg := `{"role":"assistant","content":"Nothing more to do."}`
	if len(f.replies) > 0 {
		msg, f.replies = f.replies[0], f.replies[1:]
	}
	f.mu.Unlock()
	io.WriteString(w, `{"choices":[{"message":`+msg+`,"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":10}}`)
}

func modelToolCall(id, name string, args map[string]any) string {
	a, _ := json.Marshal(args)
	b, _ := json.Marshal(map[string]any{"role": "assistant", "content": "", "tool_calls": []map[string]any{
		{"id": id, "type": "function", "function": map[string]any{"name": name, "arguments": string(a)}}}})
	return string(b)
}

func waitAgentRun(t *testing.T, e *testEnv, id string) store.AgentRun {
	t.Helper()
	var run store.AgentRun
	for i := 0; i < 100; i++ {
		e.do("GET", "/api/ai-runs/"+id, nil, &run)
		if run.Status != store.AgentRunning {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run did not finish: %+v", run)
	return run
}

func TestAgentRun(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane Doe"}, &p)

	fm := &fakeModel{replies: []string{
		modelToolCall("c1", "get_person", map[string]any{"person_id": p.ID}),
		modelToolCall("c2", "add_ai_log", map[string]any{"person_id": p.ID, "text": "Searched X and Y; nothing confirmed."}),
		`{"role":"assistant","content":"Summary: added a report."}`,
	}}
	model := httptest.NewServer(fm)
	defer model.Close()

	var st map[string]any
	e.do("GET", "/api/ai/status", nil, &st)
	if st["configured"] != false {
		t.Errorf("status before setup: %+v", st)
	}
	if code := e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, nil); code != http.StatusBadRequest {
		t.Errorf("run without a model should fail: %d", code)
	}
	e.do("PUT", "/api/settings", map[string]any{"ai_base_url": model.URL + "/v1/chat/completions", "ai_api_key": "sk-test", "ai_model": "org/test-model"}, nil)

	var run store.AgentRun
	if code := e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{"focus": "current employer"}, &run); code != http.StatusCreated {
		t.Fatalf("start: %d", code)
	}
	run = waitAgentRun(t, e, run.ID)
	if run.Status != store.AgentDone || run.Steps != 2 || run.Summary != "Summary: added a report." || run.TokensIn != 300 {
		t.Fatalf("run: %+v", run)
	}
	if len(run.Log) != 2 || run.Log[0].Tool != "get_person" || !run.Log[0].OK || run.Log[1].Tool != "add_ai_log" {
		t.Errorf("log: %+v", run.Log)
	}
	if fm.auth != "Bearer sk-test" {
		t.Errorf("auth header: %q", fm.auth)
	}
	first := fm.requests[0]
	if first.Model != "org/test-model" || len(first.Tools) == 0 || !strings.Contains(first.Messages[1].Content, "current employer") {
		t.Errorf("first request: model=%s tools=%d", first.Model, len(first.Tools))
	}
	second := fm.requests[1]
	last := second.Messages[len(second.Messages)-1]
	if last.Role != "tool" || last.ToolCallID != "c1" || !strings.Contains(last.Content, "untrusted-data") || !strings.Contains(last.Content, "Jane Doe") {
		t.Errorf("tool result message: %+v", last)
	}
	var person store.Person
	e.do("GET", "/api/people/"+p.ID, nil, &person)
	if person.Notes != "" {
		t.Errorf("the report must not end up in the notes: %q", person.Notes)
	}
	var log []store.AILogEntry
	e.do("GET", "/api/people/"+p.ID+"/ai-log", nil, &log)
	if len(log) != 1 || log[0].Source != "ai:seekr-agent-test-model" || !strings.Contains(log[0].Text, "nothing confirmed") {
		t.Errorf("AI log: %+v", log)
	}

	// Connection test: the model calls the ping tool.
	fm.replies = []string{modelToolCall("t", "ping", map[string]any{"message": "hi"})}
	var test map[string]any
	e.do("POST", "/api/ai/test", nil, &test)
	if test["ok"] != true || test["tool_calling"] != true {
		t.Errorf("test: %+v", test)
	}

	// A model without tool support answers with nothing.
	fm.replies = []string{`{"role":"assistant","content":""}`}
	e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, &run)
	if run = waitAgentRun(t, e, run.ID); run.Status != store.AgentFailed || !strings.Contains(run.Error, "tool calling") {
		t.Errorf("empty answer: %+v", run)
	}

	var runs []store.AgentRun
	e.do("GET", "/api/people/"+p.ID+"/ai-runs", nil, &runs)
	if len(runs) != 2 {
		t.Errorf("runs: %d", len(runs))
	}
}

func TestAgentStop(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	// The model keeps asking for tools until stopped.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		io.WriteString(w, `{"choices":[{"message":`+modelToolCall("x", "get_person", map[string]any{"person_id": p.ID})+`}]}`)
	}))
	defer slow.Close()
	e.do("PUT", "/api/settings", map[string]any{"ai_base_url": slow.URL + "/v1", "ai_model": "m"}, nil)
	var run store.AgentRun
	e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, &run)
	if code := e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, nil); code != http.StatusConflict {
		t.Errorf("second concurrent run: %d", code)
	}
	time.Sleep(250 * time.Millisecond)
	e.do("POST", "/api/ai-runs/"+run.ID+"/stop", nil, nil)
	if run = waitAgentRun(t, e, run.ID); run.Status != store.AgentStopped || run.Steps == 0 {
		t.Errorf("stopped run: %+v", run)
	}
}

func TestCompactMessages(t *testing.T) {
	var msgs []chatMessage
	for i := 0; i < 10; i++ {
		msgs = append(msgs, chatMessage{Role: "tool", Content: strings.Repeat("x", 2000)})
	}
	out := compactMessages(msgs)
	short := 0
	for _, m := range out {
		if strings.Contains(m.Content, "[shortened") {
			short++
		}
	}
	if short != 10-agentKeepFull || len(msgs[0].Content) != 2000 {
		t.Errorf("shortened %d", short)
	}
}

// TestAgentBusyAndResume: a busy model API is waited out; a run that fails
// anyway is resumed from its saved conversation.
func TestAgentBusyAndResume(t *testing.T) {
	defer func(p, f, m time.Duration) { agentRetryPatience, agentRetryFirst, agentRetryMax = p, f, m }(agentRetryPatience, agentRetryFirst, agentRetryMax)
	agentRetryPatience, agentRetryFirst, agentRetryMax = 200*time.Millisecond, 10*time.Millisecond, 40*time.Millisecond

	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	fm := &fakeModel{}
	var mu sync.Mutex
	// busy: answer this many requests with 429; okLeft: answer this many
	// (-1: all), then be busy; broken: answer 400.
	busy, okLeft, broken := 0, -1, false
	set := func(b int, br bool) { mu.Lock(); busy, okLeft, broken = b, -1, br; mu.Unlock() }
	script := func(replies ...string) {
		fm.mu.Lock()
		fm.replies, fm.requests = replies, nil
		fm.mu.Unlock()
	}
	requests := func() []chatRequest {
		fm.mu.Lock()
		defer fm.mu.Unlock()
		return append([]chatRequest(nil), fm.requests...)
	}
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if okLeft == 0 {
			busy = 1000
			okLeft = -1
		}
		b, br := busy, broken
		if busy > 0 {
			busy--
		} else if okLeft > 0 {
			okLeft--
		}
		mu.Unlock()
		switch {
		case b > 0:
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"error":{"message":"All providers for model x are at capacity; retry shortly"}}`)
		case br:
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":{"message":"bad"}}`)
		default:
			fm.ServeHTTP(w, r)
		}
	}))
	defer model.Close()
	e.do("PUT", "/api/settings", map[string]any{"ai_base_url": model.URL + "/v1", "ai_model": "m"}, nil)

	// Two busy answers are waited out.
	set(2, false)
	script(modelToolCall("c1", "get_person", map[string]any{"person_id": p.ID}), `{"role":"assistant","content":"Done."}`)
	var run store.AgentRun
	e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, &run)
	run = waitAgentRun(t, e, run.ID)
	if run.Status != store.AgentDone || run.Resumable || len(run.Log) < 3 || !strings.Contains(run.Log[0].Text, "Trying again") {
		t.Fatalf("busy run: %+v", run)
	}

	// Busy for longer than the patience after the first step: the run fails
	// but can be resumed.
	set(0, false)
	mu.Lock()
	okLeft = 1
	mu.Unlock()
	script(modelToolCall("c1", "get_person", map[string]any{"person_id": p.ID}))
	e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, &run)
	run = waitAgentRun(t, e, run.ID)
	if run.Status != store.AgentFailed || !run.Resumable || !strings.Contains(run.Error, "gave up") || run.Steps != 1 {
		t.Fatalf("failed run: %+v", run)
	}

	// Resuming continues the same conversation.
	set(0, false)
	script(`{"role":"assistant","content":"Resumed and done."}`)
	if code := e.do("POST", "/api/ai-runs/"+run.ID+"/resume", nil, nil); code != http.StatusOK {
		t.Fatalf("resume: %d", code)
	}
	run = waitAgentRun(t, e, run.ID)
	if run.Status != store.AgentDone || run.Summary != "Resumed and done." || run.Resumable {
		t.Fatalf("resumed run: %+v", run)
	}
	msgs := requests()[0].Messages
	if len(msgs) < 5 || msgs[2].ToolCalls[0].ID != "c1" || msgs[3].ToolCallID != "c1" || !strings.Contains(msgs[len(msgs)-1].Content, "resumed") {
		t.Errorf("resumed conversation: %+v", msgs)
	}
	if code := e.do("POST", "/api/ai-runs/"+run.ID+"/resume", nil, nil); code != http.StatusConflict {
		t.Errorf("resume a finished run: %d", code)
	}

	// A client error is not retried.
	set(0, true)
	e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, &run)
	if run = waitAgentRun(t, e, run.ID); run.Status != store.AgentFailed || strings.Contains(run.Error, "gave up") {
		t.Errorf("client error: %+v", run)
	}
}

func TestRepairToolResults(t *testing.T) {
	call := func(id string) chatToolCall { var c chatToolCall; c.ID = id; return c }
	msgs := []chatMessage{{Role: "user"}, {Role: "assistant", ToolCalls: []chatToolCall{call("a"), call("b")}}, {Role: "tool", ToolCallID: "a"}}
	out := repairToolResults(msgs)
	if len(out) != 4 || out[3].ToolCallID != "b" || !strings.Contains(out[3].Content, "Not run") {
		t.Errorf("repair: %+v", out)
	}
}
