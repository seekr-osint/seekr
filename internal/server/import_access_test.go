package server

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

// A user who cannot see a person must not be able to write to them, or learn
// that they exist, through an import or a monitor.
func TestImportsAndMonitorsRespectHiddenPeople(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	st := e.server.Store
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	hidden := store.Person{Name: "Jane Roe"}
	open := store.Person{Name: "Open Person"}
	org := store.Organization{Name: "Acme"}
	must(st.CreatePerson(ctx, &hidden))
	must(st.CreatePerson(ctx, &open))
	must(st.CreateOrganization(ctx, &org))
	account := store.Account{PersonID: hidden.ID, Service: "GitHub", Username: "janeroe-secret"}
	must(st.UpsertAccount(ctx, &account))
	picture := store.MediaInfo{PersonID: hidden.ID, Mime: "image/png"}
	must(st.CreateMedia(ctx, &picture, []byte("secret picture")))

	acc := &store.Access{HiddenPeople: map[string]bool{hidden.ID: true}}
	as := func(acc *store.Access, h http.HandlerFunc, contentType string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		h(w, r.WithContext(WithActor(ctx, &Actor{Name: "eve", Via: "web", Scope: store.ScopeWrite, Access: acc})))
		return w
	}
	dump := func(id string) []byte {
		b, err := json.Marshal(map[string]any{
			"format": store.DumpFormat, "version": 1,
			"people": []map[string]any{{"id": id, "name": "Probe " + id, "avatar_id": picture.ID}},
			"relations": []map[string]any{
				{"person_id": id, "other_id": hidden.ID, "type": "friend", "note": "planted"},
				{"person_id": hidden.ID, "other_id": id, "type": "friend", "note": "planted"},
				{"person_id": id, "other_id": open.ID, "type": "friend"},
			},
			"memberships": []map[string]any{
				{"org_id": org.ID, "person_id": hidden.ID, "role": "planted"},
				{"org_id": org.ID, "person_id": open.ID, "role": "member"},
				{"org_id": org.ID, "person_id": id, "role": "member"},
			},
		})
		must(err)
		return b
	}
	detail := func(id string) store.PersonDetail {
		t.Helper()
		d, err := st.GetPersonDetail(ctx, id)
		must(err)
		return d
	}

	if w := as(acc, e.server.handleImport, "application/json", dump("probe1")); w.Code != http.StatusOK {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	if d := detail(hidden.ID); len(d.Relations) != 0 || len(d.Memberships) != 0 {
		t.Errorf("the import wrote to a hidden person: %+v %+v", d.Relations, d.Memberships)
	}
	if d := detail(open.ID); len(d.Relations) != 1 || len(d.Memberships) != 1 {
		t.Errorf("visible person: %d relations, %d memberships", len(d.Relations), len(d.Memberships))
	}
	if d := detail("probe1"); len(d.Relations) != 1 || len(d.Memberships) != 1 || d.AvatarID != "" {
		t.Errorf("imported person: %d relations, %d memberships, avatar %q", len(d.Relations), len(d.Memberships), d.AvatarID)
	}
	// Admins see everyone, so nothing is left out for them.
	if w := as(nil, e.server.handleImport, "application/json", dump("probe2")); w.Code != http.StatusOK {
		t.Fatalf("admin import: %d %s", w.Code, w.Body)
	}
	if d := detail(hidden.ID); len(d.Relations) != 2 || len(d.Memberships) != 1 {
		t.Errorf("admin import: %d relations, %d memberships", len(d.Relations), len(d.Memberships))
	}

	csvImport := func(acc *store.Access, fields map[string]string) csvResult {
		t.Helper()
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		f, err := m.CreateFormFile("file", "people.csv")
		must(err)
		f.Write([]byte("name,email\nJane Roe,planted@example.com\n"))
		for k, v := range fields {
			m.WriteField(k, v)
		}
		m.Close()
		w := as(acc, e.server.handleCSVImport, m.FormDataContentType(), b.Bytes())
		var res csvResult
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &res) != nil {
			t.Fatalf("csv import: %d %s", w.Code, w.Body)
		}
		return res
	}
	mapping := `{"0":"name","1":"item:email"}`
	preview := map[string]string{"mapping": mapping, "duplicates": "merge", "dry_run": "true"}
	run := map[string]string{"mapping": mapping, "duplicates": "merge"}
	if res := csvImport(acc, preview); res.Merged != 0 || res.Created != 1 {
		t.Errorf("the dry run reveals a hidden person: %+v", res)
	}
	if res := csvImport(acc, run); res.Merged != 0 || res.Created != 1 {
		t.Errorf("csv import: %+v", res)
	}
	if d := detail(hidden.ID); len(d.Items) != 0 {
		t.Errorf("the csv import wrote to a hidden person: %+v", d.Items)
	}

	body := []byte(`{"kind":"account","target":"` + account.ID + `"}`)
	if w := as(acc, e.server.handleCreateMonitor, "application/json", body); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "janeroe") {
		t.Errorf("monitor on a hidden account: %d %s", w.Code, w.Body)
	}
}
