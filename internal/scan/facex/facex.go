// Package facex finds the regions of human faces in an image and reduces each
// to a short perceptual descriptor, so that the same face framed in a similar
// way can be recognized again.
//
// It is deliberately limited. It does not build a biometric face embedding and
// cannot identify a stranger: it only tells whether two pictures plausibly show
// the same person. seekr uses it to match a picture against the people already
// in a case, never to search the open web for a face. Treat every match as a
// lead to verify, not proof.
package facex

import (
	"bytes"
	_ "embed" // for //go:embed of the cascade
	"image"
	"image/color"
	_ "image/gif"  // register decoders
	_ "image/jpeg" //
	_ "image/png"  //
	"sort"
	"sync"

	pigo "github.com/esimov/pigo/core"
	"github.com/seekr-osint/seekr/internal/scan/imagex"
)

// cascade is the pigo face-detection classifier, embedded so seekr stays a
// single binary with no model files to ship.
//
//go:embed facefinder
var cascade []byte

// MinQuality is the lowest pigo detection score kept. Lower scores are mostly
// false positives (patterns that happen to look face-like).
const MinQuality = 5.0

// maxDetectDim bounds the longest side used for detection and hashing. Larger
// images are sampled down first, which keeps the cost of a scan predictable.
const maxDetectDim = 1280

// MaxFaces caps how many faces are described per image, strongest first.
const MaxFaces = 12

// Face is one detected face: its descriptor hash, its box in the original
// image ([x, y, w, h]) and the detection quality.
type Face struct {
	Hash string `json:"hash"`
	Box  [4]int `json:"box"`
	Q    int    `json:"q"`
	// Embed is an optional recognition embedding of this face, filled in by the
	// server's face recognizer (package facerec) when it is available. facex
	// itself never sets it. It lets the same person be matched across different
	// pictures, where the perceptual Hash only matches near-identical framings.
	Embed string `json:"embed,omitempty"`
}

// Rect returns the face box as an image.Rectangle.
func (f Face) Rect() image.Rectangle {
	return image.Rect(f.Box[0], f.Box[1], f.Box[0]+f.Box[2], f.Box[1]+f.Box[3])
}

var (
	classifier *pigo.Pigo
	initOnce   sync.Once
	initErr    error
)

func load() (*pigo.Pigo, error) {
	initOnce.Do(func() {
		classifier, initErr = pigo.NewPigo().Unpack(cascade)
	})
	return classifier, initErr
}

// DetectBytes decodes image bytes and returns the faces found in them. It
// returns nil when the image cannot be decoded or holds no detectable face.
func DetectBytes(b []byte) []Face {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	return Detect(img)
}

// Detect returns the faces found in an already-decoded image.
func Detect(img image.Image) []Face {
	pg, err := load()
	if err != nil {
		return nil
	}
	gray, scale := grayscale(img, maxDetectDim)
	rows, cols := gray.Rect.Dy(), gray.Rect.Dx()
	if rows < 20 || cols < 20 {
		return nil
	}
	minDim := rows
	if cols < minDim {
		minDim = cols
	}
	minSize := minDim / 20
	if minSize < 20 {
		minSize = 20
	}
	dets := pg.RunCascade(pigo.CascadeParams{
		MinSize:     minSize,
		MaxSize:     minDim,
		ShiftFactor: 0.1,
		ScaleFactor: 1.1,
		ImageParams: pigo.ImageParams{Pixels: gray.Pix, Rows: rows, Cols: cols, Dim: cols},
	}, 0.0)
	dets = pg.ClusterDetections(dets, 0.18)

	out := make([]Face, 0, len(dets))
	for _, d := range dets {
		if d.Q < MinQuality {
			continue
		}
		// d.Col/d.Row is the box centre, d.Scale its side, in the sampled image.
		side := d.Scale
		x0, y0 := d.Col-side/2, d.Row-side/2
		rect := image.Rect(x0, y0, x0+side, y0+side).Intersect(gray.Bounds())
		if rect.Dx() < 9 || rect.Dy() < 8 {
			continue
		}
		hash := imagex.DHashImage(gray.SubImage(rect))
		if hash == "" {
			continue
		}
		// Map the box back to the original image's pixel coordinates.
		out = append(out, Face{
			Hash: hash,
			Box:  [4]int{int(float64(x0) / scale), int(float64(y0) / scale), int(float64(side) / scale), int(float64(side) / scale)},
			Q:    int(d.Q),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Q > out[j].Q })
	if len(out) > MaxFaces {
		out = out[:MaxFaces]
	}
	return out
}

// grayscale converts img to greyscale, sampling it down so the longest side is
// at most maxDim. It returns the greyscale image and the scale applied
// (sampled size ÷ original size), so boxes can be mapped back.
func grayscale(img image.Image, maxDim int) (*image.Gray, float64) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return image.NewGray(image.Rect(0, 0, 0, 0)), 1
	}
	longest := w
	if h > longest {
		longest = h
	}
	scale := 1.0
	if longest > maxDim {
		scale = float64(maxDim) / float64(longest)
	}
	dw, dh := int(float64(w)*scale), int(float64(h)*scale)
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	g := image.NewGray(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := b.Min.Y + int(float64(y)/scale)
		for x := 0; x < dw; x++ {
			sx := b.Min.X + int(float64(x)/scale)
			r, gg, bb, _ := img.At(sx, sy).RGBA()
			lum := (299*r + 587*gg + 114*bb) / 1000
			g.SetGray(x, y, color.Gray{Y: uint8(lum >> 8)})
		}
	}
	return g, scale
}
