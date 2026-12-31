//go:build recognize

package facerec

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"testing"
)

// TestRealEmbedding runs the actual ONNX model. It is skipped unless the
// runtime library, the model and a face photo are provided via env, so the
// repo ships no model, library or face image:
//
//	SEEKR_ORT_LIB=/path/libonnxruntime.so \
//	SEEKR_FACE_MODEL=/path/w600k_mbf.onnx \
//	FACE_SAMPLE=/path/face.jpg \
//	go test -tags recognize ./internal/scan/facerec/ -run TestRealEmbedding -v
func TestRealEmbedding(t *testing.T) {
	lib, model, sample := os.Getenv("SEEKR_ORT_LIB"), os.Getenv("SEEKR_FACE_MODEL"), os.Getenv("FACE_SAMPLE")
	if model == "" || sample == "" {
		t.Skip("set SEEKR_ORT_LIB, SEEKR_FACE_MODEL and FACE_SAMPLE to run this")
	}
	rec, err := New(Config{LibraryPath: lib, ModelPath: model})
	if err != nil {
		t.Fatal(err)
	}
	defer rec.Close()

	b, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	full := img.Bounds()

	emb, err := rec.Embed(img, full)
	if err != nil {
		t.Fatal(err)
	}
	if len(emb) != EmbedDim {
		t.Fatalf("embedding length %d, want %d", len(emb), EmbedDim)
	}
	// L2-normalized.
	var n float64
	for _, x := range emb {
		n += float64(x) * float64(x)
	}
	if math.Abs(n-1) > 1e-4 {
		t.Errorf("embedding not unit length: %v", n)
	}
	// Deterministic and self-identical.
	emb2, _ := rec.Embed(img, full)
	if c := Cosine(emb, emb2); math.Abs(float64(c)-1) > 1e-5 {
		t.Errorf("same input gave cosine %v, want 1", c)
	}
	// A different region (a corner, mostly not the face) should be less similar
	// than the face is to itself — i.e. the embedding actually varies with input.
	corner := image.Rect(full.Min.X, full.Min.Y, full.Min.X+full.Dx()/3, full.Min.Y+full.Dy()/3)
	other, _ := rec.Embed(img, corner)
	if c := Cosine(emb, other); c >= 0.999 {
		t.Errorf("distinct regions gave near-identical embeddings (cosine %v)", c)
	}
	t.Logf("face vs corner cosine = %.3f", Cosine(emb, other))
}
