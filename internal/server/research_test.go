package server

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

func TestDocumentMetadataTool(t *testing.T) {
	e := newEnv(t, nil)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("docProps/core.xml")
	w.Write([]byte(`<cp:coreProperties><dc:creator>Jane Doe</dc:creator></cp:coreProperties>`))
	w, _ = zw.Create("word/document.xml")
	w.Write([]byte(`<w:document/>`))
	zw.Close()
	var out struct {
		Meta struct {
			Format string   `json:"format"`
			People []string `json:"people"`
		} `json:"meta"`
	}
	if code := e.upload("/api/tools/document", "file", "report.docx", buf.Bytes(), &out); code != 200 {
		t.Fatalf("status %d", code)
	}
	if out.Meta.Format != "docx" || len(out.Meta.People) != 1 || out.Meta.People[0] != "Jane Doe" {
		t.Errorf("%+v", out)
	}
	if code := e.do("POST", "/api/tools/document", map[string]string{"url": "file:///etc/passwd"}, nil); code != 400 {
		t.Errorf("file URL: %d", code)
	}
}

func TestSunTool(t *testing.T) {
	e := newEnv(t, nil)
	var out struct {
		Day struct {
			Sunrise   string `json:"sunrise"`
			Positions []any  `json:"positions"`
		} `json:"day"`
		At struct {
			Elevation float64 `json:"elevation"`
		} `json:"at"`
	}
	if code := e.do("GET", "/api/tools/sun?lat=52.52&lon=13.405&date=2024-06-21&tz=Europe/Berlin&time=13:07&step=30", nil, &out); code != 200 {
		t.Fatalf("status %d", code)
	}
	if len(out.Day.Positions) != 48 || out.Day.Sunrise == "" || out.At.Elevation < 60 {
		t.Errorf("%+v", out)
	}
	for _, bad := range []string{"lat=100&lon=0", "lat=1&lon=1&tz=Mars/Base", "lat=1&lon=1&date=21.06.2024"} {
		if code := e.do("GET", "/api/tools/sun?"+bad, nil, nil); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
}

func TestSocialToolMarksKnownPeople(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/users/jane":
			fmt.Fprint(w, `{"login": "jane", "followers": 2, "following": 1}`)
		case "/users/jane/followers":
			fmt.Fprint(w, `[{"login": "Bob"}, {"login": "stranger"}]`)
		case "/users/jane/following":
			fmt.Fprint(w, `[{"login": "bob"}]`)
		}
	}))
	defer gh.Close()
	old := tools.GitHubAPI
	tools.GitHubAPI = gh.URL
	defer func() { tools.GitHubAPI = old }()

	e := newEnv(t, nil)
	var bob store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Bob"}, &bob)
	e.server.Store.UpsertAccount(t.Context(), &store.Account{PersonID: bob.ID, Service: "GitHub", Username: "bob", URL: "https://github.com/bob", Status: store.AccountConfirmed, Data: store.JSONMap{}})
	var out struct {
		Known []KnownAccount `json:"known"`
		Graph struct {
			Mutuals []tools.SocialAccount `json:"mutuals"`
		} `json:"graph"`
	}
	if code := e.do("GET", "/api/tools/social/github?handle=jane", nil, &out); code != 200 {
		t.Fatalf("status %d", code)
	}
	if len(out.Known) != 1 || out.Known[0].PersonName != "Bob" || out.Known[0].Relation != "mutual" || len(out.Graph.Mutuals) != 1 {
		t.Errorf("%+v", out)
	}
}

func TestMapPhotosAndPlaces(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "location", "value": "48.8584, 2.2945", "label": "Photo spot"}, nil)
	e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "location", "value": "Paris"}, nil)
	var m store.MediaInfo
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")
	e.upload("/api/people/"+p.ID+"/media", "file", "x.png", png, &m)
	e.server.Store.SetMediaAnalysis(t.Context(), m.ID, store.JSONMap{"gps": map[string]any{"latitude": 1.5, "longitude": 2.5}}, "")
	var out struct {
		Photos []PhotoPoint `json:"photos"`
		Places []PlacePoint `json:"places"`
	}
	e.do("GET", "/api/map", nil, &out)
	if len(out.Photos) != 1 || out.Photos[0].Latitude != 1.5 || len(out.Places) != 1 || out.Places[0].Label != "Photo spot" {
		t.Errorf("%+v", out)
	}
}

func TestSiteListsEndpoints(t *testing.T) {
	e := newEnv(t, nil)
	data := `{"Example": {"errorType": "status_code", "url": "https://example.invalid/{}", "urlMain": "x", "username_claimed": "a"}}`
	dir := e.server.SiteListsDir
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "sherlock.json"), []byte(data), 0o600)
	e.server.loadCustomServices()
	var st struct {
		Lists []struct {
			ID         string `json:"id"`
			Downloaded bool   `json:"downloaded"`
			Enabled    bool   `json:"enabled"`
			Used       int    `json:"used"`
		} `json:"lists"`
	}
	e.do("GET", "/api/services/lists", nil, &st)
	if !st.Lists[1].Downloaded || st.Lists[1].Enabled {
		t.Fatalf("%+v", st)
	}
	before := e.server.services().Len()
	e.do("PUT", "/api/settings", map[string]any{"sitelist_sherlock": true}, nil)
	if e.server.services().Len() != before+1 || e.server.services().Get("Example").Source != "sherlock" {
		t.Fatal("enabling the list did not add its sites")
	}
	// A scan limited to the built-in sources skips the list.
	if n := len(e.server.selectServicesFrom(nil, []string{"builtin"})); n != before {
		t.Errorf("builtin sources: %d", n)
	}
	if n := len(e.server.selectServicesFrom(nil, []string{"sherlock"})); n != 1 {
		t.Errorf("sherlock sources: %d", n)
	}
	if code := e.do("DELETE", "/api/services/lists/sherlock", nil, &st); code != 200 || st.Lists[1].Downloaded {
		t.Errorf("delete: %d %+v", code, st)
	}
	if e.server.services().Len() != before {
		t.Error("removed list still used")
	}
}

func TestURLParamsAreDecoded(t *testing.T) {
	e := newEnv(t, nil)
	// The browser encodes "@" and "+" with encodeURIComponent.
	var res map[string]any
	if code := e.do("GET", "/api/tools/phone/%2B4930123456?region=", nil, &res); code != 200 || res["valid"] != true {
		t.Fatalf("encoded phone number not decoded: %v", res)
	}
}

func TestTileProxy(t *testing.T) {
	var ua string
	hits := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		ua = r.Header.Get("User-Agent")
		w.Write([]byte("\x89PNG tile " + r.URL.Path))
	}))
	defer ts.Close()
	old := TileURL
	TileURL = ts.URL + "/%d/%d/%d.png"
	defer func() { TileURL = old }()
	e := newEnv(t, nil)
	for i := 0; i < 2; i++ {
		resp, err := http.Get(e.srv.URL + "/api/tiles/3/4/5")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || string(b) != "\x89PNG tile /3/4/5.png" || resp.Header.Get("Content-Type") != "image/png" {
			t.Fatalf("got %d %q", resp.StatusCode, b)
		}
	}
	if hits != 1 {
		t.Fatalf("tile fetched %d times, want 1 (cached)", hits)
	}
	if !strings.HasPrefix(ua, "seekr/") {
		t.Fatalf("User-Agent %q does not identify seekr", ua)
	}
	if c := e.do("GET", "/api/tiles/3/8/0", nil, nil); c != 400 {
		t.Fatalf("out-of-range tile: %d", c)
	}
}
