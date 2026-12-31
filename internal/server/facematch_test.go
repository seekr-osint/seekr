package server

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/facex"
	"github.com/seekr-osint/seekr/internal/store"
)

func pngBytes(size, pattern int) []byte {
	var b bytes.Buffer
	png.Encode(&b, testPicture(size, pattern))
	return b.Bytes()
}

// TestFaceMatchesLogic checks the matching, lazy scanning and best-per-image
// behaviour with hand-built descriptors, so it does not depend on detecting a
// real face.
func TestFaceMatchesLogic(t *testing.T) {
	e := newEnv(t, nil)
	st := e.server.Store
	ctx := context.Background()

	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)

	// A stored image with an injected face descriptor the query will match.
	match := &store.MediaInfo{PersonID: p.ID, Mime: "image/png"}
	if err := st.CreateMedia(ctx, match, pngBytes(80, 0)); err != nil {
		t.Fatal(err)
	}
	st.SetMediaFaces(ctx, match.ID, `[{"hash":"ff00ff00ff00ff00","box":[1,2,3,4],"q":20}]`)

	// A stored image whose face is far from the query.
	far := &store.MediaInfo{PersonID: p.ID, Mime: "image/png"}
	if err := st.CreateMedia(ctx, far, pngBytes(80, 1)); err != nil {
		t.Fatal(err)
	}
	st.SetMediaFaces(ctx, far.ID, `[{"hash":"0f0f0f0f0f0f0f0f","box":[0,0,1,1],"q":20}]`)

	// A stored image never scanned for faces (faces column NULL).
	raw := &store.MediaInfo{PersonID: p.ID, Mime: "image/png"}
	if err := st.CreateMedia(ctx, raw, pngBytes(120, 0)); err != nil {
		t.Fatal(err)
	}

	queryFaces := []facex.Face{{Hash: "ff00ff00ff00ff01"}} // 1 bit from match, far from the rest
	req := httptest.NewRequest("POST", "/api/tools/face-match", nil)
	res := e.server.faceMatches(req, queryFaces, "")

	if res.QueryFaces != 1 {
		t.Fatalf("query_faces = %d, want 1", res.QueryFaces)
	}
	if len(res.Matches) != 1 {
		t.Fatalf("matches = %d (%+v), want 1", len(res.Matches), res.Matches)
	}
	if res.Matches[0].MediaID != match.ID || res.Matches[0].Distance != 1 || res.Matches[0].PersonName != "Jane" {
		t.Fatalf("unexpected match: %+v", res.Matches[0])
	}
	if res.Pending != 0 {
		t.Errorf("pending = %d, want 0 (budget available for lazy scan)", res.Pending)
	}
	// The never-scanned image should have been scanned lazily during the call.
	rows, _ := st.AllMediaFaces(ctx)
	for _, r := range rows {
		if !r.Scanned {
			t.Errorf("media %s still unscanned after a match run", r.ID)
		}
	}
}

// TestFaceMatchEndpoint exercises the HTTP route end to end. A synthetic image
// has no detectable face, so it returns zero query faces and no matches.
func TestFaceMatchEndpoint(t *testing.T) {
	e := newEnv(t, nil)
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(pngBytes(200, 0))
	}))
	defer img.Close()

	var out faceMatchResult
	code := e.do("POST", "/api/tools/face-match", map[string]any{"url": img.URL + "/x.png"}, &out)
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if out.QueryFaces != 0 || len(out.Matches) != 0 {
		t.Fatalf("want no faces/matches for a synthetic image, got %+v", out)
	}

	// A non-image URL is rejected.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("not an image"))
	}))
	defer bad.Close()
	if code := e.do("POST", "/api/tools/face-match", map[string]any{"url": bad.URL}, nil); code != http.StatusBadRequest {
		t.Errorf("non-image URL: status %d, want 400", code)
	}
}
