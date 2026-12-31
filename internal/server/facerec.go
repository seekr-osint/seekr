package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strconv"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/scan/facerec"
	"github.com/seekr-osint/seekr/internal/scan/facex"
	"github.com/seekr-osint/seekr/internal/scan/imagex"
)

// FaceVerify is how strongly a picture's face matches a person's confirmed
// reference photos. It is a lead to verify, not proof of identity.
type FaceVerify struct {
	// Method is "recognition" (embedding cosine) or "heuristic" (perceptual hash).
	Method string `json:"method"`
	// Similarity is the embedding cosine (0..1), for recognition matches.
	Similarity float64 `json:"similarity,omitempty"`
	// Distance is the perceptual-hash distance (0..64), for heuristic matches.
	Distance int `json:"distance,omitempty"`
}

// defaultFaceModelURL is the face-embedding model fetched on first use when
// recognition is enabled. It is InsightFace's MobileFace (w600k_mbf, 112x112,
// 512-d), released for non-commercial research use — hence it is downloaded
// with the user's consent rather than shipped in the repository.
const defaultFaceModelURL = "https://github.com/yakhyo/face-reidentification/releases/download/v0.0.1/w600k_mbf.onnx"

// faceCosineThreshold is the default lowest cosine similarity between two face
// embeddings still reported as the same person. Embedding similarity for the
// same person is typically well above this; different people fall below it.
// It can be overridden with the face_match_threshold setting and should be
// tuned against real images.
const faceCosineThreshold = 0.36

// faceRecognitionAvailable reports whether this build can do embedding-based
// recognition at all (the "recognize" build tag). The heuristic match works
// regardless.
func faceRecognitionAvailable() bool { return facerec.Supported }

// recognizer returns the face-embedding recognizer, building it on first use.
// It returns (nil, nil) when recognition is simply unavailable — an
// unsupported build, or not enabled in Settings — so callers fall back to the
// perceptual-hash heuristic. A non-nil error means it is enabled but could not
// be loaded (model download failed, runtime missing), which is worth showing.
func (s *Server) recognizer(ctx context.Context) (facerec.Recognizer, error) {
	if !facerec.Supported {
		return nil, nil
	}
	s.faceRecMu.Lock()
	defer s.faceRecMu.Unlock()
	if s.faceRecTried {
		return s.faceRecInst, s.faceRecErr
	}
	if s.Store.GetSetting(ctx, "face_recognition", "") != "on" {
		return nil, nil // not enabled; stay on the heuristic without complaint
	}
	s.faceRecTried = true
	modelPath, err := s.ensureFaceModel(ctx)
	if err != nil {
		s.faceRecErr = err
		return nil, err
	}
	lib := firstNonEmpty(os.Getenv("SEEKR_ORT_LIB"), s.Store.GetSetting(ctx, "ort_lib_path", ""))
	s.faceRecInst, s.faceRecErr = facerec.New(facerec.Config{LibraryPath: lib, ModelPath: modelPath})
	if s.faceRecErr != nil {
		s.faceRecErr = fmt.Errorf("face recognition could not start: %w", s.faceRecErr)
	}
	return s.faceRecInst, s.faceRecErr
}

// ensureFaceModel returns the path to the embedding model, downloading it once
// into the config directory if it is not already present.
func (s *Server) ensureFaceModel(ctx context.Context) (string, error) {
	path := s.Store.GetSetting(ctx, "face_model_path", "")
	if path == "" {
		dir, err := config.Dir()
		if err != nil {
			return "", err
		}
		mdir := filepath.Join(dir, "models")
		if err := os.MkdirAll(mdir, 0o755); err != nil {
			return "", err
		}
		path = filepath.Join(mdir, "w600k_mbf.onnx")
	}
	if fi, err := os.Stat(path); err == nil && fi.Size() > 0 {
		return path, nil
	}
	url := firstNonEmpty(s.Store.GetSetting(ctx, "face_model_url", ""), defaultFaceModelURL)
	resp, err := s.HTTP.GetLarge(ctx, url, 512<<20)
	if err != nil {
		return "", fmt.Errorf("downloading the face model: %w", err)
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("downloading the face model: HTTP %d", resp.StatusCode)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, resp.Body, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// faceCosThreshold returns the cosine threshold for a recognition match, from
// the face_match_threshold setting or the default.
func (s *Server) faceCosThreshold(ctx context.Context) float64 {
	if v := s.Store.GetSetting(ctx, "face_match_threshold", ""); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 1 {
			return f
		}
	}
	return faceCosineThreshold
}

// verifyAgainstConfirmed compares the faces of a newly found picture against a
// person's confirmed reference photos, to judge whether it really shows them.
// It returns the strongest match (recognition preferred over heuristic), or
// nil when nothing is close enough.
func (s *Server) verifyAgainstConfirmed(ctx context.Context, personID string, faces []facex.Face, excludeID string) *FaceVerify {
	if len(faces) == 0 {
		return nil
	}
	rows, err := s.Store.AllMediaFaces(ctx)
	if err != nil {
		return nil
	}
	cosThreshold := s.faceCosThreshold(ctx)
	qEmb := make([][]float32, len(faces))
	for i, f := range faces {
		qEmb[i] = facerec.DecodeEmbedding(f.Embed)
	}
	bestCos, bestDist := -1.0, -1
	for _, row := range rows {
		if row.PersonID != personID || row.ID == excludeID || row.Review != "confirmed" || !row.Scanned {
			continue
		}
		var stored []facex.Face
		if json.Unmarshal([]byte(row.Faces), &stored) != nil {
			continue
		}
		for _, f := range stored {
			sEmb := facerec.DecodeEmbedding(f.Embed)
			for qi, qf := range faces {
				if sEmb != nil && qEmb[qi] != nil {
					if c := float64(facerec.Cosine(qEmb[qi], sEmb)); c >= cosThreshold && c > bestCos {
						bestCos = c
					}
					continue
				}
				if d := imagex.Distance(qf.Hash, f.Hash); d >= 0 && d <= faceMatchThreshold && (bestDist < 0 || d < bestDist) {
					bestDist = d
				}
			}
		}
	}
	switch {
	case bestCos >= 0:
		return &FaceVerify{Method: "recognition", Similarity: math.Round(bestCos*1e4) / 1e4}
	case bestDist >= 0:
		return &FaceVerify{Method: "heuristic", Distance: bestDist}
	}
	return nil
}

// detectFaces finds the faces in an image and, when the recognizer is
// available, attaches an embedding to each so the same person can be matched
// across different pictures.
func (s *Server) detectFaces(ctx context.Context, data []byte) []facex.Face {
	faces := facex.DetectBytes(data)
	if len(faces) == 0 {
		return faces
	}
	rec, _ := s.recognizer(ctx)
	if rec == nil {
		return faces
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return faces
	}
	for i := range faces {
		if emb, err := rec.Embed(img, faces[i].Rect()); err == nil {
			faces[i].Embed = facerec.EncodeEmbedding(emb)
		}
	}
	return faces
}
