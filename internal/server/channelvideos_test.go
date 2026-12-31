package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

// channelYtdlp installs a yt-dlp that lists the lines of the file "list" and
// "downloads" videos of the size in "size-<id>" (default 1000 bytes).
func channelYtdlp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
D="` + dir + `"
for a; do url="$a"; done
printf '%s\n' "$@" "" >> "$D/args"
case "$url" in
*/videos) cat "$D/list"; exit 0;;
*/shorts) echo "ERROR: [youtube:tab] This channel does not have a shorts tab" >&2; exit 1;;
esac
id="${url##*=}"
if [ -f "$D/fail-$id" ]; then echo "ERROR: [youtube] $id: $(cat "$D/fail-$id")" >&2; exit 1; fi
if [ -f "$D/big-$id" ]; then echo "[download] File is larger than max-filesize (9 bytes > 5 bytes). Aborting."; echo sound > video.f140.m4a; exit 0; fi
head -c "$(cat "$D/size-$id" 2>/dev/null || echo 1000)" /dev/zero > video.mp4
echo '{"title":"A","upload_date":"20260102","duration":61.5}' > video.info.json
`
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEEKR_TOOL_PATH", dir)
	AllowPrivatePages = true
	t.Cleanup(func() { AllowPrivatePages = false })
	return dir
}

func TestChannelVideos(t *testing.T) {
	dir := channelYtdlp(t)
	put := func(name, text string) { os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644) }
	put("list", `{"id":"aaaaaaaaaaa","title":"First","duration":60}
{"id":"bbbbbbbbbbb","title":"Long","duration":7200}
{"id":"ccccccccccc","title":"Big","duration":60}
{"id":"ddddddddddd","title":"Private","duration":60}
{"id":"../../../etc","title":"Bad","duration":60}
{"id":"eeeeeeeeeee","title":"Soon","duration":null}
`)
	put("big-ccccccccccc", "")
	put("fail-ddddddddddd", "Private video. Sign in if you've been granted access")
	put("fail-eeeeeeeeeee", "Premieres in 3 hours")
	e := newEnv(t, nil)
	e.server.VideosDir = filepath.Join(t.TempDir(), "videos")
	if free, ok := diskFree(os.TempDir()); ok && free < minFreeDisk+100<<20 {
		t.Skip("not enough free disk space")
	}
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	var yt, gh store.Account
	e.do("POST", "/api/people/"+p.ID+"/accounts", map[string]any{"service": "YouTube", "username": "jane"}, &yt)
	e.do("POST", "/api/people/"+p.ID+"/accounts", map[string]any{"service": "GitHub", "username": "jane"}, &gh)
	if code := e.do("GET", "/api/accounts/"+gh.ID+"/videos", nil, nil); code != 400 {
		t.Errorf("videos of a GitHub account: %d", code)
	}
	base := "/api/accounts/" + yt.ID + "/videos"
	type state struct {
		Job    store.ChannelJob
		Videos []store.ChannelVideo
	}
	run := func() (s state) {
		t.Helper()
		if code := e.do("POST", base+"/run", nil, nil); code != http.StatusAccepted {
			t.Fatalf("run: %d", code)
		}
		e.server.background.Wait()
		e.do("GET", base, nil, &s)
		return s
	}
	files := func() int {
		f, _ := os.ReadDir(e.server.VideosDir)
		return len(f)
	}

	for _, bad := range []map[string]any{{"max_mb": 0}, {"quality": "best; rm"}, {"since": "yesterday"}, {"every_hours": 1}, {"max_videos": 100000}} {
		if code := e.do("PUT", base, map[string]any{"options": bad}, nil); code != 400 {
			t.Errorf("%v: %d", bad, code)
		}
	}
	if code := e.do("PUT", base, map[string]any{"options": map[string]any{"max_videos": 7, "max_mb": 50, "quality": "480", "since": "2025-06-01", "shorts": true}}, nil); code != 200 {
		t.Fatalf("options: %d", code)
	}
	s := run()
	got := map[string]string{}
	var saved store.ChannelVideo
	for _, v := range s.Videos {
		got[v.Title] = v.Status + ": " + v.Note
		if v.Status == store.VideoSaved {
			saved = v
		}
	}
	if len(got) != 4 || got["First"] != "saved: " || got["Long"] != "skipped: longer than 30 minutes" || got["Big"] != "skipped: larger than 50 MB" ||
		!strings.Contains(got["Private"], "Private video") || s.Job.LastError != "" || s.Job.LastNote != "1 new, 3 outside the limits" || files() != 1 {
		t.Errorf("first run: %v, %+v, %d files", got, s.Job, files())
	}
	if saved.Size != 1000 || saved.Uploaded != "2026-01-02" || saved.Seconds != 61.5 || len(saved.SHA256) != 64 {
		t.Errorf("saved video: %+v", saved)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args"))
	for _, want := range []string{"1:7\n", "https://www.youtube.com/@jane/videos\n", "@jane/shorts\n", "52428800\n", "!is_live & duration <=? 1800 & upload_date >=? 20250601\n", "[height<=480]"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("missing yt-dlp argument %q in %s", want, args)
		}
	}
	resp, _ := http.Get(e.srv.URL + base + "/" + saved.ID + "/file")
	if b, _ := io.ReadAll(resp.Body); len(b) != 1000 || resp.Header.Get("Content-Type") != "video/mp4" {
		t.Errorf("file: %d bytes, %v", len(b), resp.Header)
	}

	// A deleted video is not downloaded again; new limits retry the skipped.
	if code := e.do("DELETE", base+"/"+saved.ID, nil, nil); code != 204 || files() != 0 {
		t.Errorf("delete: %d, %d files", code, files())
	}
	os.Remove(filepath.Join(dir, "big-ccccccccccc"))
	if s = run(); s.Job.LastNote != "0 new, 0 outside the limits" {
		t.Errorf("second run: %+v", s.Job)
	}
	e.do("PUT", base, map[string]any{"options": map[string]any{"max_mb": 60}}, nil)
	if s = run(); s.Job.LastNote != "1 new, 2 outside the limits" || files() != 1 {
		t.Errorf("after new limits: %+v", s.Job)
	}

	// The total limit ends a run. Size not announced beforehand still counts.
	put("list", `{"id":"fffffffffff","title":"F","duration":60}`)
	put("size-fffffffffff", "3000000")
	e.do("PUT", base, map[string]any{"options": map[string]any{"max_total_mb": 2}}, nil)
	if s = run(); !strings.Contains(s.Job.LastError, "limit of 2 MB for this account") || files() != 1 {
		t.Errorf("total limit: %+v, %d files", s.Job, files())
	}
	e.do("PUT", base, map[string]any{"options": map[string]any{"max_total_mb": 100}}, nil)
	e.do("PUT", "/api/settings", map[string]any{"video_storage_limit": "1"}, nil)
	if s = run(); !strings.Contains(s.Job.LastError, "all accounts") {
		t.Errorf("limit of all accounts: %+v", s.Job)
	}

	// A site that blocks ends the run.
	e.do("PUT", "/api/settings", map[string]any{"video_storage_limit": ""}, nil)
	put("fail-fffffffffff", "Sign in to confirm you're not a bot")
	if s = run(); !strings.Contains(s.Job.LastError, "not a bot") {
		t.Errorf("blocked: %+v", s.Job)
	}
	os.Remove(filepath.Join(dir, "fail-fffffffffff"))

	// Automatic runs, once per pause.
	ctx := WithActor(context.Background(), &Actor{Name: "monitor", Via: "system", Scope: store.ScopeWrite, Admin: true})
	e.do("PUT", base, map[string]any{"auto": true}, nil)
	e.server.startDueChannelJobs(ctx)
	e.server.background.Wait()
	if files() != 1 {
		t.Errorf("an automatic run started before its pause was over")
	}
	e.server.Store.DB().Exec(`UPDATE channel_jobs SET last_run = '2020-01-01T00:00:00Z'`)
	e.server.startDueChannelJobs(ctx)
	e.server.background.Wait()
	if files() != 2 {
		t.Errorf("%d files after the automatic run", files())
	}

	// Files go with the person.
	e.do("DELETE", "/api/people/"+p.ID, nil, nil)
	if files() != 0 {
		t.Errorf("%d files left after deleting the person", files())
	}
}

func TestChannelURL(t *testing.T) {
	for _, c := range [][3]string{
		{"YouTube", "jane", "https://www.youtube.com/@jane"},
		{"YouTube", "@jane", "https://www.youtube.com/@jane"},
		{"Video", "https://www.youtube.com/channel/UC123/about?x=1", "https://www.youtube.com/channel/UC123"},
		{"youtube.com", "https://m.youtube.com/@j%C3%A4ne", "https://www.youtube.com/@j%C3%A4ne"},
		{"Video", "https://www.youtube.com.evil.example/@jane", ""},
		{"GitHub", "jane", ""},
	} {
		a := store.Account{Service: c[0], Username: c[1]}
		if strings.HasPrefix(c[1], "http") {
			a = store.Account{Service: c[0], Username: "x", URL: c[1]}
		}
		if got := channelURL(a); got != c[2] {
			t.Errorf("%v: %q", c, got)
		}
	}
}
