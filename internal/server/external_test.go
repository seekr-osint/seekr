package server

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// fakeTool installs a shell script as a tool binary.
func fakeTool(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func waitRun(t *testing.T, e *testEnv, id string) extRun {
	t.Helper()
	var run extRun
	for i := 0; i < 100; i++ {
		e.do("GET", "/api/external/runs/"+id, nil, &run)
		if run.Status != "running" {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("run %s did not finish", id)
	return run
}

func TestExternalTools(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	bin := t.TempDir()
	t.Setenv("SEEKR_TOOL_PATH", bin)
	t.Setenv("PATH", "/usr/bin:/bin")
	// holehe: prints found sites; the arguments are echoed to a file so the
	// test can check that the input was passed as one argument.
	fakeTool(t, bin, "holehe", `printf '%s\n' "$@" > "$SEEKR_ARGS_FILE"
echo "[+] instagram.com"
echo "[-] twitter.com"
echo "[+] spotify.com"
`)
	fakeTool(t, bin, "sherlock", `dir=""; while [ $# -gt 1 ]; do [ "$1" = "--folderoutput" ] && dir="$2"; shift; done
printf 'username,name,url_main,url_user,exists,http_status,response_time_s\n%s,GitHub,https://github.com/,https://github.com/%s,Claimed,200,0.1\n' "$1" "$1" > "$dir/$1.csv"
`)
	fakeTool(t, bin, "exiftool", `echo '[{"SourceFile":"x","EXIF:Artist":"Jane Doe","Composite:GPSLatitude":52.5,"Composite:GPSLongitude":13.4,"System:FileName":"input.jpg"}]'`)
	fakeTool(t, bin, "subfinder", `sleep 30`)
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("SEEKR_ARGS_FILE", argsFile)

	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)

	var tools []map[string]any
	e.do("GET", "/api/external", nil, &tools)
	avail := map[string]bool{}
	for _, tl := range tools {
		avail[tl["id"].(string)] = tl["available"].(bool)
	}
	if !avail["holehe"] || !avail["sherlock"] || avail["ghunt"] {
		t.Fatalf("availability: %v", avail)
	}

	// Inputs that look like options or have the wrong kind are refused.
	for _, bad := range []string{"--help", "-rf", "not an email", ""} {
		if code := e.do("POST", "/api/external/holehe/run", map[string]any{"input": bad}, nil); code != 400 {
			t.Errorf("input %q: %d", bad, code)
		}
	}
	if code := e.do("POST", "/api/external/ghunt/run", map[string]any{"input": "a@gmail.com"}, nil); code != 412 {
		t.Errorf("missing tool: %d", code)
	}

	var run extRun
	if code := e.do("POST", "/api/external/holehe/run", map[string]any{"input": "jane@example.com", "person_id": p.ID}, &run); code != 202 {
		t.Fatalf("run: %d", code)
	}
	run = waitRun(t, e, run.ID)
	if run.Status != "done" || len(run.Items) != 2 || run.Items[0].Value != "Registered on instagram.com" {
		t.Fatalf("holehe run: %+v", run)
	}
	if b, _ := os.ReadFile(argsFile); string(b) != "--only-used\n--no-color\n--no-clear\njane@example.com\n" {
		t.Errorf("arguments: %q", b)
	}
	var saved map[string]int
	e.do("POST", "/api/external/runs/"+run.ID+"/save", map[string]any{"items": []int{1}}, &saved)
	if saved["items"] != 1 {
		t.Fatalf("save: %v", saved)
	}
	var detail struct {
		Items []store.Item `json:"items"`
	}
	e.do("GET", "/api/people/"+p.ID, nil, &detail)
	items := detail.Items
	if len(items) != 1 || items[0].Status != store.ItemSuggested || items[0].Source != "holehe" {
		t.Fatalf("saved items: %+v", items)
	}

	// Sherlock: accounts from the CSV report.
	e.do("POST", "/api/external/sherlock/run", map[string]any{"input": "janedoe"}, &run)
	run = waitRun(t, e, run.ID)
	if len(run.Accounts) != 1 || run.Accounts[0].Username != "janedoe" {
		t.Fatalf("sherlock run: %+v", run)
	}
	e.do("POST", "/api/external/runs/"+run.ID+"/save", map[string]any{"person_id": p.ID, "all": true}, &saved)
	if saved["accounts"] != 1 {
		t.Fatalf("save accounts: %v", saved)
	}

	// ExifTool on stored media.
	var m store.MediaInfo
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")
	e.upload("/api/people/"+p.ID+"/media", "file", "photo.png", png, &m)
	e.do("POST", "/api/external/exiftool/run", map[string]any{"media_id": m.ID}, &run)
	run = waitRun(t, e, run.ID)
	if len(run.Items) != 2 || run.Items[0].Kind != "location" {
		t.Fatalf("exiftool run: %+v", run)
	}
	if d, _ := run.Data.(map[string]any); d["System:FileName"] != nil || d["EXIF:Artist"] != "Jane Doe" {
		t.Errorf("exiftool data: %v", run.Data)
	}

	// A long run can be canceled.
	e.do("POST", "/api/external/subfinder/run", map[string]any{"input": "example.com"}, &run)
	e.do("DELETE", "/api/external/runs/"+run.ID, nil, &run)
	if run.Status != "canceled" {
		t.Fatalf("cancel: %+v", run)
	}
	var runs []extRun
	e.do("GET", "/api/external/runs?person_id="+p.ID, nil, &runs)
	if len(runs) != 2 { // holehe and the ExifTool run on the person's media
		t.Errorf("runs of person: %d", len(runs))
	}
}

func (e *testEnv) upload(path, field, name string, data []byte, out any) int {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile(field, name)
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", e.srv.URL+path, &buf)
	req.Header.Set("X-Seekr", "1")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatalf("upload %s: %q", path, raw)
		}
	}
	return resp.StatusCode
}
