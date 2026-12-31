package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestTokenBudget(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	step := modelToolCall("c", "get_person", map[string]any{"person_id": p.ID})
	fm := &fakeModel{replies: []string{step, step, step, step, step, step}}
	model := httptest.NewServer(fm)
	defer model.Close()
	set := func(k, v string) {
		t.Helper()
		if code := e.do("PUT", "/api/settings", map[string]any{k: v}, nil); code != http.StatusOK {
			t.Fatalf("set %s=%s: %d", k, v, code)
		}
	}
	if code := e.do("PUT", "/api/settings", map[string]any{"ai_run_token_limit": "-5"}, nil); code != http.StatusBadRequest {
		t.Errorf("negative limit: %d", code)
	}
	set("ai_base_url", model.URL+"/v1")
	set("ai_model", "m")
	set("ai_run_token_limit", "300")

	// Each reply uses 110 tokens: the run is told to finish early, stops after
	// the third request and does not go on until the limit is raised.
	var run store.AgentRun
	e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, &run)
	run = waitAgentRun(t, e, run.ID)
	if run.Status != store.AgentStopped || run.TokensIn+run.TokensOut != 330 || !strings.Contains(run.Error+run.Summary, "330 of 300") {
		t.Fatalf("run: %+v", run)
	}
	warned := false
	for _, m := range fm.requests[1].Messages {
		warned = warned || strings.Contains(m.Content, "token budget is nearly used up")
	}
	if !warned {
		t.Error("the model was not told to finish")
	}
	if code := e.do("POST", "/api/ai-runs/"+run.ID+"/resume", nil, nil); code != http.StatusTooManyRequests {
		t.Errorf("resume over the limit: %d", code)
	}

	// The period limit counts all runs.
	set("ai_run_token_limit", "")
	set("ai_token_limit", "330")
	if code := e.do("POST", "/api/people/"+p.ID+"/ai-runs", map[string]any{}, nil); code != http.StatusTooManyRequests {
		t.Errorf("start over the limit: %d", code)
	}
	set("ai_token_limit", "1000000")
	fm.replies = nil
	if code := e.do("POST", "/api/ai-runs/"+run.ID+"/resume", nil, &run); code >= 300 {
		t.Fatalf("resume: %d", code)
	}
	if run = waitAgentRun(t, e, run.ID); run.Status != store.AgentDone {
		t.Errorf("resumed run: %+v", run)
	}
	if u := e.server.tokenUsage(context.Background()); u.Used != 440 {
		t.Errorf("usage: %+v", u)
	}
}
