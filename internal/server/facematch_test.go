package server

import (
	"bytes"
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/facerec"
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

// TestFaceMatchesEmbedding checks that embedding (recognition) matches are
// found, preferred over heuristic matches, and reported with a similarity.
// It injects embeddings directly, so it needs no model and runs in any build.
func TestFaceMatchesEmbedding(t *testing.T) {
	e := newEnv(t, nil)
	st := e.server.Store
	ctx := context.Background()

	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)

	enc := func(v []float32) string { return facerec.EncodeEmbedding(v) }
	base := []float32{1, 0, 0, 0, 0, 0, 0, 0}
	query := []float32{0.98, 0.2, 0, 0, 0, 0, 0, 0} // cosine ~0.98 with base

	// Recognition match: embedding close, but perceptual hash deliberately far.
	rec := &store.MediaInfo{PersonID: p.ID, Mime: "image/png"}
	st.CreateMedia(ctx, rec, pngBytes(80, 0))
	st.SetMediaFaces(ctx, rec.ID, `[{"hash":"00ff00ff00ff00ff","box":[1,2,3,4],"q":20,"embed":"`+enc(base)+`"}]`)

	// Heuristic match: no embedding, but hash one bit from the query.
	heur := &store.MediaInfo{PersonID: p.ID, Mime: "image/png"}
	st.CreateMedia(ctx, heur, pngBytes(80, 1))
	st.SetMediaFaces(ctx, heur.ID, `[{"hash":"ff00ff00ff00ff01","box":[0,0,1,1],"q":20}]`)

	queryFaces := []facex.Face{{Hash: "ff00ff00ff00ff00", Embed: enc(query)}}
	req := httptest.NewRequest("POST", "/api/tools/face-match", nil)
	res := e.server.faceMatches(req, queryFaces, "")

	if !res.Recognition {
		t.Error("Recognition should be true when the query carries an embedding")
	}
	if len(res.Matches) != 2 {
		t.Fatalf("matches = %d (%+v), want 2", len(res.Matches), res.Matches)
	}
	first := res.Matches[0]
	if first.MediaID != rec.ID || first.Method != "recognition" || first.Similarity < 0.9 {
		t.Fatalf("first match should be the recognition one: %+v", first)
	}
	second := res.Matches[1]
	if second.MediaID != heur.ID || second.Method != "heuristic" || second.Distance != 1 {
		t.Fatalf("second match should be the heuristic one: %+v", second)
	}
}

// TestMediaReviewWorkflow checks that discovered (automated) images enter as
// pending, web uploads as confirmed, the confirm endpoint promotes them, and
// pending images are not used as face references.
func TestMediaReviewWorkflow(t *testing.T) {
	e := newEnv(t, nil)
	st := e.server.Store
	ctx := context.Background()

	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)

	// A web upload is confirmed; an automated (mcp) save is pending.
	webCtx := WithActor(ctx, &Actor{Name: "u", Via: "web", Scope: store.ScopeWrite})
	aiCtx := WithActor(ctx, &Actor{Name: "ai", Via: "mcp", Scope: store.ScopeWrite})
	web, err := e.server.saveImage(webCtx, p.ID, pngBytes(80, 0), "image/png", imageSighting{}, "", "")
	if err != nil || web.Review != "confirmed" {
		t.Fatalf("web upload: review=%q err=%v", web.Review, err)
	}
	ai, err := e.server.saveImage(aiCtx, p.ID, pngBytes(80, 1), "image/png", imageSighting{}, "", "")
	if err != nil || ai.Review != "pending" {
		t.Fatalf("automated save: review=%q err=%v", ai.Review, err)
	}

	// A pending image carrying a matching embedding must NOT be used as a
	// reference; a confirmed one with the same embedding must be.
	emb := facerec.EncodeEmbedding([]float32{1, 0, 0, 0})
	st.SetMediaFaces(ctx, ai.ID, `[{"hash":"00ff00ff00ff00ff","box":[0,0,1,1],"q":20,"embed":"`+emb+`"}]`)
	st.SetMediaFaces(ctx, web.ID, `[{"hash":"00ff00ff00ff00ff","box":[0,0,1,1],"q":20,"embed":"`+emb+`"}]`)

	queryFaces := []facex.Face{{Hash: "ffffffffffffffff", Embed: emb}}
	req := httptest.NewRequest("POST", "/api/tools/face-match", nil)
	res := e.server.faceMatches(req, queryFaces, "")
	if len(res.Matches) != 1 || res.Matches[0].MediaID != web.ID {
		t.Fatalf("only the confirmed image should match: %+v", res.Matches)
	}

	// The confirm endpoint promotes the pending image.
	if code := e.do("POST", "/api/media/"+ai.ID+"/confirm", nil, nil); code != http.StatusNoContent {
		t.Fatalf("confirm status %d", code)
	}
	if m, _, _ := st.GetMedia(ctx, ai.ID); m.Review != "confirmed" {
		t.Errorf("after confirm, review = %q, want confirmed", m.Review)
	}
	res = e.server.faceMatches(req, queryFaces, "")
	if len(res.Matches) != 2 {
		t.Errorf("after confirm, both images should match: %+v", res.Matches)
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
