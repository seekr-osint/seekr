package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seekr-osint/seekr/internal/config"
	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/netintel"
	"github.com/seekr-osint/seekr/internal/store"
)

// --- graph (#611) -----------------------------------------------------------

// GraphNode is a node of the relationship graph.
type GraphNode struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // person, sockpuppet, organization, identifier
	Label    string `json:"label"`
	Ref      string `json:"ref,omitempty"` // person/org id
	AvatarID string `json:"avatar_id,omitempty"`
	Kind     string `json:"kind,omitempty"` // identifier kind
}

// GraphEdge connects two nodes.
type GraphEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Type  string `json:"type"` // relation, membership, identifier, transaction
	Label string `json:"label"`
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	allItems := r.URL.Query().Get("items") == "all"
	people, err := s.Store.ListPeople(ctx, store.PeopleFilter{})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	people = visiblePeople(r, people)
	visible := func(id string) bool { return s.canSeePerson(r, id) }
	nodes := []GraphNode{}
	edges := []GraphEdge{}
	for _, p := range people {
		t := "person"
		if p.Kind == store.KindSockPuppet {
			t = "sockpuppet"
		}
		nodes = append(nodes, GraphNode{ID: "p:" + p.ID, Type: t, Label: p.Name, Ref: p.ID, AvatarID: p.AvatarID})
	}
	orgs, err := s.Store.ListOrganizations(ctx, "")
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, o := range orgs {
		nodes = append(nodes, GraphNode{ID: "o:" + o.ID, Type: "organization", Label: o.Name, Ref: o.ID})
	}
	rels, err := s.Store.AllRelations(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, rel := range rels {
		if !visible(rel.PersonID) || !visible(rel.OtherID) {
			continue
		}
		edges = append(edges, GraphEdge{From: "p:" + rel.PersonID, To: "p:" + rel.OtherID, Type: "relation", Label: rel.Type})
	}
	ms, err := s.Store.AllMemberships(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	for _, m := range ms {
		if !visible(m.PersonID) {
			continue
		}
		edges = append(edges, GraphEdge{From: "p:" + m.PersonID, To: "o:" + m.OrgID, Type: "membership", Label: m.Role})
	}
	txLinks, err := s.Store.TransactionLinks(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	txCount := map[[2]string]int{}
	var txPairs [][2]string
	for _, l := range txLinks {
		if !visible(l.PersonA) || !visible(l.PersonB) {
			continue
		}
		k := [2]string{l.PersonA, l.PersonB}
		if _, ok := txCount[k]; !ok {
			txPairs = append(txPairs, k)
		}
		txCount[k] += l.Txs
	}
	for _, k := range txPairs {
		label := "1 transaction"
		if n := txCount[k]; n != 1 {
			label = strconv.Itoa(n) + " transactions"
		}
		edges = append(edges, GraphEdge{From: "p:" + k[0], To: "p:" + k[1], Type: "transaction", Label: label})
	}
	addIdentifier := func(kind, value string, personIDs []string) {
		id := "i:" + kind + ":" + strings.ToLower(value)
		nodes = append(nodes, GraphNode{ID: id, Type: "identifier", Label: value, Kind: kind})
		for _, pid := range personIDs {
			edges = append(edges, GraphEdge{From: "p:" + pid, To: id, Type: "identifier", Label: kind})
		}
	}
	if allItems {
		type key struct{ kind, value string }
		owners := map[key][]string{}
		var order []key
		for _, p := range people {
			items, err := s.Store.ListItems(ctx, p.ID)
			if err != nil {
				s.writeStoreError(w, err)
				return
			}
			for _, it := range items {
				k := key{it.Kind, strings.ToLower(it.Value)}
				if _, ok := owners[k]; !ok {
					order = append(order, k)
				}
				owners[k] = append(owners[k], p.ID)
			}
		}
		for _, k := range order {
			addIdentifier(k.kind, k.value, owners[k])
		}
	} else {
		shared, err := s.Store.SharedItems(ctx)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		for _, si := range shared {
			var ids []string
			for _, id := range si.PersonIDs {
				if visible(id) {
					ids = append(ids, id)
				}
			}
			if len(ids) > 1 {
				addIdentifier(si.Kind, si.Value, ids)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"nodes": nodes, "edges": edges})
}

// --- map (#412) -------------------------------------------------------------

// MapPoint is a geolocated IP address of a person.
type MapPoint struct {
	ItemID     string  `json:"item_id"`
	PersonID   string  `json:"person_id"`
	PersonName string  `json:"person_name"`
	IP         string  `json:"ip"`
	Latitude   float64 `json:"latitude"`
	Longitude  float64 `json:"longitude"`
	City       string  `json:"city"`
	Country    string  `json:"country"`
	Org        string  `json:"org"`
}

func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	items, err := s.Store.ListItemsByKind(ctx, "ip")
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	names := map[string]string{}
	people, _ := s.Store.ListPeople(ctx, store.PeopleFilter{})
	for _, p := range people {
		names[p.ID] = p.Name
	}
	points := []MapPoint{}
	pending := []map[string]string{}
	for _, it := range items {
		if !s.canSeePerson(r, it.PersonID) {
			continue
		}
		var lookup netintel.IPResult
		if raw, ok := it.Data["lookup"]; ok {
			b, _ := json.Marshal(raw)
			json.Unmarshal(b, &lookup)
		}
		if lookup.Geo == nil || (lookup.Geo.Latitude == 0 && lookup.Geo.Longitude == 0) {
			if !lookup.Private {
				pending = append(pending, map[string]string{"item_id": it.ID, "ip": it.Value, "person_id": it.PersonID, "person_name": names[it.PersonID]})
			}
			continue
		}
		g := lookup.Geo
		org := g.Org
		if org == "" {
			org = g.ISP
		}
		points = append(points, MapPoint{
			ItemID: it.ID, PersonID: it.PersonID, PersonName: names[it.PersonID], IP: it.Value,
			Latitude: g.Latitude, Longitude: g.Longitude, City: g.City, Country: g.Country, Org: org,
		})
	}
	photos, places := s.mapExtras(ctx, r, names)
	writeJSON(w, http.StatusOK, map[string]any{"points": points, "pending": pending, "photos": photos, "places": places})
}

// --- settings ---------------------------------------------------------------

// settingKeys lists the settings stored in the database. Secret settings
// are never returned; the API reports only whether they are set.
var settingKeys = map[string]bool{
	"github_token": true, "phone_region": true, "graph_physics": true, "avatar_history": true,
	// notifications
	"webhook_url": true, "smtp_host": true, "smtp_port": true, "smtp_user": true,
	"smtp_password": true, "smtp_from": true, "smtp_to": true,
	// optional integrations
	"hibp_key": true, "hunter_key": true, "shodan_key": true, "censys_id": true,
	"censys_secret": true, "intelx_key": true, "intelx_host": true, "opencorporates_token": true,
	// built-in AI agent (OpenAI-compatible chat completions API)
	"ai_base_url": true, "ai_api_key": true, "ai_model": true, "ai_max_steps": true,
	"ai_run_token_limit": true, "ai_token_limit": true, "ai_token_period": true,
	// video analysis
	"video_storage_limit": true, // MB for all downloaded channel videos; 0 = no limit
	"ai_vision_model":     true, "ai_transcribe_model": true, "ai_transcribe_url": true, "ai_transcribe_key": true,
	// reverse image search
	"vision_search_key": true, "vision_search_limit": true, "vision_search_period": true,
	// in-case face recognition (opt-in "recognize" build)
	"face_recognition": true, "face_model_url": true, "ort_lib_path": true, "face_match_threshold": true,
	// web search engines
	"searxng_url": true, "brave_search_key": true, "google_search_key": true, "google_search_cx": true,
	"brave_search_limit": true, "brave_search_period": true, "google_search_limit": true, "google_search_period": true,
	// bearer token of a Prometheus scraper for /metrics
	"metrics_token": true,
	// automation limits
	"mcp_lookups_per_minute": true, "transform_max_depth": true, "transform_max_lookups": true,
	// site lists
	"sitelist_sherlock": true, "sitelist_maigret": true, "sitelist_whatsmyname": true,
	"sitelist_nsfw": true, "sitelist_protected": true, "sitelist_maigret_top": true,
}

var secretSettings = map[string]bool{
	"github_token": true, "smtp_password": true, "hibp_key": true, "hunter_key": true,
	"shodan_key": true, "censys_secret": true, "intelx_key": true, "opencorporates_token": true,
	"webhook_url": true, "brave_search_key": true, "ai_api_key": true, "google_search_key": true,
	"ai_transcribe_key": true, "vision_search_key": true, "metrics_token": true,
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	all, err := s.Store.AllSettings(r.Context())
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := map[string]any{"graph_physics": all["graph_physics"] != "false", "avatar_history": all["avatar_history"] != "false"}
	for k := range settingKeys {
		if k == "graph_physics" || k == "avatar_history" {
			continue
		}
		if secretSettings[k] {
			out[k+"_set"] = all[k] != ""
		} else {
			out[k] = all[k]
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// settingInt reads a numeric setting with a default.
func (s *Server) settingInt(ctx context.Context, key string, def int) int {
	v := strings.TrimSpace(s.Store.GetSetting(ctx, key, ""))
	if n, err := strconv.Atoi(v); err == nil && n > 0 {
		return n
	}
	return def
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if !readJSON(w, r, &body) {
		return
	}
	reload := false
	for k, v := range body {
		if strings.HasPrefix(k, "sitelist_") {
			reload = true
		}
		if !settingKeys[k] {
			writeError(w, http.StatusBadRequest, "unknown setting "+k)
			return
		}
		var sv string
		switch x := v.(type) {
		case string:
			sv = strings.TrimSpace(x)
		case bool:
			if x {
				sv = "true"
			} else {
				sv = "false"
			}
		default:
			writeError(w, http.StatusBadRequest, "invalid value for "+k)
			return
		}
		if err := validateLimitSetting(k, sv); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := s.Store.SetSetting(r.Context(), k, sv); err != nil {
			s.writeStoreError(w, err)
			return
		}
	}
	if reload {
		s.loadCustomServices()
	}
	s.handleGetSettings(w, r)
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	p, _ := config.Path()
	cfg, err := config.Load()
	resp := map[string]any{"path": p, "config": cfg, "running": s.Config}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	cfg := config.Default()
	if !readJSON(w, r, &cfg) {
		return
	}
	if _, _, err := splitListen(cfg.Server.Listen); err != nil {
		writeError(w, http.StatusBadRequest, "listen must look like 127.0.0.1:8569")
		return
	}
	if err := cfg.Save(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"saved": true, "restart_required": true})
}

func splitListen(l string) (string, string, error) {
	i := strings.LastIndex(l, ":")
	if i < 0 || i == len(l)-1 {
		return "", "", errors.New("invalid listen address")
	}
	return l[:i], l[i+1:], nil
}

// --- services ---------------------------------------------------------------

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	type svc struct {
		Name     string `json:"name"`
		Category string `json:"category"`
		URL      string `json:"url"`
		Custom   bool   `json:"custom"`
		Source   string `json:"source,omitempty"`
		NSFW     bool   `json:"nsfw,omitempty"`
	}
	out := []svc{}
	for _, x := range s.services().Services() {
		out = append(out, svc{Name: x.Name, Category: x.Category, URL: x.URL, Custom: x.Custom, Source: x.Source, NSFW: x.NSFW})
	}
	s.mu.RLock()
	cerr := s.customErr
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"services": out, "custom_file": s.ServicesFile, "custom_error": cerr})
}

func (s *Server) handleGetCustomServices(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(s.ServicesFile)
	if errors.Is(err, os.ErrNotExist) {
		b = []byte("[]\n")
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"content": string(b), "path": s.ServicesFile})
}

func (s *Server) handlePutCustomServices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Content) == "" {
		body.Content = "[]"
	}
	if _, err := accounts.Parse([]byte(body.Content), true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.ServicesFile == "" {
		writeError(w, http.StatusInternalServerError, "no config directory available")
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.ServicesFile), 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(s.ServicesFile, []byte(body.Content), 0o644); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.loadCustomServices()
	s.handleListServices(w, r)
}

// --- update check -----------------------------------------------------------

var updateCache struct {
	sync.Mutex
	at   time.Time
	data map[string]any
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	updateCache.Lock()
	defer updateCache.Unlock()
	if updateCache.data != nil && time.Since(updateCache.at) < time.Hour {
		writeJSON(w, http.StatusOK, updateCache.data)
		return
	}
	var rel struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	_, err := s.HTTP.GetJSON(r.Context(), "https://api.github.com/repos/seekr-osint/seekr/releases/latest", nil, &rel)
	if err != nil {
		writeError(w, http.StatusBadGateway, "could not check for updates: "+err.Error())
		return
	}
	latest := strings.TrimPrefix(rel.TagName, "v")
	cur := strings.TrimPrefix(s.Version, "v")
	updateCache.data = map[string]any{
		"current": s.Version, "latest": latest, "url": rel.HTMLURL,
		"update_available": cur != "dev" && latest != "" && newerVersion(latest, cur),
	}
	updateCache.at = time.Now()
	writeJSON(w, http.StatusOK, updateCache.data)
}

// newerVersion reports whether a > b for dotted numeric versions.
func newerVersion(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x = atoiPrefix(pa[i])
		}
		if i < len(pb) {
			y = atoiPrefix(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

func atoiPrefix(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
