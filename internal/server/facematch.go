package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/facex"
	"github.com/seekr-osint/seekr/internal/scan/imagex"
	"github.com/seekr-osint/seekr/internal/store"
)

// faceMatchThreshold is the largest Hamming distance (of 64) between two face
// descriptors still reported as a possible match. It is intentionally tight:
// this is a lead, not an identification.
const faceMatchThreshold = 12

// faceBackfillBudget caps how many not-yet-scanned images are analyzed for
// faces during a single match request, so the first run on a large case stays
// responsive. Remaining images are scanned on later runs.
const faceBackfillBudget = 400

// FaceMatch is a stored image whose face resembles a face in the query image.
// A match means the two pictures plausibly show the same person framed
// similarly; it is a lead to verify, not proof of identity.
type FaceMatch struct {
	MediaID    string `json:"media_id"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	Distance   int    `json:"distance"`   // best descriptor distance, 0..64
	QueryFace  int    `json:"query_face"` // index of the query face that matched
}

// faceMatchResult is the response of the in-case face match.
type faceMatchResult struct {
	QueryFaces int         `json:"query_faces"` // faces detected in the query image
	Matches    []FaceMatch `json:"matches"`
	Pending    int         `json:"pending"` // images not yet scanned for faces
}

// handleToolFaceMatch detects faces in an image (URL, stored media_id or an
// upload) and matches them against the people already in the case. It never
// searches the open web for a face: it only compares against media the actor
// can see. Uploaded images are analyzed in memory and not stored.
func (s *Server) handleToolFaceMatch(w http.ResponseWriter, r *http.Request) {
	data, exclude, ok := s.faceMatchInput(w, r)
	if !ok {
		return
	}
	if !allowedImageTypes[http.DetectContentType(data)] {
		writeError(w, http.StatusBadRequest, "only PNG, JPEG, GIF and WebP images are supported")
		return
	}
	queryFaces := facex.DetectBytes(data)
	writeJSON(w, http.StatusOK, s.faceMatches(r, queryFaces, exclude))
}

// faceMatchInput reads the image to search for from a multipart upload, a
// stored media id or an image URL. exclude is the media id to skip in results
// (so a stored picture does not match itself).
func (s *Server) faceMatchInput(w http.ResponseWriter, r *http.Request) (data []byte, exclude string, ok bool) {
	ctx := r.Context()
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxImage+1<<20)
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "file is required (max 20 MB)")
			return nil, "", false
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxImage+1))
		if err != nil || len(data) > maxImage {
			writeError(w, http.StatusBadRequest, "image too large (max 20 MB)")
			return nil, "", false
		}
		return data, "", true
	}
	var body struct {
		URL     string `json:"url"`
		MediaID string `json:"media_id"`
	}
	if !readJSON(w, r, &body) {
		return nil, "", false
	}
	if body.MediaID != "" {
		m, b, err := s.Store.GetMedia(ctx, body.MediaID)
		if err != nil || !actorFrom(ctx).Access.CanSeePerson(m.PersonID) {
			writeError(w, http.StatusNotFound, "not found")
			return nil, "", false
		}
		return b, body.MediaID, true
	}
	hc := s.HTTP
	if actorFrom(ctx).Via != "web" {
		hc = publicOnly(hc)
	}
	b, _, err := s.fetchImage(ctx, hc, strings.TrimSpace(body.URL))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return nil, "", false
	}
	return b, "", true
}

// faceMatches compares the query faces against the faces of every image the
// actor can see, scanning images lazily (within a budget) the first time they
// are checked. It returns the best match per stored image.
func (s *Server) faceMatches(r *http.Request, queryFaces []facex.Face, exclude string) faceMatchResult {
	ctx := r.Context()
	out := faceMatchResult{QueryFaces: len(queryFaces), Matches: []FaceMatch{}}
	if len(queryFaces) == 0 {
		return out
	}
	rows, err := s.Store.AllMediaFaces(ctx)
	if err != nil {
		return out
	}
	names := map[string]string{}
	budget := faceBackfillBudget
	for _, row := range rows {
		if row.ID == exclude || !s.canSeePerson(r, row.PersonID) {
			continue
		}
		faces, haveFaces := s.storedFaces(ctx, row, &budget)
		if !haveFaces {
			out.Pending++
			continue
		}
		best := -1
		bestQF := 0
		for _, f := range faces {
			for qi, qf := range queryFaces {
				d := imagex.Distance(qf.Hash, f.Hash)
				if d < 0 || d > faceMatchThreshold {
					continue
				}
				if best < 0 || d < best {
					best, bestQF = d, qi
				}
			}
		}
		if best < 0 {
			continue
		}
		if _, seen := names[row.PersonID]; !seen {
			p, _ := s.Store.GetPerson(ctx, row.PersonID)
			names[row.PersonID] = p.Name
		}
		out.Matches = append(out.Matches, FaceMatch{
			MediaID: row.ID, PersonID: row.PersonID, PersonName: names[row.PersonID],
			Distance: best, QueryFace: bestQF,
		})
	}
	sort.Slice(out.Matches, func(i, j int) bool { return out.Matches[i].Distance < out.Matches[j].Distance })
	return out
}

// storedFaces returns the face descriptors of a media row. When the row has
// not been scanned yet it analyzes the image once and stores the result,
// spending from budget; if the budget is exhausted it reports haveFaces false
// so the caller can count it as pending.
func (s *Server) storedFaces(ctx context.Context, row store.MediaFaceRow, budget *int) (faces []facex.Face, haveFaces bool) {
	if row.Scanned {
		// An unparsable value is treated as scanned with no usable faces.
		_ = json.Unmarshal([]byte(row.Faces), &faces)
		return faces, true
	}
	if *budget <= 0 {
		return nil, false
	}
	*budget--
	_, data, err := s.Store.GetMedia(ctx, row.ID)
	if err != nil {
		return nil, false
	}
	js := faceDescriptors(data)
	s.Store.SetMediaFaces(ctx, row.ID, js)
	_ = json.Unmarshal([]byte(js), &faces)
	return faces, true
}
