package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

// postCSV sends a CSV file and form fields to an import endpoint.
func postCSV(t *testing.T, e *testEnv, path, csvText string, fields map[string]string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", "contacts.csv")
	fw.Write([]byte(csvText))
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+path, &body)
	req.Header.Set("X-Seekr", "1")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var raw bytes.Buffer
	raw.ReadFrom(resp.Body)
	return resp.StatusCode, raw.Bytes()
}

func TestCSVImportWithPreviewDryRunAndMerge(t *testing.T) {
	e := newEnv(t, nil)
	var existing store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane Doe"}, &existing)

	// Semicolon separated, with a duplicate and a row without a name.
	data := "Name;E-mail;Birthday;Tags;Phone\n" +
		"Jane Doe;jane@example.org;1990-01-02;work;\n" +
		"Ali Khan;ali@example.org;;vip|lead;+31 6 1234 5678\n" +
		";nobody@example.org;;;\n" +
		"Bo Lin;bo@example.org;;;\n"

	status, raw := postCSV(t, e, "/api/import/csv/preview", data, nil)
	if status != 200 {
		t.Fatalf("preview: %d %s", status, raw)
	}
	var preview struct {
		Headers   []string          `json:"headers"`
		TotalRows int               `json:"total_rows"`
		Suggested map[string]string `json:"suggested"`
		HasName   bool              `json:"has_name"`
	}
	json.Unmarshal(raw, &preview)
	if len(preview.Headers) != 5 || preview.TotalRows != 4 || !preview.HasName {
		t.Fatalf("preview: %+v", preview)
	}
	if preview.Suggested["0"] != "name" || preview.Suggested["1"] != "item:email" || preview.Suggested["3"] != "tags" || preview.Suggested["4"] != "item:phone" {
		t.Fatalf("suggested: %v", preview.Suggested)
	}

	mapping, _ := json.Marshal(map[string]string{"0": "name", "1": "item:email", "2": "birthday", "3": "tags", "4": "item:phone"})
	var res struct {
		Created int              `json:"created"`
		Merged  int              `json:"merged"`
		Skipped int              `json:"skipped"`
		Errors  []map[string]any `json:"errors"`
	}
	status, raw = postCSV(t, e, "/api/import/csv", data, map[string]string{"mapping": string(mapping), "dry_run": "true"})
	if status != 200 {
		t.Fatalf("dry run: %d %s", status, raw)
	}
	json.Unmarshal(raw, &res)
	if res.Created != 2 || res.Skipped != 1 || len(res.Errors) != 1 {
		t.Fatalf("dry run counts: %+v", res)
	}
	var people []store.PersonSummary
	e.do("GET", "/api/people", nil, &people)
	if len(people) != 1 {
		t.Fatal("a dry run must not create people")
	}

	// Real import: Jane is skipped, Ali and Bo are created with their identifiers.
	status, raw = postCSV(t, e, "/api/import/csv", data, map[string]string{"mapping": string(mapping)})
	if status != 200 {
		t.Fatalf("import: %d %s", status, raw)
	}
	json.Unmarshal(raw, &res)
	if res.Created != 2 || res.Skipped != 1 {
		t.Fatalf("import counts: %+v", res)
	}
	e.do("GET", "/api/people", nil, &people)
	if len(people) != 3 {
		t.Fatalf("people after import: %d", len(people))
	}
	var ali store.PersonDetail
	for _, p := range people {
		if p.Name == "Ali Khan" {
			e.do("GET", "/api/people/"+p.ID, nil, &ali)
		}
	}
	if len(ali.Items) != 2 || len(ali.Tags) != 2 {
		t.Fatalf("Ali: items %d tags %v", len(ali.Items), ali.Tags)
	}

	// Merge adds the identifiers to Jane instead of skipping her.
	status, raw = postCSV(t, e, "/api/import/csv", data, map[string]string{"mapping": string(mapping), "duplicates": "merge"})
	if status != 200 {
		t.Fatalf("merge: %d %s", status, raw)
	}
	json.Unmarshal(raw, &res)
	// Jane, Ali and Bo all exist now: each named row is merged, none created.
	if res.Merged != 3 || res.Created != 0 {
		t.Fatalf("merge counts: %+v", res)
	}
	var jane store.PersonDetail
	e.do("GET", "/api/people/"+existing.ID, nil, &jane)
	found := false
	for _, it := range jane.Items {
		found = found || (it.Kind == "email" && it.Value == "jane@example.org")
	}
	if !found {
		t.Fatalf("Jane has no imported email: %+v", jane.Items)
	}

	// The mapping must name a name column.
	bad, _ := json.Marshal(map[string]string{"1": "item:email"})
	if code, _ := postCSV(t, e, "/api/import/csv", data, map[string]string{"mapping": string(bad)}); code != 400 {
		t.Fatalf("mapping without name: %d", code)
	}
}

func TestCSVSuggestAliases(t *testing.T) {
	for _, h := range []string{"Aliases", "alias", "also known as", "Alternative_Names"} {
		if got := csvSuggest(h); got != "aliases" {
			t.Errorf("csvSuggest(%q) = %q, want %q", h, got, "aliases")
		}
	}
}
