package server

import (
	"testing"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/store"
)

func TestCaseAssignmentStatusAndTasks(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.Auth.Enabled = true })
	e.do("POST", "/api/auth/setup", map[string]string{"username": "admin", "password": "correct horse"}, nil)
	e.do("POST", "/api/auth/users", map[string]string{"username": "bob", "password": "battery staple"}, nil)

	var users []struct {
		ID       string `json:"id"`
		Username string `json:"username"`
	}
	if code := e.do("GET", "/api/users", nil, &users); code != 200 || len(users) != 2 {
		t.Fatalf("users: %d %+v", code, users)
	}
	var bobID string
	for _, u := range users {
		if u.Username == "bob" {
			bobID = u.ID
		}
	}

	var a, b store.Case
	if code := e.do("POST", "/api/cases", map[string]any{"name": "Case A", "assignee_id": bobID}, &a); code != 201 {
		t.Fatalf("create A: %d", code)
	}
	if a.Assignee != "bob" {
		t.Fatalf("assignee name %q", a.Assignee)
	}
	e.do("POST", "/api/cases", map[string]any{"name": "Case B", "status": "on_hold"}, &b)
	if b.Status != "on_hold" {
		t.Fatalf("status %q", b.Status)
	}
	if code := e.do("POST", "/api/cases", map[string]any{"name": "C", "assignee_id": "nobody"}, nil); code != 400 {
		t.Fatalf("unknown assignee: %d", code)
	}

	list := func(q string) []store.Case {
		var out []store.Case
		e.do("GET", "/api/cases"+q, nil, &out)
		return out
	}
	if n := len(list("?assignee=" + bobID)); n != 1 {
		t.Fatalf("assignee filter: %d", n)
	}
	if n := len(list("?assignee=none")); n != 1 {
		t.Fatalf("unassigned filter: %d", n)
	}
	if n := len(list("?status=on_hold")); n != 1 {
		t.Fatalf("on hold filter: %d", n)
	}
	if n := len(list("?status=active")); n != 2 {
		t.Fatalf("active filter: %d", n)
	}

	// Changing only the status keeps the assignee.
	var upd store.Case
	if code := e.do("PUT", "/api/cases/"+a.ID, map[string]any{"status": "closed"}, &upd); code != 200 {
		t.Fatalf("close: %d", code)
	}
	if upd.Status != "closed" || upd.AssigneeID != bobID {
		t.Fatalf("after partial update: %+v", upd)
	}

	// Tasks.
	var task store.CaseTask
	if code := e.do("POST", "/api/cases/"+b.ID+"/tasks", map[string]any{"title": "Ask the registry", "assignee_id": bobID, "due": "2030-01-02"}, &task); code != 201 {
		t.Fatalf("create task: %d", code)
	}
	if task.Assignee != "bob" || task.Done {
		t.Fatalf("task: %+v", task)
	}
	if code := e.do("POST", "/api/cases/"+b.ID+"/tasks", map[string]any{"title": "x", "due": "tomorrow"}, nil); code != 400 {
		t.Fatalf("bad due date: %d", code)
	}
	var done store.CaseTask
	if code := e.do("PUT", "/api/cases/"+b.ID+"/tasks/"+task.ID, map[string]any{"done": true}, &done); code != 200 {
		t.Fatalf("mark done: %d", code)
	}
	if !done.Done || done.DoneAt == "" || done.Title != "Ask the registry" || done.Assignee != "bob" {
		t.Fatalf("after done: %+v", done)
	}
	var tasks []store.CaseTask
	e.do("GET", "/api/cases/"+b.ID+"/tasks", nil, &tasks)
	if len(tasks) != 1 {
		t.Fatalf("tasks: %d", len(tasks))
	}
	if code := e.do("DELETE", "/api/cases/"+b.ID+"/tasks/"+task.ID, nil, nil); code != 200 {
		t.Fatalf("delete task: %d", code)
	}

	// Removing a user unassigns their cases.
	if code := e.do("DELETE", "/api/auth/users/"+bobID, nil, nil); code != 204 {
		t.Fatalf("delete bob: %d", code)
	}
	var after store.Case
	e.do("GET", "/api/cases/"+a.ID, nil, &struct {
		Case *store.Case `json:"case"`
	}{&after})
	fresh, _ := e.server.Store.GetCase(t.Context(), a.ID)
	if fresh.AssigneeID != "" {
		t.Fatalf("case still assigned to a deleted user: %+v", fresh)
	}
}
