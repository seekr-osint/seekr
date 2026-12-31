package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// VisionAPI is the Google Cloud Vision endpoint; replaceable in tests.
var VisionAPI = "https://vision.googleapis.com/v1/images:annotate"

// titleTagRe matches the <b> marks in page titles.
var titleTagRe = regexp.MustCompile(`</?b>`)

type imageMatchPage struct {
	URL    string   `json:"url"`
	Title  string   `json:"title,omitempty"`
	Images []string `json:"images,omitempty"`
}

type imageMatches struct {
	// Pages contain a copy of the picture. Full and Partial are copies of
	// the whole picture and of parts of it (cropped or edited).
	Pages   []imageMatchPage `json:"pages"`
	Full    []string         `json:"full_matches"`
	Partial []string         `json:"partial_matches"`
}

// handleToolReverseImage searches the web for copies of a picture: an image
// URL, a picture in seekr (media_id) or an upload. It finds the same picture
// elsewhere; to match a face against people in a case, see handleToolFaceMatch.
func (s *Server) handleToolReverseImage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key := strings.TrimSpace(s.Store.GetSetting(ctx, "vision_search_key", ""))
	if key == "" {
		writeError(w, http.StatusServiceUnavailable, "reverse image search needs a Google Cloud Vision key (Settings → Integrations)")
		return
	}
	var data []byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxImage+1<<20)
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "file is required (max 20 MB)")
			return
		}
		defer f.Close()
		if data, err = io.ReadAll(f); err != nil {
			writeError(w, http.StatusBadRequest, "the file could not be read")
			return
		}
	} else {
		var body struct {
			URL     string `json:"url"`
			MediaID string `json:"media_id"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		if body.MediaID != "" {
			m, b, err := s.Store.GetMedia(ctx, body.MediaID)
			if err != nil || !actorFrom(ctx).Access.CanSeePerson(m.PersonID) {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			data = b
		} else {
			hc := s.HTTP
			if actorFrom(ctx).Via != "web" {
				hc = publicOnly(hc)
			}
			b, _, err := s.fetchImage(ctx, hc, strings.TrimSpace(body.URL))
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			data = b
		}
	}
	if !allowedImageTypes[http.DetectContentType(data)] {
		writeError(w, http.StatusBadRequest, "only PNG, JPEG, GIF and WebP images are supported")
		return
	}
	if err := s.searchQuota(ctx, "Google Vision"); err != nil {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	out, err := s.findImageCopies(ctx, key, data)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) findImageCopies(ctx context.Context, key string, data []byte) (*imageMatches, error) {
	body, _ := json.Marshal(map[string]any{"requests": []any{map[string]any{
		"image":    map[string]any{"content": base64.StdEncoding.EncodeToString(data)},
		"features": []any{map[string]any{"type": "WEB_DETECTION", "maxResults": 50}},
	}}})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, VisionAPI, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", key)
	resp, err := s.HTTP.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Google Vision is unreachable")
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	type apiErr struct {
		Message string `json:"message"`
	}
	type img struct {
		URL string `json:"url"`
	}
	var v struct {
		Error     *apiErr `json:"error"`
		Responses []struct {
			Error *apiErr `json:"error"`
			// Google also returns guesses about what or who is shown
			// (webEntities, bestGuessLabels) and look-alike pictures. They
			// are not copies of the picture, so they are not read.
			Web struct {
				Full    []img `json:"fullMatchingImages"`
				Partial []img `json:"partialMatchingImages"`
				Pages   []struct {
					URL     string `json:"url"`
					Title   string `json:"pageTitle"`
					Full    []img  `json:"fullMatchingImages"`
					Partial []img  `json:"partialMatchingImages"`
				} `json:"pagesWithMatchingImages"`
			} `json:"webDetection"`
		} `json:"responses"`
	}
	jerr := json.Unmarshal(b, &v)
	if v.Error == nil && len(v.Responses) > 0 {
		v.Error = v.Responses[0].Error
	}
	if v.Error != nil {
		return nil, fmt.Errorf("Google Vision: %s", v.Error.Message)
	}
	if resp.StatusCode != http.StatusOK || jerr != nil || len(v.Responses) == 0 {
		return nil, fmt.Errorf("Google Vision returned HTTP %d", resp.StatusCode)
	}
	urls := func(in ...img) []string {
		out := []string{}
		for _, i := range in {
			out = append(out, i.URL)
		}
		return out
	}
	web := v.Responses[0].Web
	out := &imageMatches{Pages: []imageMatchPage{}, Full: urls(web.Full...), Partial: urls(web.Partial...)}
	for _, p := range web.Pages {
		out.Pages = append(out.Pages, imageMatchPage{URL: p.URL, Title: html.UnescapeString(titleTagRe.ReplaceAllString(p.Title, "")), Images: urls(append(p.Full, p.Partial...)...)})
	}
	return out, nil
}
