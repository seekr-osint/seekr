package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestNotesAndAILog(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane", "notes": "Seen at the gym."}, &p)
	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "bot", "scope": "write"}, &tok)
	secret := tok["secret"].(string)
	call := func(name string, args map[string]any) (string, bool) {
		t.Helper()
		args["person_id"] = p.ID
		res := e.mcp(secret, toolCall(1, name, args))["result"].(map[string]any)
		return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"] == true
	}
	notes := func() string {
		var d store.Person
		e.do("GET", "/api/people/"+p.ID, nil, &d)
		return d.Notes
	}

	// The AI reads the notes and adds a marked one-liner below them.
	if text, _ := call("get_person", map[string]any{}); !strings.Contains(text, "Seen at the gym.") {
		t.Errorf("get_person misses the notes: %s", text)
	}
	if text, isErr := call("add_note", map[string]any{"note": "Drives a\nbrown car", "source_url": "https://example.com/post"}); isErr {
		t.Fatalf("add_note: %s", text)
	}
	got := notes()
	if !strings.HasPrefix(got, "Seen at the gym.\n- Drives a brown car (ai:") || !strings.HasSuffix(got, ", https://example.com/post)") {
		t.Fatalf("notes: %q", got)
	}
	// Known facts are not repeated, whoever wrote them; long texts are refused.
	call("add_note", map[string]any{"note": "drives a brown car."})
	call("add_note", map[string]any{"note": "Seen at the gym"})
	if text, isErr := call("add_note", map[string]any{"note": strings.Repeat("long ", 100)}); !isErr || !strings.Contains(text, "add_ai_log") {
		t.Errorf("long note: %v %s", isErr, text)
	}
	if notes() != got {
		t.Errorf("notes changed: %q", notes())
	}

	// Editing the profile without sending notes keeps them; sending them replaces them.
	e.do("PUT", "/api/people/"+p.ID, map[string]any{"name": "Jane Doe"}, nil)
	if notes() != got {
		t.Errorf("profile edit changed the notes: %q", notes())
	}
	e.do("PUT", "/api/people/"+p.ID, map[string]any{"name": "Jane Doe", "notes": ""}, nil)
	if notes() != "" {
		t.Errorf("notes not cleared: %q", notes())
	}

	// Reports go to the log, not the notes, and can be read back and deleted.
	if text, isErr := call("add_ai_log", map[string]any{"text": "Searched X.\n\nRuled out Y."}); isErr {
		t.Fatalf("add_ai_log: %s", text)
	}
	if text, _ := call("get_ai_log", map[string]any{}); !strings.Contains(text, "Ruled out Y.") || notes() != "" {
		t.Errorf("log: %s, notes: %q", text, notes())
	}
	var log []store.AILogEntry
	e.do("GET", "/api/people/"+p.ID+"/ai-log", nil, &log)
	if len(log) != 1 || !strings.HasPrefix(log[0].Source, "ai:") {
		t.Fatalf("log: %+v", log)
	}
	if code := e.do("DELETE", "/api/people/other/ai-log/"+log[0].ID, nil, nil); code != http.StatusNotFound {
		t.Errorf("delete through another person: %d", code)
	}
	if code := e.do("DELETE", "/api/people/"+p.ID+"/ai-log/"+log[0].ID, nil, nil); code != http.StatusNoContent {
		t.Errorf("delete: %d", code)
	}
	if code := e.do("POST", "/api/people/missing/ai-log", map[string]any{"text": "x"}, nil); code != http.StatusNotFound {
		t.Errorf("log for a missing person: %d", code)
	}
}
