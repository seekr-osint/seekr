package server

import (
	"regexp"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestSplitPages(t *testing.T) {
	text := strings.Repeat("word ", 5000) + "\n" + strings.Repeat("x", 30000)
	pages := splitPages(text, 12000)
	if strings.Join(pages, "") != text {
		t.Fatal("pages do not add up to the text")
	}
	for i, p := range pages {
		if n := len([]rune(p)); n > 12000 || (i < len(pages)-1 && n < 9600) {
			t.Errorf("page %d has %d runes", i+1, n)
		}
	}
	if !strings.HasSuffix(pages[0], " ") {
		t.Errorf("first page not cut at a space: %q", pages[0][len(pages[0])-10:])
	}
	if got := splitPages("short", 12000); len(got) != 1 || got[0] != "short" {
		t.Errorf("short text: %q", got)
	}
}

// A long result is split into pages that read_result returns, so nothing is
// cut off and the lookup is not repeated.
func TestLongResultsArePaged(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Alice"}, &p)
	var paras []string
	for i := 0; i < 600; i++ {
		paras = append(paras, "<p>Activity "+strings.Repeat("ride ", 6)+"number "+strings.Repeat("7", 3)+"-"+string(rune('a'+i%26))+"</p>")
	}
	html := "<html><head><title>Strava</title></head><body><main>" + strings.Join(paras, "") + "<p>THE-LAST-LINE</p></main></body></html>"
	var out struct {
		Evidence store.Evidence `json:"evidence"`
	}
	if code := e.do("POST", "/api/evidence/browser", map[string]any{"url": "https://www.strava.com/athletes/1", "person_id": p.ID, "html": html}, &out); code != 201 {
		t.Fatalf("capture: %d", code)
	}

	token := func(name string) string {
		var tok map[string]any
		e.do("POST", "/api/tokens", map[string]any{"name": name, "scope": "read"}, &tok)
		s := tok["secret"].(string)
		e.mcp(s, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
			"params": map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "Claude"}}})
		return s
	}
	ai := token("claude")
	first, isErr := mcpText(t, e.mcp(ai, toolCall(2, "read_capture", map[string]any{"evidence_id": out.Evidence.ID, "max_chars": 100000})))
	m := regexp.MustCompile(`^\[Long result: page 1 of (\d+) .*result_id "([^"]+)"`).FindStringSubmatch(first)
	if isErr || m == nil || strings.Contains(first, "THE-LAST-LINE") || len(first) > 13000 {
		t.Fatalf("first page (%d chars): %.300s", len(first), first)
	}
	id, all := m[2], first
	total := 0
	for _, c := range m[1] {
		total = total*10 + int(c-'0')
	}
	for n := 2; n <= total; n++ {
		text, isErr := mcpText(t, e.mcp(ai, toolCall(2+n, "read_result", map[string]any{"result_id": id, "page": n})))
		if isErr || !strings.Contains(text, "untrusted-data") {
			t.Fatalf("page %d: %.300s", n, text)
		}
		all += text
	}
	if total < 2 || !strings.Contains(all, "THE-LAST-LINE") {
		t.Fatalf("%d pages, last line missing", total)
	}
	if text, isErr := mcpText(t, e.mcp(ai, toolCall(90, "read_result", map[string]any{"result_id": id, "page": total + 1}))); !isErr {
		t.Fatalf("page past the end: %s", text)
	}
	// Another token cannot read it.
	if text, isErr := mcpText(t, e.mcp(token("other"), toolCall(91, "read_result", map[string]any{"result_id": id, "page": 2}))); !isErr {
		t.Fatalf("other token read the result: %.200s", text)
	}
}
