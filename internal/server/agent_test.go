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
		modelToolCall("c2", "add_note", map[string]any{"person_id": p.ID, "note": "Searched X and Y; nothing confirmed."}),
		`{"role":"assistant","content":"Summary: added a note."}`,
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
	if run.Status != store.AgentDone || run.Steps != 2 || run.Summary != "Summary: added a note." || run.TokensIn != 300 {
		t.Fatalf("run: %+v", run)
	}
	if len(run.Log) != 2 || run.Log[0].Tool != "get_person" || !run.Log[0].OK || run.Log[1].Tool != "add_note" {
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
	if !strings.Contains(person.Notes, "ai:seekr-agent-test-model") || !strings.Contains(person.Notes, "nothing confirmed") {
		t.Errorf("note: %q", person.Notes)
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
