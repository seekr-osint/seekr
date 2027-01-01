package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/guide"
	"github.com/seekr-osint/seekr/internal/report"
	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/phone"
	"github.com/seekr-osint/seekr/internal/store"
)

// --- people -----------------------------------------------------------------

func (s *Server) handleListPeople(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	people, err := s.Store.ListPeople(r.Context(), store.PeopleFilter{Query: q.Get("q"), Tag: q.Get("tag"), Kind: q.Get("kind")})
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, visiblePeople(r, people))
}

func validatePerson(p *store.Person) string {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return "name is required"
	}
	if p.Kind != "" && p.Kind != store.KindTarget && p.Kind != store.KindSockPuppet {
		return "kind must be target or sockpuppet"
	}
	return ""
}

func (s *Server) handleCreatePerson(w http.ResponseWriter, r *http.Request) {
	var p store.Person
	if !readJSON(w, r, &p) {
		return
	}
	if msg := validatePerson(&p); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	p.ID, p.AvatarID, p.CreatedAt = "", "", ""
	if err := s.Store.CreatePerson(r.Context(), &p); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

// handlePersonTimeline returns the dated history of a person, newest first.
func (s *Server) handlePersonTimeline(w http.ResponseWriter, r *http.Request) {
	ev, err := s.Store.PersonTimeline(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if ev == nil {
		ev = []store.TimelineEvent{}
	}
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) handleGetPerson(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetPersonDetail(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	rels := d.Relations[:0]
	for _, rel := range d.Relations {
		other := rel.OtherID
		if !rel.Outgoing {
			other = rel.PersonID
		}
		if s.canSeePerson(r, other) {
			rels = append(rels, rel)
		}
	}
	d.Relations = rels
	pending, _ := s.Store.ListProfileSuggestions(r.Context(), d.ID, store.SuggestionPending)
	notes, _ := s.Store.ListNoteSuggestions(r.Context(), d.ID, store.SuggestionPending)
	people, _ := s.personSuggestions(r, d.ID, store.SuggestionPending)
	type caseRef struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	cases := []caseRef{}
	if cs, err := s.visibleCases(r.Context(), actorFrom(r.Context()), d.ID); err == nil {
		for _, c := range cs {
			cases = append(cases, caseRef{c.ID, c.Name})
		}
	}
	writeJSON(w, http.StatusOK, struct {
		store.PersonDetail
		ProfileSuggestions []store.ProfileSuggestion `json:"profile_suggestions"`
		NoteSuggestions    []store.NoteSuggestion    `json:"note_suggestions"`
		PersonSuggestions  []store.PersonSuggestion  `json:"person_suggestions"`
		Cases              []caseRef                 `json:"cases"`
	}{d, pending, notes, people, cases})
}

func (s *Server) handleUpdatePerson(w http.ResponseWriter, r *http.Request) {
	// Without "notes" in the body the notes stay as they are, so editing the
	// profile does not undo notes an AI client added in the meantime.
	var body struct {
		store.Person
		Notes *string `json:"notes"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	p := body.Person
	p.ID = urlParam(r, "id")
	if body.Notes != nil {
		p.Notes = *body.Notes
	} else {
		cur, err := s.Store.GetPerson(r.Context(), p.ID)
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		p.Notes = cur.Notes
	}
	if msg := validatePerson(&p); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if p.AvatarID != "" {
		m, _, err := s.Store.GetMedia(r.Context(), p.AvatarID)
		if err != nil || m.PersonID != p.ID {
			writeError(w, http.StatusBadRequest, "avatar must be an image of this person")
			return
		}
	}
	if err := s.Store.UpdatePerson(r.Context(), &p); err != nil {
		s.writeStoreError(w, err)
		return
	}
	updated, _ := s.Store.GetPerson(r.Context(), p.ID)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeletePerson(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeletePerson(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.removeDeletedVideos(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMarkdown(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetPersonDetail(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	if r.URL.Query().Get("download") != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.md"`, safeFilename(d.Name)))
	}
	io.WriteString(w, report.Markdown(d))
	if gs, err := s.Store.ListProfileSuggestions(r.Context(), d.ID, store.SuggestionPending); err == nil && len(gs) > 0 {
		var b strings.Builder
		b.WriteString("\n## Suggested profile fields (not reviewed yet)\n\n")
		for _, g := range gs {
			fmt.Fprintf(&b, "- %s: %s (%d%%, from %s): %s\n", strings.ReplaceAll(g.Field, "_", " "), mdLine(g.Value), g.Confidence, mdLine(g.Source), mdLine(g.Reason))
		}
		io.WriteString(w, b.String())
	}
	if gs, err := s.Store.ListNoteSuggestions(r.Context(), d.ID, store.SuggestionPending); err == nil && len(gs) > 0 {
		io.WriteString(w, "\n## Suggested notes (not reviewed yet)\n\n")
		for _, g := range gs {
			io.WriteString(w, g.Line()+"\n")
		}
	}
	if gs, err := s.personSuggestions(r, d.ID, store.SuggestionPending); err == nil && len(gs) > 0 {
		io.WriteString(w, "\n## Suggested people (not reviewed yet)\n\n")
		for _, g := range gs {
			fmt.Fprintf(w, "- %s: %s (%d%%, from %s): %s\n", mdLine(g.Name), mdLine(connection(g)), g.Confidence, mdLine(g.Source), mdLine(g.Reason))
		}
	}
	// Captured pages, with their IDs so an AI client can open them with
	// read_capture.
	if ev, err := s.personEvidence(r.Context(), d.ID); err == nil && len(ev) > 0 {
		var b strings.Builder
		b.WriteString("\n## Evidence\n\n")
		for _, e := range ev {
			fmt.Fprintf(&b, "- %s <%s>, captured %s by %s (evidence_id `%s`", mdLine(firstNonEmpty(e.Title, e.URL)), e.URL, e.CapturedAt, mdLine(e.CapturedBy), e.ID)
			if e.CaseID != "" {
				fmt.Fprintf(&b, ", case `%s`", e.CaseID)
			}
			b.WriteString(")\n")
		}
		io.WriteString(w, b.String())
	}
	// Uploaded files, with their IDs for list_files and read_file.
	if files, err := s.Store.ListFiles(r.Context(), d.ID, ""); err == nil && len(files) > 0 {
		var b strings.Builder
		b.WriteString("\n## Files\n\n")
		for _, f := range files {
			fmt.Fprintf(&b, "- %s (%s, %d bytes", mdLine(f.Name), f.Kind, f.Size)
			if f.Caption != "" {
				fmt.Fprintf(&b, ", %s", mdLine(f.Caption))
			}
			fmt.Fprintf(&b, ", file_id `%s`)\n", f.ID)
		}
		io.WriteString(w, b.String())
	}
}

// mdLine keeps text on one line of a Markdown list.
func mdLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func safeFilename(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "person"
	}
	return b.String()
}

// handleGuide lists the Guide's lookup sites, optionally for one country
// and kind of input.
func (s *Server) handleGuide(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, guide.Sites(q.Get("country"), q.Get("category")))
}

func (s *Server) handleTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.Store.VisibleTags(r.Context(), actorFrom(r.Context()).Access)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

// --- items ------------------------------------------------------------------

func (s *Server) normalizeItem(ctx context.Context, it *store.Item) string {
	it.Kind = strings.TrimSpace(strings.ToLower(it.Kind))
	it.Value = strings.TrimSpace(it.Value)
	if !store.ValidItemKind(it.Kind) {
		return "unknown item kind"
	}
	if it.Data == nil {
		it.Data = store.JSONMap{}
	}
	normalizeCareer(it)
	if it.Value == "" {
		return "value is required"
	}
	if it.Confidence < 0 || it.Confidence > 100 {
		return "confidence must be between 0 and 100"
	}
	if it.Data == nil {
		it.Data = store.JSONMap{}
	}
	switch it.Kind {
	case "email", "domain":
		it.Value = strings.ToLower(it.Value)
	case "phone":
		// Phone info is offline and instant, so it is attached right away.
		res := phone.Lookup(it.Value, s.Store.GetSetting(ctx, "phone_region", ""))
		if res.Valid {
			it.Value = res.International
		}
		it.Data["lookup"] = res
		it.Data["looked_up_at"] = time.Now().UTC().Format(time.RFC3339)
	}
	return ""
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	var it store.Item
	if !readJSON(w, r, &it) {
		return
	}
	it.ID = ""
	it.PersonID = urlParam(r, "id")
	if msg := s.normalizeItem(r.Context(), &it); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.CreateItem(r.Context(), &it); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, it)
}

func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.GetItem(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var it store.Item
	if !readJSON(w, r, &it) {
		return
	}
	it.ID, it.PersonID = existing.ID, existing.PersonID
	if it.Data == nil {
		it.Data = existing.Data
	}
	// Drop stale lookups when the value changes.
	if !strings.EqualFold(strings.TrimSpace(it.Value), existing.Value) || it.Kind != existing.Kind {
		delete(it.Data, "lookup")
		delete(it.Data, "looked_up_at")
	}
	if msg := s.normalizeItem(r.Context(), &it); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if err := s.Store.UpdateItem(r.Context(), &it); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteItem(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleItemLookup runs the lookup matching the item kind and stores the
// result on the item.
func (s *Server) handleItemLookup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	it, err := s.Store.GetItem(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var result any
	cs := s.clientsFor(ctx, it.PersonID)
	switch it.Kind {
	case "email":
		result = s.enrichEmail(ctx, cs.emailLookup(s, ctx).Run(ctx, it.Value))
	case "phone":
		result = phone.Lookup(it.Value, s.Store.GetSetting(ctx, "phone_region", ""))
	case "ip":
		result = s.enrichIP(ctx, cs.Net.LookupIP(ctx, it.Value))
	case "domain", "website":
		result = cs.Net.LookupDomain(ctx, it.Value, false)
	case "crypto":
		wl, err := walletLookup(ctx, cs.HTTP, it.Value)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		result = wl
	default:
		writeError(w, http.StatusBadRequest, "no lookup available for "+it.Kind+" items")
		return
	}
	if it.Data == nil {
		it.Data = store.JSONMap{}
	}
	it.Data["lookup"] = result
	it.Data["looked_up_at"] = time.Now().UTC().Format(time.RFC3339)
	if err := s.Store.UpdateItem(ctx, &it); err != nil {
		s.writeStoreError(w, err)
		return
	}
	// Re-read so data round-trips through JSON exactly like other responses.
	it, _ = s.Store.GetItem(ctx, it.ID)
	writeJSON(w, http.StatusOK, it)
}

// --- accounts ---------------------------------------------------------------

func resultToAccount(personID string, res accounts.Result) store.Account {
	data := store.JSONMap{}
	for k, v := range res.Fields {
		data[k] = v
	}
	return store.Account{
		PersonID: personID, Service: res.Service, Username: res.Username, URL: res.URL,
		DisplayName: res.DisplayName, Bio: res.Bio, AvatarURL: res.AvatarURL, Data: data,
	}
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var a store.Account
	if !readJSON(w, r, &a) {
		return
	}
	a.ID = ""
	a.PersonID = urlParam(r, "id")
	a.Service, a.Username = strings.TrimSpace(a.Service), strings.TrimSpace(a.Username)
	if a.Service == "" || a.Username == "" {
		writeError(w, http.StatusBadRequest, "service and username are required")
		return
	}
	if a.Status == "" {
		a.Status = store.AccountConfirmed
	}
	if !store.ValidAccountStatus(a.Status) {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	if a.URL == "" {
		if svc := s.services().Get(a.Service); svc != nil {
			a.URL = svc.ProfileURL(a.Username)
			a.Service = svc.Name
		}
	}
	if _, err := s.Store.GetPerson(r.Context(), a.PersonID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.Store.UpsertAccount(r.Context(), &a); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

// handleScanPerson scans a username and stores every found account on the
// person as "found" (pending review). Accounts already reviewed keep their
// status, so rejected accounts stay rejected on rescans.
func (s *Server) handleScanPerson(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	personID := urlParam(r, "id")
	var body struct {
		Username string   `json:"username"`
		Services []string `json:"services"`
		Sources  []string `json:"sources"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	body.Username = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(body.Username), "@"))
	if body.Username == "" {
		writeError(w, http.StatusBadRequest, "username is required")
		return
	}
	if _, err := s.Store.GetPerson(ctx, personID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	svcs := s.selectServicesFrom(body.Services, body.Sources)
	results := s.scannerFor(ctx, personID).Scan(ctx, body.Username, svcs)
	var found []store.Account
	for _, res := range results {
		if res.Status != accounts.StatusFound {
			continue
		}
		a := resultToAccount(personID, res)
		if err := s.Store.UpsertAccount(ctx, &a); err != nil {
			s.writeStoreError(w, err)
			return
		}
		found = append(found, a)
	}
	s.keepAvatars(ctx, found)
	// Remember the username as an identifier.
	items, _ := s.Store.ListItems(ctx, personID)
	known := false
	for _, it := range items {
		if it.Kind == "username" && strings.EqualFold(it.Value, body.Username) {
			known = true
			break
		}
	}
	if !known {
		s.Store.CreateItem(ctx, &store.Item{PersonID: personID, Kind: "username", Value: body.Username, Source: "account scan", Data: store.JSONMap{}})
	}
	accs, err := s.Store.ListAccounts(ctx, personID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results, "accounts": accs})
}

func (s *Server) selectServices(names []string) []*accounts.Service {
	return s.selectServicesFrom(names, nil)
}

// selectServicesFrom picks services by name, or all services of the given
// sources ("builtin" for built-in and custom ones, or a site list id).
// With neither, every service is used.
func (s *Server) selectServicesFrom(names, sources []string) []*accounts.Service {
	reg := s.services()
	if len(names) == 0 && len(sources) == 0 {
		return reg.Services()
	}
	if len(names) == 0 {
		want := map[string]bool{}
		for _, src := range sources {
			src = strings.TrimSpace(src)
			if src == "builtin" {
				src = ""
			}
			want[src] = true
		}
		var out []*accounts.Service
		for _, svc := range reg.Services() {
			if want[svc.Source] {
				out = append(out, svc)
			}
		}
		return out
	}
	var out []*accounts.Service
	for _, n := range names {
		if svc := reg.Get(n); svc != nil {
			out = append(out, svc)
		}
	}
	return out
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	existing, err := s.Store.GetAccount(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	a := existing
	if !readJSON(w, r, &a) {
		return
	}
	a.ID, a.PersonID = existing.ID, existing.PersonID
	if !store.ValidAccountStatus(a.Status) {
		writeError(w, http.StatusBadRequest, "invalid status")
		return
	}
	if strings.TrimSpace(a.Service) == "" || strings.TrimSpace(a.Username) == "" {
		writeError(w, http.StatusBadRequest, "service and username are required")
		return
	}
	if a.Data == nil {
		a.Data = store.JSONMap{}
	}
	if err := s.Store.UpdateAccount(r.Context(), &a); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteAccount(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.removeDeletedVideos(r.Context())
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRefreshAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, err := s.Store.GetAccount(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	svc := s.services().Get(a.Service)
	if svc == nil {
		writeError(w, http.StatusBadRequest, "no scanner for service "+a.Service+"; add it to your custom services to enable refreshes")
		return
	}
	res := s.scannerFor(ctx, a.PersonID).Check(ctx, svc, a.Username)
	switch res.Status {
	case accounts.StatusFound:
		updated := resultToAccount(a.PersonID, res)
		updated.Status = a.Status
		if err := s.Store.UpsertAccount(ctx, &updated); err != nil {
			s.writeStoreError(w, err)
			return
		}
		s.keepAvatar(ctx, updated)
		writeJSON(w, http.StatusOK, map[string]any{"status": res.Status, "account": updated})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": res.Status, "error": res.Error, "account": a})
	}
}

func (s *Server) handleAccountHistory(w http.ResponseWriter, r *http.Request) {
	h, err := s.Store.AccountHistory(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, h)
}

var allowedImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

const maxImage = 20 << 20

func (s *Server) handleSaveAccountAvatar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a, err := s.Store.GetAccount(ctx, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if a.AvatarURL == "" {
		writeError(w, http.StatusBadRequest, "account has no profile picture")
		return
	}
	data, mime, err := s.fetchImage(ctx, s.clientsFor(ctx, a.PersonID).HTTP, a.AvatarURL)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	caption := fmt.Sprintf("Profile picture on %s (%s)", a.Service, a.Username)
	res, err := s.saveImage(ctx, a.PersonID, data, mime, imageSighting{ImageURL: a.AvatarURL, PageURL: a.URL, Caption: caption}, caption, a.URL)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.setAvatarIfMissing(ctx, a.PersonID, res.ID)
	writeJSON(w, savedStatus(res), res)
}

func (s *Server) setAvatarIfMissing(ctx context.Context, personID, mediaID string) {
	p, err := s.Store.GetPerson(ctx, personID)
	if err == nil && p.AvatarID == "" {
		p.AvatarID = mediaID
		s.Store.UpdatePerson(ctx, &p)
	}
}

// --- relations --------------------------------------------------------------

func (s *Server) handleCreateRelation(w http.ResponseWriter, r *http.Request) {
	var rel store.Relation
	if !readJSON(w, r, &rel) {
		return
	}
	rel.ID = ""
	rel.PersonID = urlParam(r, "id")
	rel.Type = strings.TrimSpace(rel.Type)
	if rel.Type == "" || rel.OtherID == "" {
		writeError(w, http.StatusBadRequest, "type and other_id are required")
		return
	}
	if !s.canSeePerson(r, rel.OtherID) {
		writeError(w, http.StatusBadRequest, "referenced record does not exist")
		return
	}
	if err := s.Store.CreateRelation(r.Context(), &rel); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rel)
}

func (s *Server) handleUpdateRelation(w http.ResponseWriter, r *http.Request) {
	rel, err := s.Store.GetRelation(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var body struct {
		Type string `json:"type"`
		Note string `json:"note"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Type) == "" {
		writeError(w, http.StatusBadRequest, "type is required")
		return
	}
	rel.Type, rel.Note = strings.TrimSpace(body.Type), body.Note
	if err := s.Store.UpdateRelation(r.Context(), &rel); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rel)
}

func (s *Server) handleDeleteRelation(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteRelation(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- organizations ----------------------------------------------------------

func (s *Server) handleListOrgs(w http.ResponseWriter, r *http.Request) {
	orgs, err := s.Store.ListOrganizations(r.Context(), r.URL.Query().Get("q"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if err := s.countVisibleMembers(r, orgs); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orgs)
}

func (s *Server) handleCreateOrg(w http.ResponseWriter, r *http.Request) {
	var o store.Organization
	if !readJSON(w, r, &o) {
		return
	}
	o.ID, o.Name = "", strings.TrimSpace(o.Name)
	if o.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := s.Store.CreateOrganization(r.Context(), &o); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, o)
}

func (s *Server) handleGetOrg(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	o, err := s.Store.GetOrganization(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	members, err := s.Store.ListMembershipsByOrg(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	members = filter(members, func(m store.MembershipView) bool { return s.canSeePerson(r, m.PersonID) })
	orgs := []store.Organization{o}
	if err := s.countVisibleMembers(r, orgs); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"organization": orgs[0], "members": members})
}

// countVisibleMembers sets the member counts to the people the actor may see.
func (s *Server) countVisibleMembers(r *http.Request, orgs []store.Organization) error {
	acc := actorFrom(r.Context()).Access
	if acc == nil || len(acc.HiddenPeople) == 0 {
		return nil
	}
	ms, err := s.Store.AllMemberships(r.Context())
	if err != nil {
		return err
	}
	people := map[string]map[string]bool{}
	for _, m := range ms {
		if !acc.CanSeePerson(m.PersonID) {
			continue
		}
		if people[m.OrgID] == nil {
			people[m.OrgID] = map[string]bool{}
		}
		people[m.OrgID][m.PersonID] = true
	}
	for i := range orgs {
		orgs[i].MemberCount = len(people[orgs[i].ID])
	}
	return nil
}

func (s *Server) handleUpdateOrg(w http.ResponseWriter, r *http.Request) {
	var o store.Organization
	if !readJSON(w, r, &o) {
		return
	}
	o.ID, o.Name = urlParam(r, "id"), strings.TrimSpace(o.Name)
	if o.Name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if err := s.Store.UpdateOrganization(r.Context(), &o); err != nil {
		s.writeStoreError(w, err)
		return
	}
	updated, err := s.Store.GetOrganization(r.Context(), o.ID)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	orgs := []store.Organization{updated}
	if err := s.countVisibleMembers(r, orgs); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orgs[0])
}

func (s *Server) handleDeleteOrg(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	members, err := s.Store.ListMembershipsByOrg(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	// Deleting the organization deletes its memberships, also those of
	// people this user may not see.
	for _, m := range members {
		if !s.canSeePerson(r, m.PersonID) {
			writeError(w, http.StatusForbidden, "this organization is linked to records you cannot access; ask an admin to delete it")
			return
		}
	}
	if err := s.Store.DeleteOrganization(r.Context(), id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateMembership(w http.ResponseWriter, r *http.Request) {
	var m store.Membership
	if !readJSON(w, r, &m) {
		return
	}
	m.ID = ""
	if m.OrgID == "" || m.PersonID == "" {
		writeError(w, http.StatusBadRequest, "org_id and person_id are required")
		return
	}
	if !s.canSeePerson(r, m.PersonID) {
		writeError(w, http.StatusBadRequest, "referenced record does not exist")
		return
	}
	if err := s.Store.CreateMembership(r.Context(), &m); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleUpdateMembership(w http.ResponseWriter, r *http.Request) {
	var m store.Membership
	if !readJSON(w, r, &m) {
		return
	}
	m.ID = urlParam(r, "id")
	if err := s.Store.UpdateMembership(r.Context(), &m); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteMembership(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteMembership(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- media ------------------------------------------------------------------

func (s *Server) handleUploadMedia(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	personID := urlParam(r, "id")
	if _, err := s.Store.GetPerson(ctx, personID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	var data []byte
	var mime, caption, source string
	var seen imageSighting
	setAvatar := r.URL.Query().Get("avatar") == "1"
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
		mime = http.DetectContentType(data)
		caption, source = r.FormValue("caption"), r.FormValue("source")
		if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
			seen = imageSighting{PageURL: source, Caption: caption}
		}
	} else {
		var body struct {
			URL     string `json:"url"`
			Caption string `json:"caption"`
			// PageURL is the page the image was found on.
			PageURL string `json:"page_url"`
			// By names who saved it (such as ai:<client>).
			By string `json:"by"`
		}
		if !readJSON(w, r, &body) {
			return
		}
		var err error
		body.URL = strings.TrimSpace(body.URL)
		data, mime, err = s.fetchImage(ctx, s.clientsFor(ctx, personID).HTTP, body.URL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		caption, source = body.Caption, body.URL
		seen = imageSighting{ImageURL: body.URL, PageURL: strings.TrimSpace(body.PageURL), Caption: body.Caption, By: body.By}
	}
	if !allowedImageTypes[mime] {
		writeError(w, http.StatusBadRequest, "only PNG, JPEG, GIF and WebP images are supported")
		return
	}
	res, err := s.saveImage(ctx, personID, data, mime, seen, caption, source)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if setAvatar {
		p, _ := s.Store.GetPerson(ctx, personID)
		p.AvatarID = res.ID
		s.Store.UpdatePerson(ctx, &p)
	} else {
		s.setAvatarIfMissing(ctx, personID, res.ID)
	}
	writeJSON(w, savedStatus(res), res)
}

func (s *Server) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	m, data, err := s.Store.GetMedia(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	if !allowedImageTypes[m.Mime] {
		m.Mime = "application/octet-stream"
	}
	w.Header().Set("Content-Type", m.Mime)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("ETag", `"`+m.SHA256+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s *Server) handleUpdateMedia(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Caption string `json:"caption"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.Store.UpdateMediaCaption(r.Context(), urlParam(r, "id"), body.Caption); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleConfirmMedia marks a pending (discovered) image as confirmed, so it
// becomes a trusted face reference for the person.
func (s *Server) handleConfirmMedia(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.SetMediaReview(r.Context(), urlParam(r, "id"), "confirmed"); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteMedia(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteMedia(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- export / import --------------------------------------------------------

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	d, err := s.visibleDump(r)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="seekr-export-%s.json"`, time.Now().Format("2006-01-02")))
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 512<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.Store.ImportAs(r.Context(), raw, actorFrom(r.Context()).Access)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
