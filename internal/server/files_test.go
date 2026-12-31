package server

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

// uploadFiles posts files (name → content) to a person's or case's files.
func uploadFiles(t *testing.T, e *testEnv, path string, files map[string][]byte, caption string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for name, data := range files {
		fw, _ := mw.CreateFormFile("file", name)
		fw.Write(data)
	}
	mw.WriteField("caption", caption)
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+path, &body)
	req.Header.Set("X-Seekr", "1")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(content))
	}
	zw.Close()
	return buf.Bytes()
}

func TestPersonFilesUploadReadAndDelete(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane Doe"}, &p)
	var q store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Other"}, &q)

	cvPath := "/api/people/" + p.ID + "/files"
	status, raw := uploadFiles(t, e, cvPath, map[string][]byte{
		"cv.txt":  []byte("Jane Doe, analyst at Example Corp since 2019"),
		"bin.dat": {0, 1, 2, 0},
	}, "from the email")
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, raw)
	}
	var created []store.FileInfo
	json.Unmarshal(raw, &created)
	if len(created) != 2 {
		t.Fatalf("created %d files", len(created))
	}
	var txt, bin store.FileInfo
	for _, f := range created {
		if f.Name == "cv.txt" {
			txt = f
		} else {
			bin = f
		}
	}
	if txt.Kind != "text" || !txt.HasText || txt.Caption != "from the email" {
		t.Fatalf("text file: %+v", txt)
	}
	if bin.Kind != "binary" || bin.HasText {
		t.Fatalf("binary file: %+v", bin)
	}

	var list []store.FileInfo
	e.do("GET", cvPath, nil, &list)
	if len(list) != 2 {
		t.Fatalf("list %d", len(list))
	}

	var text map[string]any
	if code := e.do("GET", cvPath+"/"+txt.ID+"/text", nil, &text); code != 200 {
		t.Fatalf("text: %d", code)
	}
	if !strings.Contains(text["text"].(string), "analyst at Example Corp") {
		t.Fatalf("text body: %v", text)
	}

	// The file belongs to Jane, so another person's path cannot reach it.
	if code := e.do("GET", "/api/people/"+q.ID+"/files/"+txt.ID, nil, nil); code != http.StatusNotFound {
		t.Fatalf("cross-person read gave %d, want 404", code)
	}

	// Download is an attachment with a generic type.
	resp, err := e.client.Get(e.srv.URL + cvPath + "/" + txt.ID + "/download")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment") ||
		resp.Header.Get("Content-Type") != "application/octet-stream" ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" ||
		string(body) != "Jane Doe, analyst at Example Corp since 2019" {
		t.Fatalf("download: %v %q", resp.Header, body)
	}

	if code := e.do("DELETE", cvPath+"/"+txt.ID, nil, nil); code != 200 {
		t.Fatalf("delete: %d", code)
	}
	e.do("GET", cvPath, nil, &list)
	if len(list) != 1 {
		t.Fatalf("after delete: %d files", len(list))
	}
}

func TestZipArchiveEntriesAreReadable(t *testing.T) {
	e := newEnv(t, nil)
	var c store.Case
	e.do("POST", "/api/cases", map[string]any{"name": "Case A"}, &c)

	archive := zipOf(t, map[string]string{
		"reports/summary.txt": "The subject lives in Lisbon.",
		"reports/notes.md":    "Second note.",
	})
	path := "/api/cases/" + c.ID + "/files"
	status, raw := uploadFiles(t, e, path, map[string][]byte{"documents.zip": archive}, "")
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, raw)
	}
	var created []store.FileInfo
	json.Unmarshal(raw, &created)
	id := created[0].ID
	if created[0].Kind != "archive" {
		t.Fatalf("kind %q", created[0].Kind)
	}

	var details struct {
		Entries []struct {
			Name string `json:"name"`
		} `json:"entries"`
	}
	e.do("GET", path+"/"+id, nil, &details)
	if len(details.Entries) != 2 {
		t.Fatalf("entries: %+v", details)
	}

	// Reading the archive without naming an entry is refused.
	if code := e.do("GET", path+"/"+id+"/text", nil, nil); code != http.StatusBadRequest {
		t.Fatalf("archive without entry: %d", code)
	}
	var text map[string]any
	if code := e.do("GET", path+"/"+id+"/text?entry=reports/summary.txt", nil, &text); code != 200 {
		t.Fatalf("entry: %d", code)
	}
	if !strings.Contains(text["text"].(string), "Lisbon") {
		t.Fatalf("entry text: %v", text)
	}
}

func TestCaseFileEditingNeedsAWriter(t *testing.T) {
	e := newEnv(t, nil)
	var c store.Case
	e.do("POST", "/api/cases", map[string]any{"name": "Case B"}, &c)
	status, raw := uploadFiles(t, e, "/api/cases/"+c.ID+"/files", map[string][]byte{"a.txt": []byte("hello")}, "")
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %s", status, raw)
	}
	var created []store.FileInfo
	json.Unmarshal(raw, &created)

	var updated store.FileInfo
	if code := e.do("PUT", "/api/cases/"+c.ID+"/files/"+created[0].ID, map[string]any{"caption": "  the CV  "}, &updated); code != 200 {
		t.Fatalf("caption: %d", code)
	}
	if updated.Caption != "the CV" {
		t.Fatalf("caption %q", updated.Caption)
	}
	if code := e.do("GET", "/api/cases/"+c.ID+"/files/nope", nil, nil); code != http.StatusNotFound {
		t.Fatalf("unknown file: %d", code)
	}
}
