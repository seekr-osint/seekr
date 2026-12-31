package server

import (
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestProfileSuggestions(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Alice", "aliases": []string{"ali"}}, &p)
	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "claude", "scope": "write"}, &tok)
	ai := tok["secret"].(string)
	e.mcp(ai, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2025-06-18", "clientInfo": map[string]any{"name": "Claude"}}})
	propose := func(id int, field, value string) (string, bool) {
		return mcpText(t, e.mcp(ai, toolCall(id, "propose_profile_field", map[string]any{"person_id": p.ID, "field": field,
			"value": value, "reason": "Her about page: https://alice.example/about", "confidence": 99})))
	}

	// Invalid values are refused with a useful message.
	for _, c := range [][2]string{{"birthday", "5th of May 1990"}, {"birthday", "2999-01-01"}, {"gender", "unknown"}, {"shoe_size", "40"}} {
		if text, isErr := propose(2, c[0], c[1]); !isErr {
			t.Fatalf("%s=%q accepted: %s", c[0], c[1], text)
		}
	}
	// Valid ones are stored as pending, normalized, from the AI, capped at 90%.
	text, isErr := propose(3, "birthday", "1990-05")
	flat := strings.Join(strings.Fields(text), "")
	if isErr || !strings.Contains(flat, `"status":"pending"`) || !strings.Contains(flat, `"source":"ai:`) || !strings.Contains(flat, `"confidence":90`) {
		t.Fatalf("birthday: %s", text)
	}
	propose(4, "gender", "female")
	propose(5, "nationality", "German")
	propose(6, "nationality", "Austrian")
	propose(7, "nationality", "german") // same as the pending one: updated, not duplicated
	propose(8, "aliases", "alice_b")
	if text, _ := propose(9, "aliases", "ALI"); !strings.Contains(text, "unchanged") {
		t.Fatalf("existing alias: %s", text)
	}

	var detail struct {
		store.Person
		Items              []store.Item              `json:"items"`
		ProfileSuggestions []store.ProfileSuggestion `json:"profile_suggestions"`
	}
	e.do("GET", "/api/people/"+p.ID, nil, &detail)
	if len(detail.ProfileSuggestions) != 5 || detail.Birthday != "" {
		t.Fatalf("pending: %+v", detail.ProfileSuggestions)
	}
	byValue := map[string]store.ProfileSuggestion{}
	for _, g := range detail.ProfileSuggestions {
		byValue[g.Value] = g
	}
	if byValue["Female"].Field != "gender" {
		t.Fatalf("gender not normalized: %+v", detail.ProfileSuggestions)
	}
	text, _ = mcpText(t, e.mcp(ai, toolCall(10, "get_person_report", map[string]any{"person_id": p.ID})))
	if !strings.Contains(text, "Suggested profile fields") || !strings.Contains(text, "nationality: German") {
		t.Fatalf("report: %s", text)
	}

	// The AI cannot accept its own suggestions.
	status, _ := (&mcpSession{s: e.server, actor: &Actor{Name: "token:claude", Via: "api", Scope: store.ScopeWrite, Admin: true}, client: "Claude"}).
		callAPI(t.Context(), "POST", "/people/"+p.ID+"/profile-suggestions/"+byValue["German"].ID+"/accept", nil)
	if status != 403 {
		t.Fatalf("AI accept: %d", status)
	}

	// The investigator accepts German: Austrian is rejected with it.
	if code := e.do("POST", "/api/people/"+p.ID+"/profile-suggestions/"+byValue["German"].ID+"/accept", nil, nil); code != 200 {
		t.Fatalf("accept: %d", code)
	}
	if code := e.do("POST", "/api/people/"+p.ID+"/profile-suggestions/"+byValue["Austrian"].ID+"/accept", nil, nil); code != 409 {
		t.Fatalf("accept decided: %d", code)
	}
	e.do("POST", "/api/people/"+p.ID+"/profile-suggestions/"+byValue["alice_b"].ID+"/accept", nil, nil)
	e.do("POST", "/api/people/"+p.ID+"/profile-suggestions/"+byValue["1990-05"].ID+"/reject", nil, nil)
	e.do("GET", "/api/people/"+p.ID, nil, &detail)
	if detail.Nationality != "German" || detail.Birthday != "" || strings.Join(detail.Aliases, ",") != "ali,alice_b" {
		t.Fatalf("person: %+v", detail.Person)
	}
	if len(detail.ProfileSuggestions) != 1 || detail.ProfileSuggestions[0].Value != "Female" {
		t.Fatalf("still pending: %+v", detail.ProfileSuggestions)
	}
	var all []store.ProfileSuggestion
	e.do("GET", "/api/people/"+p.ID+"/profile-suggestions?status=rejected", nil, &all)
	if len(all) != 2 {
		t.Fatalf("rejected: %+v", all)
	}
}

func TestNormalizeBirthday(t *testing.T) {
	for in, want := range map[string]string{
		"1990": "1990", "1990-05": "1990-05", "1990-05-14": "1990-05-14",
		"1988/1991": "1988/1991", "1988 - 1991": "1988/1991", "1988–1991": "1988/1991", "1988 to 1991": "1988/1991",
		"1988..1991": "1988/1991", "1988-1991": "1988/1991", "1990-03/1990-06": "1990-03/1990-06", "1990/1990": "1990",
		// the end year may be this year: born earlier in it is possible
		"1990/" + time.Now().Format("2006"): "1990/" + time.Now().Format("2006"),
	} {
		if got, msg := normalizeBirthday(in); got != want {
			t.Errorf("%q: got %q (%s), want %q", in, got, msg, want)
		}
	}
	for _, in := range []string{"1991/1988", "1990-05-14/1990-05-13", "1850", "2999", "1990/1991/1992", "May 1990", "1990-13"} {
		if got, msg := normalizeBirthday(in); msg == "" {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}
