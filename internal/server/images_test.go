package server

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

// testPicture draws a picture with a pattern; size changes only the scale.
func testPicture(size int, pattern int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			fx, fy := float64(x)/float64(size), float64(y)/float64(size)
			var v float64
			if pattern == 0 {
				v = fx*0.7 + fy*0.3 // diagonal gradient
				if (fx-0.5)*(fx-0.5)+(fy-0.4)*(fy-0.4) < 0.05 {
					v = 1 - v // a "face"
				}
			} else {
				v = 1 - fy // vertical gradient, other way round
				if int(fx*4)%2 == 0 {
					v = v * 0.3
				}
			}
			c := uint8(v * 255)
			img.Set(x, y, color.RGBA{c, c / 2, 255 - c, 255})
		}
	}
	return img
}

func TestSaveImageDuplicates(t *testing.T) {
	var big, small, other bytes.Buffer
	png.Encode(&big, testPicture(400, 0))
	jpeg.Encode(&small, testPicture(96, 0), &jpeg.Options{Quality: 70}) // same picture, resized and re-compressed
	png.Encode(&other, testPicture(200, 1))
	files := map[string][]byte{"/github.png": small.Bytes(), "/linkedin.png": big.Bytes(), "/article.png": other.Bytes(), "/github-again.png": small.Bytes()}
	img := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[r.URL.Path]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer img.Close()

	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	save := func(path, page string) (int, savedImage) {
		var res savedImage
		code := e.do("POST", "/api/people/"+p.ID+"/media", map[string]any{"url": img.URL + path, "page_url": page, "caption": path}, &res)
		return code, res
	}

	code, first := save("/github.png", "https://github.com/jane")
	if code != http.StatusCreated || first.Duplicate {
		t.Fatalf("first save: %d %+v", code, first)
	}
	code, second := save("/linkedin.png", "https://linkedin.com/in/jane")
	if code != http.StatusOK || !second.Duplicate || second.ID != first.ID || !second.Replaced {
		t.Fatalf("same picture, larger: %d %+v", code, second)
	}
	if second.Meta["width"] != float64(400) {
		t.Errorf("larger copy should be kept: %+v", second.Meta)
	}
	code, again := save("/github-again.png", "https://github.com/jane")
	if code != http.StatusOK || !again.Duplicate || again.Replaced || again.Distance > dupDistance {
		t.Errorf("smaller copy again: %d %+v", code, again)
	}
	seen, _ := again.Meta["seen_at"].([]any)
	if len(seen) != 2 {
		t.Errorf("seen_at should list GitHub and LinkedIn once each: %+v", seen)
	}
	code, art := save("/article.png", "https://kit.edu/news/1")
	if code != http.StatusCreated || art.Duplicate || art.ID == first.ID {
		t.Errorf("different picture should be stored: %d %+v", code, art)
	}
	var person struct {
		store.Person
		Media []store.MediaInfo `json:"media"`
	}
	e.do("GET", "/api/people/"+p.ID, nil, &person)
	if len(person.Media) != 2 {
		t.Errorf("expected 2 images, got %d", len(person.Media))
	}
	if person.AvatarID != first.ID {
		t.Errorf("first picture should become the avatar: %q", person.AvatarID)
	}
}
