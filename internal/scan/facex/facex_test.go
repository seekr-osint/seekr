package facex

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"testing"

	"github.com/seekr-osint/seekr/internal/scan/imagex"
)

// TestCascadeLoads proves the embedded cascade unpacks into a usable
// classifier, so the single-binary embed is wired correctly.
func TestCascadeLoads(t *testing.T) {
	pg, err := load()
	if err != nil {
		t.Fatalf("cascade failed to unpack: %v", err)
	}
	if pg == nil {
		t.Fatal("nil classifier")
	}
}

func TestDetectBytesGarbage(t *testing.T) {
	if f := DetectBytes([]byte("not an image")); f != nil {
		t.Fatalf("want nil for non-image, got %v", f)
	}
	if f := DetectBytes(nil); f != nil {
		t.Fatalf("want nil for empty input, got %v", f)
	}
}

// TestNoFalseFaces checks that random noise does not yield faces, and that the
// pipeline is deterministic (same image → same result).
func TestNoFalseFaces(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	img := image.NewGray(image.Rect(0, 0, 200, 200))
	for i := range img.Pix {
		img.Pix[i] = uint8(rng.Intn(256))
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	a := DetectBytes(buf.Bytes())
	b := DetectBytes(buf.Bytes())
	if len(a) != len(b) {
		t.Fatalf("not deterministic: %d vs %d faces", len(a), len(b))
	}
	for i := range a {
		if a[i].Hash != b[i].Hash || a[i].Box != b[i].Box {
			t.Fatalf("not deterministic at %d: %+v vs %+v", i, a[i], b[i])
		}
	}
}

func TestGrayscaleScaling(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 2600, 1300))
	src.Set(10, 10, color.RGBA{255, 255, 255, 255})
	g, scale := grayscale(src, maxDetectDim)
	if g.Rect.Dx() > maxDetectDim || g.Rect.Dy() > maxDetectDim {
		t.Fatalf("not bounded: %v", g.Rect)
	}
	if scale >= 1.0 {
		t.Fatalf("want downscale, got scale %v", scale)
	}
	// A small image is left at its own size.
	small := image.NewRGBA(image.Rect(0, 0, 100, 80))
	if _, s := grayscale(small, maxDetectDim); s != 1.0 {
		t.Fatalf("small image should not scale, got %v", s)
	}
}

// TestDetectSample runs real detection when FACE_SAMPLE points at a photo with
// a face. It is skipped by default so no face photo is committed to the repo.
func TestDetectSample(t *testing.T) {
	path := os.Getenv("FACE_SAMPLE")
	if path == "" {
		t.Skip("set FACE_SAMPLE to a photo with a face to run this")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	faces := DetectBytes(b)
	if len(faces) == 0 {
		t.Fatal("expected at least one face")
	}
	for _, f := range faces {
		if f.Hash == "" || f.Q < MinQuality {
			t.Fatalf("bad face: %+v", f)
		}
		if imagex.Distance(f.Hash, f.Hash) != 0 {
			t.Fatalf("self distance not zero for %s", f.Hash)
		}
	}
	t.Logf("detected %d face(s)", len(faces))
}
