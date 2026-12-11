package server

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/docmeta"
	"github.com/seekr-osint/seekr/internal/scan/geo"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/imagex"
	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

const maxDocument = 50 << 20

// handleToolDocument reads metadata from an uploaded document or a
// document URL: PDF, Office, OpenDocument, and images (EXIF).
func (s *Server) handleToolDocument(w http.ResponseWriter, r *http.Request) {
	var data []byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxDocument+1<<20)
		f, _, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "file is required (max 50 MB)")
			return
		}
		defer f.Close()
		if data, err = io.ReadAll(io.LimitReader(f, maxDocument+1)); err != nil || len(data) > maxDocument {
			writeError(w, http.StatusBadRequest, "file too large (max 50 MB)")
			return
		}
	} else {
		var body struct {
			URL string `json:"url"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		u := strings.TrimSpace(body.URL)
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			writeError(w, http.StatusBadRequest, "only http(s) URLs are supported")
			return
		}
		resp, err := s.HTTP.GetLarge(r.Context(), u, maxDocument)
		if err != nil {
			writeError(w, http.StatusBadGateway, "download failed: "+err.Error())
			return
		}
		if resp.StatusCode != 200 {
			writeError(w, http.StatusBadGateway, "the URL returned HTTP "+strconv.Itoa(resp.StatusCode))
			return
		}
		data = resp.Body
	}
	out := map[string]any{"size": len(data), "mime": http.DetectContentType(data)}
	m := docmeta.Analyze(data)
	if m.Format == "" && allowedImageTypes[http.DetectContentType(data)] {
		im := imagex.Analyze(data)
		m.Format = "image"
		out["image"] = im
		for k, v := range im.EXIF {
			m.Fields = append(m.Fields, docmeta.Field{Key: k, Label: k, Value: v})
			switch k {
			case "artist", "copyright", "owner":
				m.People = append(m.People, v)
			case "software":
				m.Software = append(m.Software, v)
			}
		}
	}
	out["meta"] = m
	writeJSON(w, http.StatusOK, out)
}

// handleToolCode searches public code and paste dumps for a term.
func (s *Server) handleToolCode(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 4 {
		writeError(w, http.StatusBadRequest, "search for at least 4 characters, e.g. an email address or username")
		return
	}
	writeJSON(w, http.StatusOK, tools.CodeSearch(r.Context(), s.HTTP, q, s.githubToken(r.Context())))
}

// KnownAccount links a social connection to a person in seekr.
type KnownAccount struct {
	Handle     string `json:"handle"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
	AccountID  string `json:"account_id"`
	Relation   string `json:"relation"` // follower, following or mutual
}

var networkPatterns = map[string][]string{
	"mastodon": {"mastodon", "fediverse"},
	"bluesky":  {"bluesky", "bsky.app"},
	"github":   {"github"},
}

// handleToolSocial returns followers and following of an account and marks
// the ones that belong to people in seekr.
func (s *Server) handleToolSocial(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	network := urlParam(r, "network")
	personID := r.URL.Query().Get("person_id")
	g, err := tools.FetchSocialGraph(ctx, s.clientsFor(ctx, personID).HTTP, network, r.URL.Query().Get("handle"), s.githubToken(ctx))
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	known := []KnownAccount{}
	accs, _ := s.Store.AccountsOnService(ctx, networkPatterns[network]...)
	byHandle := map[string]store.Account{}
	for _, a := range accs {
		if !s.canSeePerson(r, a.PersonID) {
			continue
		}
		for _, h := range handleKeys(network, a.Username, a.URL) {
			byHandle[h] = a
		}
	}
	names := map[string]string{}
	add := func(list []tools.SocialAccount, rel string, seen map[string]bool) {
		for _, c := range list {
			key := strings.ToLower(c.Handle)
			a, ok := byHandle[key]
			if !ok || seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := names[a.PersonID]; !ok {
				if p, err := s.Store.GetPerson(ctx, a.PersonID); err == nil {
					names[a.PersonID] = p.Name
				}
			}
			known = append(known, KnownAccount{Handle: c.Handle, PersonID: a.PersonID, PersonName: names[a.PersonID], AccountID: a.ID, Relation: rel})
		}
	}
	seen := map[string]bool{}
	add(g.Mutuals, "mutual", seen)
	add(g.Followers, "follower", seen)
	add(g.Following, "following", seen)
	writeJSON(w, http.StatusOK, map[string]any{"graph": g, "known": known})
}

var instanceRe = regexp.MustCompile(`^https?://([^/]+)/@([^/?#]+)`)

// handleKeys are the lowercase handles under which an account is matched.
func handleKeys(network, username, profileURL string) []string {
	u := strings.ToLower(strings.TrimPrefix(username, "@"))
	keys := []string{u}
	switch network {
	case "mastodon":
		if m := instanceRe.FindStringSubmatch(strings.ToLower(profileURL)); m != nil && !strings.Contains(u, "@") {
			keys = append(keys, m[2]+"@"+m[1])
		}
	case "bluesky":
		if !strings.Contains(u, ".") {
			keys = append(keys, u+".bsky.social")
		}
	}
	return keys
}

// handleToolSun returns the sun's course for a place and day and the
// times that fit a measured shadow.
func (s *Server) handleToolSun(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	lat, err1 := strconv.ParseFloat(q.Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(q.Get("lon"), 64)
	if err1 != nil || err2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		writeError(w, http.StatusBadRequest, "lat and lon are required")
		return
	}
	loc := time.UTC
	if tz := q.Get("tz"); tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			writeError(w, http.StatusBadRequest, "unknown time zone "+tz)
			return
		}
		loc = l
	}
	date := time.Now().In(loc)
	if d := q.Get("date"); d != "" {
		t, err := time.ParseInLocation("2006-01-02", d, loc)
		if err != nil {
			writeError(w, http.StatusBadRequest, "date must be YYYY-MM-DD")
			return
		}
		date = t
	}
	step := 10 * time.Minute
	if v, err := strconv.Atoi(q.Get("step")); err == nil && v >= 1 && v <= 60 {
		step = time.Duration(v) * time.Minute
	}
	var sh geo.Shadow
	if v, err := strconv.ParseFloat(q.Get("shadow_azimuth"), 64); err == nil {
		sh.Azimuth, sh.HasAz = v, true
	}
	if v, err := strconv.ParseFloat(q.Get("shadow_ratio"), 64); err == nil && v > 0 {
		sh.Ratio, sh.HasRat = v, true
	}
	day := geo.SunDay(date, loc, lat, lon, step, sh)
	out := map[string]any{"day": day, "time_zone": loc.String()}
	if t := q.Get("time"); t != "" {
		if tt, err := time.ParseInLocation("2006-01-02 15:04", date.Format("2006-01-02")+" "+t, loc); err == nil {
			p := geo.Sun(tt, lat, lon)
			p.Time = tt.Format(time.RFC3339)
			out["at"] = p
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// PhotoPoint is a geotagged image on the map.
type PhotoPoint struct {
	MediaID    string  `json:"media_id"`
	PersonID   string  `json:"person_id"`
	PersonName string  `json:"person_name"`
	Caption    string  `json:"caption"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	Taken      string  `json:"taken,omitempty"`
}

// PlacePoint is a location identifier with coordinates.
type PlacePoint struct {
	ItemID     string  `json:"item_id"`
	PersonID   string  `json:"person_id"`
	PersonName string  `json:"person_name"`
	Label      string  `json:"label"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
}

var coordRe = regexp.MustCompile(`^\s*(-?\d{1,2}(?:\.\d+)?)\s*[, ]\s*(-?\d{1,3}(?:\.\d+)?)\s*$`)

// mapExtras returns geotagged photos and location identifiers written as
// coordinates.
func (s *Server) mapExtras(ctx context.Context, r *http.Request, names map[string]string) ([]PhotoPoint, []PlacePoint) {
	photos := []PhotoPoint{}
	media, _ := s.Store.GeotaggedMedia(ctx)
	for _, m := range media {
		if !s.canSeePerson(r, m.PersonID) {
			continue
		}
		g, _ := m.Meta["gps"].(map[string]any)
		lat, ok1 := g["latitude"].(float64)
		lon, ok2 := g["longitude"].(float64)
		if !ok1 || !ok2 {
			continue
		}
		taken := ""
		if ex, ok := m.Meta["exif"].(map[string]any); ok {
			taken, _ = ex["taken"].(string)
		}
		photos = append(photos, PhotoPoint{MediaID: m.ID, PersonID: m.PersonID, PersonName: names[m.PersonID], Caption: m.Caption, Latitude: lat, Longitude: lon, Taken: taken})
	}
	places := []PlacePoint{}
	items, _ := s.Store.ListItemsByKind(ctx, "location")
	for _, it := range items {
		if !s.canSeePerson(r, it.PersonID) {
			continue
		}
		m := coordRe.FindStringSubmatch(it.Value)
		if m == nil {
			continue
		}
		lat, _ := strconv.ParseFloat(m[1], 64)
		lon, _ := strconv.ParseFloat(m[2], 64)
		if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			continue
		}
		label := it.Label
		if label == "" {
			label = it.Value
		}
		places = append(places, PlacePoint{ItemID: it.ID, PersonID: it.PersonID, PersonName: names[it.PersonID], Label: label, Latitude: lat, Longitude: lon})
	}
	return photos, places
}

// PageLookupResolver resolves host names for the page reader's address
// check; replaceable in tests.
var PageLookupResolver = net.DefaultResolver

// AllowPrivatePages lets the page reader fetch local and private addresses
// (tests only).
var AllowPrivatePages = false

// publicHost refuses hosts that resolve to loopback, private, link-local
// or otherwise internal addresses. The page reader is driven by AI
// clients that read untrusted pages, which must not be able to make seekr
// fetch the user's router, NAS or cloud metadata endpoints.
func publicHost(ctx context.Context, host string) error {
	if AllowPrivatePages {
		return nil
	}
	h := strings.ToLower(strings.TrimSuffix(host, "."))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".lan") {
		return fmt.Errorf("%s is a local address", host)
	}
	var ips []net.IP
	if ip := net.ParseIP(strings.Trim(h, "[]")); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := PageLookupResolver.LookupIPAddr(ctx, h)
		if err != nil {
			return fmt.Errorf("%s could not be resolved", host)
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	for _, ip := range ips {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() ||
			ip.Equal(net.IPv4bcast) || (ip.To4() != nil && ip.To4()[0] == 100 && ip.To4()[1]&0xc0 == 64) { // 100.64.0.0/10 (CGNAT, Tailscale)
			return fmt.Errorf("%s points to a local or private address", host)
		}
	}
	return nil
}

// handleToolPage returns the readable text, metadata and links of a public
// web page.
func (s *Server) handleToolPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		writeError(w, http.StatusBadRequest, "url must be an http(s) URL")
		return
	}
	if err := publicHost(ctx, u.Hostname()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	maxChars := 20000
	if v, err := strconv.Atoi(r.URL.Query().Get("max_chars")); err == nil {
		maxChars = min(max(v, 1000), 60000)
	}
	mode := r.URL.Query().Get("render")
	if mode != "browser" && mode != "http" {
		mode = "auto"
	}
	fresh := r.URL.Query().Get("fresh") == "true" || r.URL.Query().Get("fresh") == "1"
	p, err := s.readPage(ctx, u.String(), r.URL.Query().Get("person_id"), maxChars, mode, fresh)
	if err != nil {
		if sb, ok := err.(*sessionBlocked); ok {
			writeError(w, http.StatusTooManyRequests, sb.msg)
			return
		}
		writeError(w, http.StatusBadGateway, httpx.Explain(err))
		return
	}
	// Redirects are checked before they are followed; this is a second line.
	if fu, err := url.Parse(p.FinalURL); err != nil || publicHost(ctx, fu.Hostname()) != nil {
		writeError(w, http.StatusBadRequest, "the page redirected to a local or private address")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// publicOnly returns a copy of hc that refuses redirects to local or
// private addresses before following them.
func publicOnly(hc *httpx.Client) *httpx.Client {
	c := *hc
	h := *hc.HTTP
	next := h.CheckRedirect
	h.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := publicHost(req.Context(), req.URL.Hostname()); err != nil {
			return fmt.Errorf("redirect to %s refused: %w", req.URL.Hostname(), err)
		}
		if next != nil {
			return next(req, via)
		}
		return nil
	}
	c.HTTP = &h
	return &c
}
