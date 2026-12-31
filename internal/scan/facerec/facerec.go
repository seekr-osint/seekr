// Package facerec computes face embeddings so the same person can be
// recognized across different pictures — glasses on or off, younger or older,
// a different pose — which the perceptual hash in package facex cannot do.
//
// It is an opt-in capability. Embedding inference needs a neural model and the
// ONNX Runtime, which require cgo, so the real implementation is built only
// with the "recognize" build tag; the default build compiles a stub whose
// New returns ErrUnsupported and keeps seekr a single static binary.
//
// Even with embeddings, seekr only ever compares a picture against the people
// already in a case (and the confirmed reference photos of a subject). It does
// not search the open web for a face and cannot identify a stranger. A match
// is a lead to verify, not proof of identity.
package facerec

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"math"
)

// EmbedDim is the length of an embedding vector produced by the bundled model.
const EmbedDim = 512

// ErrUnsupported is returned by New in builds without the "recognize" tag, or
// when the model/runtime is not configured.
var ErrUnsupported = errors.New("face recognition is not available in this build (rebuild with -tags recognize)")

// Config locates the ONNX Runtime shared library and the embedding model.
type Config struct {
	// LibraryPath is the absolute path to libonnxruntime.so (or the platform
	// equivalent). Empty lets the runtime try its default search.
	LibraryPath string
	// ModelPath is the absolute path to the face-embedding ONNX model.
	ModelPath string
	// Margin expands the detected face box by this fraction on each side before
	// the crop is resized to the model input, since detection boxes are tighter
	// than the model expects. 0 uses a sensible default.
	Margin float64
}

// Recognizer turns the face in a region of an image into an embedding vector.
// Implementations are safe for concurrent use.
type Recognizer interface {
	// Embed returns the L2-normalized embedding of the face in box.
	Embed(img image.Image, box image.Rectangle) ([]float32, error)
	// Close releases the model and runtime.
	Close() error
}

// Cosine returns the cosine similarity of two embeddings, in [-1, 1]. For the
// L2-normalized vectors Embed returns this is their dot product. It returns 0
// for mismatched or empty vectors.
func Cosine(a, b []float32) float32 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float32(dot / (math.Sqrt(na) * math.Sqrt(nb)))
}

// normalize scales v to unit L2 length in place and returns it.
func normalize(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if n == 0 {
		return v
	}
	inv := float32(1 / math.Sqrt(n))
	for i := range v {
		v[i] *= inv
	}
	return v
}

// EncodeEmbedding packs an embedding as base64 of its little-endian float32
// bytes, for compact storage.
func EncodeEmbedding(v []float32) string {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return base64.StdEncoding.EncodeToString(b)
}

// DecodeEmbedding reverses EncodeEmbedding. It returns nil for empty or
// malformed input.
func DecodeEmbedding(s string) []float32 {
	if s == "" {
		return nil
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}
