package server

import (
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestPersonSuggestions(t *testing.T) {
	e := newEnv(t, nil)
	var p, known store.Person
	var c, other store.Case
	e.do("POST", "/api/people", map[string]any{"name": "Alice Doe", "aliases": []string{"Ally Doe"}}, &p)
	e.do("POST", "/api/people", map[string]any{"name": "Robert Roe"}, &known)
	e.do("POST", "/api/people/"+known.ID+"/items", map[string]any{"kind": "email", "value": "rob@example.com"}, nil)
	e.do("POST", "/api/cases", map[string]any{"name": "Fraud", "purpose": "Invoice fraud"}, &c)
	e.do("POST", "/api/cases", map[string]any{"name": "Unrelated"}, &other)
	if code := e.do("PUT", "/api/cases/"+c.ID+"/people/"+p.ID, nil, nil); code >= 300 {
		t.Fatalf("case: %d", code)
	}
	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "claude", "scope": "write"}, &tok)
	ai := tok["secret"].(string)
	n := 0
	suggest := func(args map[string]any) (string, bool) {
		t.Helper()
		n++
		a := map[string]any{"person_id": p.ID, "reason": "Named on the family page", "confidence": 99}
		for k, v := range args {
			a[k] = v
		}
		text, isErr := mcpText(t, e.mcp(ai, toolCall(n, "suggest_person", a)))
		return strings.Join(strings.Fields(text), " "), isErr
	}
	ident := func(kind, value string) []map[string]any { return []map[string]any{{"kind": kind, "value": value}} }

	for name, bad := range map[string]map[string]any{
		"no connection": {"name": "Bob Doe"},
		"same person":   {"name": "ally doe", "relation": "sibling"},
		"foreign case":  {"name": "Bob Doe", "case_id": other.ID},
		"bad kind":      {"name": "Bob Doe", "relation": "sibling", "identifiers": ident("shoe", "40")},
		"bad url":       {"name": "Bob Doe", "relation": "sibling", "source_url": "javascript:alert(1)"},
		"no reason":     {"name": "Bob Doe", "relation": "sibling", "reason": " "},
	} {
		if text, isErr := suggest(bad); !isErr {
			t.Errorf("%s was accepted: %s", name, text)
		}
	}
	if text, isErr := suggest(map[string]any{"name": "Bob Doe", "relation": "sibling", "source_url": "https://doe.example", "identifiers": ident("email", "Bob@Example.com")}); isErr || !strings.Contains(text, `"confidence": 90`) && !strings.Contains(text, `"confidence":90`) {
		t.Fatalf("suggest: %s", text)
	}
	// The same person again: one suggestion with both findings.
	suggest(map[string]any{"name": "Doe, Bob", "case_id": c.ID, "identifiers": ident("username", "bobdoe")})
	if text, _ := suggest(map[string]any{"name": "Rob R.", "case_id": c.ID, "identifiers": ident("email", "rob@example.com")}); !strings.Contains(text, "Robert Roe") {
		t.Errorf("no match reported: %s", text)
	}
	suggest(map[string]any{"name": "Carl Coe", "relation": "colleague"})

	var detail struct {
		Cases             []struct{ ID string }
		PersonSuggestions []store.PersonSuggestion `json:"person_suggestions"`
		Relations         []store.RelationView
	}
	load := func() map[string]store.PersonSuggestion {
		detail.PersonSuggestions, detail.Relations = nil, nil
		e.do("GET", "/api/people/"+p.ID, nil, &detail)
		m := map[string]store.PersonSuggestion{}
		for _, g := range detail.PersonSuggestions {
			m[g.Name] = g
		}
		return m
	}
	people := func() int {
		var l []store.PersonSummary
		e.do("GET", "/api/people", nil, &l)
		return len(l)
	}
	list := load()
	bob := list["Doe, Bob"]
	if len(list) != 3 || people() != 2 || len(detail.Cases) != 1 || bob.Relation != "sibling" || bob.CaseID != c.ID || len(bob.Identifiers) != 2 || bob.SourceURL != "https://doe.example" || !strings.HasPrefix(bob.Source, "ai:") {
		t.Fatalf("%d people, suggestions: %+v", people(), list)
	}
	if text, _ := mcpText(t, e.mcp(ai, toolCall(90, "get_person_report", map[string]any{"person_id": p.ID}))); !strings.Contains(text, "Suggested people") || !strings.Contains(text, "colleague") {
		t.Errorf("report: %s", text)
	}
	prompt := e.server.renderPrompt(t.Context(), &Actor{Admin: true}, mcpPrompts[1], map[string]string{"person_id": p.ID})
	if !strings.Contains(prompt, "suggest_person") || !strings.Contains(prompt, "case_id "+c.ID) || !strings.Contains(prompt, "Invoice fraud") {
		t.Errorf("prompt: %s", prompt)
	}

	// The AI cannot accept or reject.
	base := "/people/" + p.ID + "/person-suggestions/"
	m := &mcpSession{s: e.server, actor: &Actor{Name: "token:claude", Via: "api", Scope: store.ScopeWrite, Admin: true}, client: "Claude"}
	for _, act := range []string{"/accept", "/reject"} {
		if status, _ := m.callAPI(t.Context(), "POST", base+bob.ID+act, map[string]any{"relation": "sibling"}); status != 403 {
			t.Errorf("AI %s: %d", act, status)
		}
	}

	// Accepting creates the person with everything attached.
	if code := e.do("POST", "/api"+base+bob.ID+"/accept", map[string]any{}, nil); code != 400 {
		t.Errorf("accept without a connection: %d", code)
	}
	var made store.Person
	accept := map[string]any{"name": "Bob Doe", "relation": "sibling", "case_ids": []string{c.ID}}
	if code := e.do("POST", "/api"+base+bob.ID+"/accept", accept, &made); code != 200 || made.Name != "Bob Doe" || made.ID == "" {
		t.Fatalf("accept: %d %+v", code, made)
	}
	if code := e.do("POST", "/api"+base+bob.ID+"/accept", accept, nil); code != 409 || people() != 3 {
		t.Errorf("accepted twice: %d, %d people", code, people())
	}
	var bd store.PersonDetail
	e.do("GET", "/api/people/"+made.ID, nil, &bd)
	if len(bd.Items) != 2 || bd.Items[0].Status != store.ItemSuggested || len(bd.Relations) != 1 || !bd.Relations[0].Outgoing || bd.Relations[0].Type != "sibling" || !strings.Contains(bd.Relations[0].Note, "https://doe.example") {
		t.Errorf("created person: %+v", bd)
	}
	if cp, _ := e.server.Store.CasePeople(t.Context(), c.ID); len(cp) != 2 {
		t.Errorf("people in the case: %+v", cp)
	}
	// Linking a recorded person instead.
	list = load()
	if m := list["Rob R."].Matches; len(m) != 1 || m[0].ID != known.ID {
		t.Fatalf("matches: %+v", m)
	}
	if code := e.do("POST", "/api"+base+list["Rob R."].ID+"/accept", map[string]any{"existing_id": known.ID, "case_ids": []string{c.ID}}, &made); code != 200 || made.ID != known.ID || people() != 3 {
		t.Errorf("link: %d %+v", code, made)
	}
	// Rejected people are not suggested again; related ones neither.
	if code := e.do("POST", "/api"+base+list["Carl Coe"].ID+"/reject", nil, nil); code != 204 {
		t.Errorf("reject: %d", code)
	}
	for _, name := range []string{"Carl Coe", "Bob Doe"} {
		if text, isErr := suggest(map[string]any{"name": name, "relation": "friend"}); isErr || !strings.Contains(text, "unchanged") {
			t.Errorf("%s again: %s", name, text)
		}
	}
	if len(load()) != 0 {
		t.Errorf("still pending: %+v", detail.PersonSuggestions)
	}
}

// Members-only cases must not leak through suggestions.
func TestPersonSuggestionAccess(t *testing.T) {
	e := newEnv(t, nil)
	st, ctx := e.server.Store, t.Context()
	p, hidden := store.Person{Name: "Alice Doe"}, store.Person{Name: "Bob Roe"}
	st.CreatePerson(ctx, &p)
	st.CreatePerson(ctx, &hidden)
	c := store.Case{Name: "Secret"}
	st.CreateCase(ctx, &c)
	st.AddCasePerson(ctx, c.ID, p.ID)
	if _, err := st.CreatePersonSuggestion(ctx, &store.PersonSuggestion{PersonID: p.ID, Name: "Bob Roe", CaseID: c.ID, Reason: "x"}); err != nil {
		t.Fatal(err)
	}
	a := &Actor{Name: "eve", Via: "api", Scope: store.ScopeWrite, Access: &store.Access{HiddenCases: map[string]bool{c.ID: true}, HiddenPeople: map[string]bool{hidden.ID: true}}}
	m := &mcpSession{s: e.server, actor: a, client: "x"}
	status, raw := m.callAPI(ctx, "GET", "/people/"+p.ID, nil)
	if status != 200 || strings.Contains(string(raw), c.ID) || strings.Contains(string(raw), hidden.ID) {
		t.Errorf("%d %s", status, raw)
	}
	if status, raw := m.callAPI(ctx, "POST", "/people/"+p.ID+"/person-suggestions", map[string]any{"name": "Dan", "case_id": c.ID, "reason": "x"}); status != 400 {
		t.Errorf("suggestion for a hidden case: %d %s", status, raw)
	}
}
