package facerec

import (
	"math"
	"testing"
)

func TestCosine(t *testing.T) {
	a := []float32{1, 0, 0}
	if got := Cosine(a, a); math.Abs(float64(got)-1) > 1e-6 {
		t.Errorf("cosine of a vector with itself = %v, want 1", got)
	}
	if got := Cosine([]float32{1, 0}, []float32{0, 1}); math.Abs(float64(got)) > 1e-6 {
		t.Errorf("orthogonal cosine = %v, want 0", got)
	}
	if got := Cosine([]float32{1, 0}, []float32{-1, 0}); math.Abs(float64(got)+1) > 1e-6 {
		t.Errorf("opposite cosine = %v, want -1", got)
	}
	if got := Cosine(nil, nil); got != 0 {
		t.Errorf("empty cosine = %v, want 0", got)
	}
	if got := Cosine([]float32{1}, []float32{1, 2}); got != 0 {
		t.Errorf("mismatched length cosine = %v, want 0", got)
	}
}

func TestEmbeddingRoundTrip(t *testing.T) {
	v := []float32{0.5, -0.25, 1.5, 0, -1000.125}
	s := EncodeEmbedding(v)
	got := DecodeEmbedding(s)
	if len(got) != len(v) {
		t.Fatalf("length %d, want %d", len(got), len(v))
	}
	for i := range v {
		if got[i] != v[i] {
			t.Errorf("at %d: %v, want %v", i, got[i], v[i])
		}
	}
	if DecodeEmbedding("") != nil || DecodeEmbedding("!!!") != nil || DecodeEmbedding("YWJj") != nil {
		t.Error("malformed input should decode to nil")
	}
}

func TestNormalize(t *testing.T) {
	v := normalize([]float32{3, 4})
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	if math.Abs(n-1) > 1e-6 {
		t.Errorf("normalized length^2 = %v, want 1", n)
	}
}
