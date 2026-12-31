package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/email"
	"github.com/seekr-osint/seekr/internal/scan/facex"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/imagex"
	"github.com/seekr-osint/seekr/internal/scan/netintel"
	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

// EmailResult is an email lookup plus optional keyed integrations.
type EmailResult struct {
	email.Result
	HIBP   []tools.HIBPBreach        `json:"hibp,omitempty"`
	Hunter *tools.HunterVerification `json:"hunter,omitempty"`
}

// enrichEmail adds Have I Been Pwned and Hunter results when keys are set.
func (s *Server) enrichEmail(ctx context.Context, res email.Result) EmailResult {
	out := EmailResult{Result: res}
	if !res.Valid {
		return out
	}
	if out.Errors == nil {
		out.Errors = map[string]string{}
	}
	if key := s.Store.GetSetting(ctx, "hibp_key", ""); key != "" {
		b, err := tools.HIBP(ctx, s.HTTP, key, res.Email)
		if err != nil {
			out.Errors["hibp"] = err.Error()
		}
		out.HIBP = b
	}
	if key := s.Store.GetSetting(ctx, "hunter_key", ""); key != "" {
		h, err := tools.Hunter(ctx, s.HTTP, key, res.Email)
		if err != nil {
			out.Errors["hunter"] = err.Error()
		}
		out.Hunter = h
	}
	return out
}

// IPResult is an IP lookup plus optional keyed integrations.
type IPResult struct {
	netintel.IPResult
	Shodan *tools.ShodanHost     `json:"shodan,omitempty"`
	Censys []tools.CensysService `json:"censys,omitempty"`
}

// enrichIP adds Shodan and Censys results when keys are set.
func (s *Server) enrichIP(ctx context.Context, res netintel.IPResult) IPResult {
	out := IPResult{IPResult: res}
	if !res.Valid || res.Private {
		return out
	}
	if out.Errors == nil {
		out.Errors = map[string]string{}
	}
	if key := s.Store.GetSetting(ctx, "shodan_key", ""); key != "" {
		h, err := tools.Shodan(ctx, s.HTTP, key, res.IP)
		if err != nil {
			out.Errors["shodan"] = err.Error()
		}
		out.Shodan = h
	}
	id, secret := s.Store.GetSetting(ctx, "censys_id", ""), s.Store.GetSetting(ctx, "censys_secret", "")
	if id != "" && secret != "" {
		svcs, err := tools.Censys(ctx, s.HTTP, id, secret, res.IP)
		if err != nil {
			out.Errors["censys"] = err.Error()
		}
		out.Censys = svcs
	}
	return out
}

func (s *Server) handleToolPermutations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	in := tools.PermutationInput{First: q.Get("first"), Last: q.Get("last"), Middle: q.Get("middle"),
		Nickname: q.Get("nickname"), Year: q.Get("year"), Domain: q.Get("domain")}
	if strings.TrimSpace(in.First+in.Last+in.Nickname) == "" {
		writeError(w, http.StatusBadRequest, "first, last or nickname is required")
		return
	}
	users, emails := tools.Permutations(in)
	if users == nil {
		users = []string{}
	}
	if emails == nil {
		emails = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"usernames": users, "emails": emails})
}

func (s *Server) handleToolCrypto(w http.ResponseWriter, r *http.Request) {
	res, err := tools.Crypto(r.Context(), s.HTTP, urlParam(r, "address"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// WalletLookup is the stored lookup of a crypto wallet identifier: its
// balance and the counterparties of its recent transactions.
type WalletLookup struct {
	Wallet     tools.CryptoResult `json:"wallet"`
	Flows      *tools.WalletFlows `json:"flows,omitempty"`
	FlowsError string             `json:"flows_error,omitempty"`
}

func walletLookup(ctx context.Context, hc *httpx.Client, addr string) (WalletLookup, error) {
	var out WalletLookup
	res, err := tools.Crypto(ctx, hc, addr)
	if err != nil {
		return out, err
	}
	out.Wallet = res
	if f, err := tools.FetchWalletFlows(ctx, hc, addr); err != nil {
		out.FlowsError = httpx.Explain(err)
	} else {
		out.Flows = f
	}
	return out, nil
}

// handleToolCryptoFlows lists the counterparties of a wallet.
func (s *Server) handleToolCryptoFlows(w http.ResponseWriter, r *http.Request) {
	f, err := tools.FetchWalletFlows(r.Context(), s.HTTP, urlParam(r, "address"))
	if err != nil {
		writeError(w, http.StatusBadGateway, httpx.Explain(err))
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// handleWalletOwners tells which of the given addresses are wallets of
// people in seekr (that the caller may see).
func (s *Server) handleWalletOwners(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Addresses []string `json:"addresses"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if len(body.Addresses) > 1000 {
		body.Addresses = body.Addresses[:1000]
	}
	owners, err := s.Store.WalletOwners(r.Context(), body.Addresses)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := []store.WalletOwner{}
	for _, o := range owners {
		if s.canSeePerson(r, o.PersonID) {
			out = append(out, o)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleToolCompany(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	res, errs := tools.CompanySearch(r.Context(), s.HTTP, q, s.Store.GetSetting(r.Context(), "opencorporates_token", ""))
	writeJSON(w, http.StatusOK, map[string]any{"companies": res, "errors": errs})
}

// handleToolLeaks searches breach and leak databases that need API keys.
func (s *Server) handleToolLeaks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	out := map[string]any{"query": q}
	errs := map[string]string{}
	configured := false
	if _, _, ok := email.Parse(q); ok {
		if key := s.Store.GetSetting(ctx, "hibp_key", ""); key != "" {
			configured = true
			b, err := tools.HIBP(ctx, s.HTTP, key, q)
			if err != nil {
				errs["hibp"] = err.Error()
			}
			out["hibp"] = b
		}
	}
	if key := s.Store.GetSetting(ctx, "intelx_key", ""); key != "" {
		configured = true
		recs, err := tools.IntelX(ctx, s.HTTP, s.Store.GetSetting(ctx, "intelx_host", ""), key, q)
		if err != nil {
			errs["intelx"] = err.Error()
		}
		out["intelx"] = recs
	}
	if !configured {
		writeError(w, http.StatusPreconditionFailed, "add a Have I Been Pwned or Intelligence X API key in Settings → Integrations")
		return
	}
	out["errors"] = errs
	writeJSON(w, http.StatusOK, out)
}

// SimilarImage is an image in the database that looks like another one.
type SimilarImage struct {
	MediaID    string `json:"media_id"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	Distance   int    `json:"distance"`
}

// similarImages lists stored images within a Hamming distance of hash.
func (s *Server) similarImages(r *http.Request, hash, exclude string) []SimilarImage {
	out := []SimilarImage{}
	if hash == "" {
		return out
	}
	all, err := s.Store.AllMediaHashes(r.Context())
	if err != nil {
		return out
	}
	names := map[string]string{}
	for _, h := range all {
		if h.ID == exclude || !s.canSeePerson(r, h.PersonID) {
			continue
		}
		d := imagex.Distance(hash, h.PHash)
		if d < 0 || d > 10 {
			continue
		}
		if _, ok := names[h.PersonID]; !ok {
			p, _ := s.Store.GetPerson(r.Context(), h.PersonID)
			names[h.PersonID] = p.Name
		}
		out = append(out, SimilarImage{MediaID: h.ID, PersonID: h.PersonID, PersonName: names[h.PersonID], Distance: d})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Distance < out[j].Distance })
	return out
}

// analyzeMedia stores the metadata and hash of an image.
func (s *Server) analyzeMedia(ctx context.Context, id string, data []byte) (imagex.Meta, string) {
	meta := imagex.Analyze(data)
	hash := imagex.DHash(data)
	m := store.JSONMap{}
	if meta.Width > 0 {
		m["width"], m["height"] = meta.Width, meta.Height
	}
	if len(meta.EXIF) > 0 {
		m["exif"] = meta.EXIF
	}
	if meta.GPS != nil {
		m["gps"] = meta.GPS
	}
	// Keep where the picture was found; that is not part of the analysis.
	if old, _, err := s.Store.GetMedia(ctx, id); err == nil && old.Meta["seen_at"] != nil {
		m["seen_at"] = old.Meta["seen_at"]
	}
	s.Store.SetMediaAnalysis(ctx, id, m, hash)
	s.Store.SetMediaFaces(ctx, id, s.faceDescriptors(ctx, data))
	return meta, hash
}

// faceDescriptors detects faces in an image (with embeddings when the
// recognizer is available) and returns them as a JSON array. A decodable
// image with no face yields "[]"; that marks it as scanned so it is not
// scanned again.
func (s *Server) faceDescriptors(ctx context.Context, data []byte) string {
	faces := s.detectFaces(ctx, data)
	if faces == nil {
		faces = []facex.Face{}
	}
	b, _ := json.Marshal(faces)
	return string(b)
}

func (s *Server) handleAnalyzeMedia(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	_, data, err := s.Store.GetMedia(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	meta, hash := s.analyzeMedia(r.Context(), id, data)
	writeJSON(w, http.StatusOK, map[string]any{"meta": meta, "phash": hash, "similar": s.similarImages(r, hash, id)})
}

func (s *Server) handleSimilarMedia(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	m, data, err := s.Store.GetMedia(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	hash := m.PHash
	if hash == "" {
		_, hash = s.analyzeMedia(r.Context(), id, data)
	}
	writeJSON(w, http.StatusOK, s.similarImages(r, hash, id))
}

// handleToolImage analyzes an uploaded image or image URL without storing
// it: EXIF/GPS metadata, similar images in the database and reverse image
// search links.
func (s *Server) handleToolImage(w http.ResponseWriter, r *http.Request) {
	var data []byte
	var src string
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxImage+1<<20)
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "file is required (max 20 MB)")
			return
		}
		defer f.Close()
		data, err = io.ReadAll(io.LimitReader(f, maxImage+1))
		if err != nil || len(data) > maxImage {
			writeError(w, http.StatusBadRequest, "image too large (max 20 MB)")
			return
		}
	} else {
		var body struct {
			URL string `json:"url"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		src = strings.TrimSpace(body.URL)
		var err error
		data, _, err = s.fetchImage(r.Context(), s.HTTP, src)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if !allowedImageTypes[http.DetectContentType(data)] {
		writeError(w, http.StatusBadRequest, "only PNG, JPEG, GIF and WebP images are supported")
		return
	}
	meta := imagex.Analyze(data)
	hash := imagex.DHash(data)
	out := map[string]any{"meta": meta, "phash": hash, "similar": s.similarImages(r, hash, "")}
	if src != "" {
		out["reverse_search"] = imagex.ReverseSearchLinks(src)
	} else {
		out["reverse_search"] = map[string]string{
			"Google Lens": "https://lens.google.com/", "Bing": "https://www.bing.com/visualsearch",
			"Yandex": "https://yandex.com/images/", "TinEye": "https://tineye.com/",
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// --- service health -------------------------------------------------------------------

func (s *Server) handleServiceHealth(w http.ResponseWriter, r *http.Request) {
	h, err := s.Store.ListServiceHealth(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}
