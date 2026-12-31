package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/imagex"
	"github.com/seekr-osint/seekr/internal/store"
)

// dupDistance is the largest perceptual-hash distance at which two images
// of a person count as the same picture: the same profile picture resized
// or re-compressed by another site is usually 0–4 apart, different photos
// are well above 10.
const dupDistance = 5

// imageSighting records where a picture was found. A picture found on
// several sites is stored once and lists every sighting in meta.seen_at.
type imageSighting struct {
	ImageURL string `json:"image_url,omitempty"`
	PageURL  string `json:"page_url,omitempty"`
	Caption  string `json:"caption,omitempty"`
	By       string `json:"by,omitempty"`
	At       string `json:"at"`
}

// savedImage is the result of saveImage.
type savedImage struct {
	store.MediaInfo
	// Duplicate is set when the person already had this picture; the
	// sighting was added to it instead of storing a copy.
	Duplicate bool `json:"duplicate,omitempty"`
	// Replaced is set when the new copy was larger and replaced the stored one.
	Replaced bool `json:"replaced,omitempty"`
	// Distance is the perceptual-hash distance to the existing picture.
	Distance int `json:"distance,omitempty"`
	// FaceMatch, for a discovered (pending) image, is how strongly its face
	// matches the person's confirmed reference photos. nil when there is no
	// recognizer, no face, or no close match. (The saved image's review status
	// is the embedded MediaInfo.Review.)
	FaceMatch *FaceVerify `json:"face_match,omitempty"`
}

// saveImage stores an image for a person unless the person already has the
// same picture (identical bytes or a near-identical perceptual hash). For a
// duplicate it records the new sighting and keeps the larger version.
func (s *Server) saveImage(ctx context.Context, personID string, data []byte, mime string, seen imageSighting, caption, source string) (savedImage, error) {
	if seen.At == "" {
		seen.At = time.Now().UTC().Format(time.RFC3339)
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	hash := imagex.DHash(data)
	existing, err := s.Store.ListMedia(ctx, personID)
	if err != nil {
		return savedImage{}, err
	}
	var dup *store.MediaInfo
	best := dupDistance + 1
	for i := range existing {
		e := &existing[i]
		if e.SHA256 == sha {
			dup, best = e, 0
			break
		}
		if hash == "" || e.PHash == "" {
			continue
		}
		if d := imagex.Distance(hash, e.PHash); d >= 0 && d < best {
			dup, best = e, d
		}
	}
	if dup != nil {
		res := savedImage{Duplicate: true, Distance: best}
		if dup.SHA256 != sha {
			newMeta := imagex.Analyze(data)
			if px := newMeta.Width * newMeta.Height; float64(px) > 1.2*metaPixels(dup.Meta) {
				if err := s.Store.ReplaceMediaData(ctx, dup.ID, mime, data); err != nil {
					return savedImage{}, err
				}
				s.analyzeMedia(ctx, dup.ID, data)
				res.Replaced = true
			}
		}
		if caption != "" && dup.Caption == "" {
			s.Store.UpdateMediaCaption(ctx, dup.ID, caption)
		}
		s.addSighting(ctx, dup.ID, seen)
		m, _, err := s.Store.GetMedia(ctx, dup.ID)
		res.MediaInfo = m
		return res, err
	}
	// Pictures found by automated discovery (AI clients, imports, scans) enter
	// as pending suggestions, so only pictures a person confirms become trusted
	// face references. Uploads made through the web interface are confirmed.
	review := "confirmed"
	if actorFrom(ctx).Via != "web" {
		review = "pending"
	}
	m := store.MediaInfo{PersonID: personID, Mime: mime, Caption: caption, Source: firstNonEmpty(seen.PageURL, seen.ImageURL, source), Review: review}
	if err := s.Store.CreateMedia(ctx, &m, data); err != nil {
		return savedImage{}, err
	}
	s.analyzeMedia(ctx, m.ID, data)
	s.addSighting(ctx, m.ID, seen)
	var res savedImage
	// For a discovered picture, check whether its face matches the person's
	// confirmed photos, and keep the result so the reviewer sees it.
	if review == "pending" {
		if v := s.verifyAgainstConfirmed(ctx, personID, s.detectFaces(ctx, data), m.ID); v != nil {
			res.FaceMatch = v
			if cur, _, err := s.Store.GetMedia(ctx, m.ID); err == nil {
				meta := cur.Meta
				if meta == nil {
					meta = store.JSONMap{}
				}
				meta["face_match"] = v
				s.Store.SetMediaMeta(ctx, m.ID, meta)
			}
		}
	}
	m, _, err = s.Store.GetMedia(ctx, m.ID)
	res.MediaInfo = m
	return res, err
}

func metaPixels(m store.JSONMap) float64 {
	num := func(v any) float64 {
		switch x := v.(type) {
		case float64:
			return x
		case int:
			return float64(x)
		}
		return 0
	}
	return num(m["width"]) * num(m["height"])
}

// addSighting appends seen to an image's meta.seen_at, once per page/image URL.
func (s *Server) addSighting(ctx context.Context, id string, seen imageSighting) {
	if seen.ImageURL == "" && seen.PageURL == "" {
		return
	}
	m, _, err := s.Store.GetMedia(ctx, id)
	if err != nil {
		return
	}
	meta := m.Meta
	if meta == nil {
		meta = store.JSONMap{}
	}
	list, _ := meta["seen_at"].([]any)
	for _, x := range list {
		if o, ok := x.(map[string]any); ok {
			if (seen.PageURL != "" && o["page_url"] == seen.PageURL) || (seen.PageURL == "" && o["image_url"] == seen.ImageURL) {
				return
			}
		}
	}
	entry := map[string]any{"at": seen.At}
	for k, v := range map[string]string{"image_url": seen.ImageURL, "page_url": seen.PageURL, "caption": seen.Caption, "by": seen.By} {
		if v != "" {
			entry[k] = v
		}
	}
	meta["seen_at"] = append(list, entry)
	s.Store.SetMediaMeta(ctx, id, meta)
}

// fetchImage downloads an image URL with hc. Requests by scripts and AI
// clients may not reach the local network.
func (s *Server) fetchImage(ctx context.Context, hc *httpx.Client, u string) ([]byte, string, error) {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "https" && pu.Scheme != "http") || pu.Host == "" {
		return nil, "", fmt.Errorf("only http(s) URLs are supported")
	}
	if actorFrom(ctx).Via != "web" {
		if err := publicHost(ctx, pu.Hostname()); err != nil {
			return nil, "", err
		}
		hc = publicOnly(hc)
	}
	resp, err := hc.GetLarge(ctx, u, maxImage)
	if err != nil {
		if strings.Contains(err.Error(), "larger than") {
			return nil, "", fmt.Errorf("image too large (max 20 MB)")
		}
		return nil, "", err
	}
	if resp.StatusCode != 200 {
		return nil, "", fmt.Errorf("image URL returned HTTP %d", resp.StatusCode)
	}
	mime := http.DetectContentType(resp.Body)
	if !allowedImageTypes[mime] {
		return nil, "", fmt.Errorf("not a supported image (%s); PNG, JPEG, GIF and WebP are supported", mime)
	}
	return resp.Body, mime, nil
}

// savedStatus is 201 for a new image and 200 for a duplicate.
func savedStatus(r savedImage) int {
	if r.Duplicate {
		return http.StatusOK
	}
	return http.StatusCreated
}
