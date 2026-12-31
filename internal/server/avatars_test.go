package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

// face draws a picture with a pattern that depends on seed.
func face(seed int) image.Image {
	img := image.NewGray(image.Rect(0, 0, 90, 80))
	for y := range 80 {
		for x := range 90 {
			img.Set(x, y, color.Gray{Y: uint8((x/10*37*seed + y/10*91 + x/10*(y/10)*seed*13) % 256)})
		}
	}
	return img
}

func TestAccountPictureHistory(t *testing.T) {
	AllowPrivatePages = true
	defer func() { AllowPrivatePages = false }()
	var pic bytes.Buffer
	png.Encode(&pic, face(1))
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/me.png" {
			w.Write(pic.Bytes())
			return
		}
		w.Write([]byte(`{"name":"Jane","bio":"hi","pic":"http://` + r.Host + `/me.png"}`))
	}))
	defer site.Close()
	e := newEnv(t, nil)
	svc := map[string]any{"name": "Local", "category": "other", "url": site.URL + "/{{.Username}}", "exists": map[string]any{"json_path": "name"},
		"info": map[string]any{"display_name": "json:name", "bio": "json:bio", "avatar": "json:pic"}}
	raw, _ := json.Marshal([]any{svc})
	if code := e.do("PUT", "/api/services/custom", map[string]string{"content": string(raw)}, nil); code >= 300 {
		t.Fatalf("custom service: %d", code)
	}
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	var res struct{ Accounts []store.Account }
	if code := e.do("POST", "/api/people/"+p.ID+"/scan", map[string]any{"username": "jane", "services": []string{"Local"}}, &res); code != 200 || len(res.Accounts) != 1 {
		t.Fatalf("scan: %d %+v", code, res)
	}
	e.server.background.Wait()
	acc := "/api/accounts/" + res.Accounts[0].ID
	history := func(want int) []store.AccountSnapshot {
		t.Helper()
		var h []store.AccountSnapshot
		e.do("GET", acc+"/history", nil, &h)
		if len(h) != want || h[0].AvatarID == "" {
			t.Fatalf("history: %+v", h)
		}
		return h
	}
	first := history(1)[0].AvatarID

	// Compressed again: the same picture.
	pic.Reset()
	jpeg.Encode(&pic, face(1), nil)
	e.do("POST", acc+"/refresh", nil, nil)
	history(1)

	// A new picture at the same address, noticed by a monitor.
	m := store.Monitor{Kind: store.MonitorAccount, Target: res.Accounts[0].ID, State: store.JSONMap{}, PersonID: p.ID}
	ctx := WithActor(context.Background(), &Actor{Name: "monitor", Via: "system", Scope: store.ScopeWrite, Admin: true})
	if err := e.server.Store.CreateMonitor(ctx, &m); err != nil {
		t.Fatal(err)
	}
	e.server.runMonitor(ctx, m.ID)
	pic.Reset()
	png.Encode(&pic, face(3))
	e.server.runMonitor(ctx, m.ID)
	h := history(2)
	if h[1].AvatarID != first || h[0].AvatarID == first {
		t.Errorf("history: %+v", h)
	}
	alerts, err := e.server.Store.ListAlerts(ctx, false, 10)
	if err != nil || len(alerts) != 1 || !strings.Contains(alerts[0].Detail, "new profile picture") {
		t.Errorf("alerts: %+v %v", alerts, err)
	}
	resp, err := http.Get(e.srv.URL + acc + "/avatars/" + first)
	if err != nil || resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/png" {
		t.Errorf("stored picture: %v %v", resp, err)
	}

	// Switched off, nothing is downloaded.
	e.do("PUT", "/api/settings", map[string]any{"avatar_history": false}, nil)
	pic.Reset()
	png.Encode(&pic, face(5))
	e.do("POST", acc+"/refresh", nil, nil)
	history(2)
}
