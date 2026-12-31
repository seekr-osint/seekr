package server

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

func mcpText(t *testing.T, r map[string]any) (string, bool) {
	t.Helper()
	res, ok := r["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", r)
	}
	return res["content"].([]any)[0].(map[string]any)["text"].(string), res["isError"] == true
}

func TestVisitRequestsAndBrowserCaptures(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Alice"}, &p)
	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "claude", "scope": "write"}, &tok)
	ai := tok["secret"].(string)
	e.mcp(ai, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "Claude"}}})

	// The AI asks for a visit; asking again does not duplicate it.
	for i := 0; i < 2; i++ {
		text, isErr := mcpText(t, e.mcp(ai, toolCall(2+i, "request_visit", map[string]any{"url": "https://www.instagram.com/alice_b/",
			"person_id": p.ID, "reason": "Probably her second account: same employer in the bio."})))
		if isErr || !strings.Contains(text, "pending") {
			t.Fatalf("request_visit: %s", text)
		}
	}
	var visits []store.Visit
	e.do("GET", "/api/visits?person_id="+p.ID, nil, &visits)
	if len(visits) != 1 || !strings.HasPrefix(visits[0].RequestedBy, "ai:") || visits[0].Reason == "" {
		t.Fatalf("visits: %+v", visits)
	}

	// The investigator captures the page in their browser (the extension
	// sends no person: the pending request supplies it).
	shot := base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\nfake"))
	var out struct {
		Evidence        store.Evidence `json:"evidence"`
		VisitsCompleted int            `json:"visits_completed"`
	}
	html := `<html><head><title>Alice B (@alice_b)</title><meta property="og:description" content="Designer at Acme, Berlin"></head>
<body><main><h1>alice_b</h1><p>Works at Acme</p><script>window.__secret = "token"</script></main></body></html>`
	code := e.do("POST", "/api/evidence/browser", map[string]any{"url": "https://instagram.com/alice_b", "html": html,
		"screenshot": "data:image/png;base64," + shot}, &out)
	if code != 201 || out.VisitsCompleted != 1 || out.Evidence.PersonID != p.ID || !out.Evidence.HasScreenshot || out.Evidence.Title != "Alice B (@alice_b)" {
		t.Fatalf("capture: %d %+v", code, out)
	}
	e.do("GET", "/api/visits?person_id="+p.ID, nil, &visits)
	if visits[0].Status != store.VisitDone || visits[0].EvidenceID != out.Evidence.ID {
		t.Fatalf("visit not done: %+v", visits)
	}

	// The AI sees it is done and reads the capture, without the scripts.
	text, _ := mcpText(t, e.mcp(ai, toolCall(5, "list_visits", map[string]any{"person_id": p.ID})))
	if !strings.Contains(text, out.Evidence.ID) {
		t.Fatalf("list_visits: %s", text)
	}
	text, isErr := mcpText(t, e.mcp(ai, toolCall(6, "read_capture", map[string]any{"evidence_id": out.Evidence.ID})))
	if isErr || !strings.Contains(text, "Designer at Acme, Berlin") || !strings.Contains(text, "Works at Acme") || strings.Contains(text, "__secret") {
		t.Fatalf("read_capture: %s", text)
	}

	// Bad input is refused.
	for _, body := range []map[string]any{
		{"url": "javascript:alert(1)", "html": "x", "person_id": p.ID},
		{"url": "https://example.com/", "html": "x"}, // no person and no request
		{"url": "https://example.com/", "html": "x", "person_id": p.ID, "screenshot": base64.StdEncoding.EncodeToString([]byte("<svg/>"))},
		{"url": "https://example.com/", "html": "", "person_id": p.ID},
	} {
		if code := e.do("POST", "/api/evidence/browser", body, nil); code != 400 {
			t.Errorf("%v: %d", body["url"], code)
		}
	}
	// A read-only token cannot capture or request visits.
	var ro map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "reader", "scope": "read"}, &ro)
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/evidence/browser", strings.NewReader(`{"url":"https://example.com","html":"x","person_id":"`+p.ID+`"}`))
	req.Header.Set("Authorization", "Bearer "+ro["secret"].(string))
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 403 {
		t.Fatalf("read-only capture: %v", resp.StatusCode)
	}

	// Dismissing a request.
	e.mcp(ai, toolCall(7, "request_visit", map[string]any{"url": "https://x.com/alice", "person_id": p.ID, "reason": "X profile"}))
	e.do("GET", "/api/visits?status=pending", nil, &visits)
	if len(visits) != 1 {
		t.Fatalf("pending: %+v", visits)
	}
	if code := e.do("PUT", "/api/visits/"+visits[0].ID, map[string]any{"status": "dismissed"}, nil); code != 200 {
		t.Fatalf("dismiss: %d", code)
	}
	if code := e.do("PUT", "/api/visits/"+visits[0].ID, map[string]any{"status": "done"}, nil); code != 400 {
		t.Fatalf("manual done: %d", code)
	}
}

func TestExtensionZip(t *testing.T) {
	e := newEnv(t, nil)
	resp, err := http.Get(e.srv.URL + "/api/extension.zip")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"seekr-capture/manifest.json", "seekr-capture/popup.html", "seekr-capture/popup.js", "seekr-capture/popup.css"} {
		if !names[want] {
			t.Errorf("zip lacks %s: %v", want, names)
		}
	}
}

// A page captured in the browser for a person (no case) shows up in the
// cases the person belongs to, and the AI can find and read it.
func TestBrowserCaptureListedInCase(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Alice"}, &p)
	var c, other store.Case
	e.do("POST", "/api/cases", map[string]any{"name": "Alice case"}, &c)
	e.do("POST", "/api/cases", map[string]any{"name": "Other case"}, &other)
	e.do("PUT", "/api/cases/"+c.ID+"/people/"+p.ID, nil, nil)
	e.do("PUT", "/api/cases/"+other.ID+"/people/"+p.ID, nil, nil)

	var out struct {
		Evidence store.Evidence `json:"evidence"`
	}
	if code := e.do("POST", "/api/evidence/browser", map[string]any{"url": "https://x.com/alice", "person_id": p.ID,
		"html": "<html><head><title>Alice on X</title></head><body><p>Posts about Acme</p></body></html>"}, &out); code != 201 {
		t.Fatalf("capture: %d", code)
	}
	// A capture filed under the other case stays in that case only.
	var filed struct {
		Evidence store.Evidence `json:"evidence"`
	}
	e.do("POST", "/api/evidence/browser", map[string]any{"url": "https://x.com/alice/status/1", "person_id": p.ID, "case_id": other.ID,
		"html": "<html><head><title>Filed elsewhere</title></head><body>x</body></html>"}, &filed)

	var detail struct {
		Case     store.Case       `json:"case"`
		Evidence []store.Evidence `json:"evidence"`
	}
	e.do("GET", "/api/cases/"+c.ID, nil, &detail)
	if len(detail.Evidence) != 1 || detail.Evidence[0].ID != out.Evidence.ID || detail.Case.EvidenceCount != 1 {
		t.Fatalf("case evidence: count %d, %+v", detail.Case.EvidenceCount, detail.Evidence)
	}
	e.do("GET", "/api/cases/"+other.ID, nil, &detail)
	if len(detail.Evidence) != 2 {
		t.Fatalf("other case evidence: %+v", detail.Evidence)
	}
	var tl []store.TimelineEntry
	e.do("GET", "/api/cases/"+c.ID+"/timeline", nil, &tl)
	found := false
	for _, x := range tl {
		found = found || (x.Kind == "evidence" && x.RefID == out.Evidence.ID)
	}
	if !found {
		t.Fatalf("timeline: %+v", tl)
	}

	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "claude", "scope": "read"}, &tok)
	ai := tok["secret"].(string)
	e.mcp(ai, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "Claude"}}})
	text, isErr := mcpText(t, e.mcp(ai, toolCall(2, "list_evidence", map[string]any{"case_id": c.ID})))
	if isErr || !strings.Contains(text, out.Evidence.ID) || strings.Contains(text, filed.Evidence.ID) {
		t.Fatalf("list_evidence case: %s", text)
	}
	text, isErr = mcpText(t, e.mcp(ai, toolCall(3, "list_evidence", map[string]any{"person_id": p.ID})))
	if isErr || !strings.Contains(text, out.Evidence.ID) || !strings.Contains(text, filed.Evidence.ID) {
		t.Fatalf("list_evidence person: %s", text)
	}
	text, isErr = mcpText(t, e.mcp(ai, toolCall(4, "get_person_report", map[string]any{"person_id": p.ID})))
	if isErr || !strings.Contains(text, "## Evidence") || !strings.Contains(text, out.Evidence.ID) {
		t.Fatalf("report: %s", text)
	}
	text, isErr = mcpText(t, e.mcp(ai, toolCall(5, "read_capture", map[string]any{"evidence_id": out.Evidence.ID})))
	if isErr || !strings.Contains(text, "Posts about Acme") {
		t.Fatalf("read_capture: %s", text)
	}
}
