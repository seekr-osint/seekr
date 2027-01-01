package server

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/backup"
	"github.com/seekr-osint/seekr/internal/report"
	"github.com/seekr-osint/seekr/internal/store"
)

// visibleDump exports the records the actor may see.
func (s *Server) visibleDump(r *http.Request) (store.Dump, error) {
	d, err := s.Store.Export(r.Context())
	if err != nil {
		return d, err
	}
	acc := actorFrom(r.Context()).Access
	if acc == nil || len(acc.HiddenPeople) == 0 {
		return d, nil
	}
	ok := acc.CanSeePerson
	d.People = filter(d.People, func(p store.Person) bool { return ok(p.ID) })
	d.Items = filter(d.Items, func(x store.Item) bool { return ok(x.PersonID) })
	d.Accounts = filter(d.Accounts, func(x store.Account) bool { return ok(x.PersonID) })
	d.Relations = filter(d.Relations, func(x store.Relation) bool { return ok(x.PersonID) && ok(x.OtherID) })
	d.Memberships = filter(d.Memberships, func(x store.Membership) bool { return ok(x.PersonID) })
	d.Media = filter(d.Media, func(x store.MediaDump) bool { return ok(x.PersonID) })
	return d, s.countVisibleMembers(r, d.Organizations)
}

func filter[T any](in []T, keep func(T) bool) []T {
	out := in[:0:0]
	for _, x := range in {
		if keep(x) {
			out = append(out, x)
		}
	}
	return out
}

func attachment(w http.ResponseWriter, name, contentType string) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
}

// --- CSV ------------------------------------------------------------------------

// handleExportCSV exports one table as CSV: people, identifiers, accounts,
// relations, or "links", an edge list for graph tools like Maltego.
func (s *Server) handleExportCSV(w http.ResponseWriter, r *http.Request) {
	d, err := s.visibleDump(r)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	names := map[string]string{}
	for _, p := range d.People {
		names[p.ID] = p.Name
	}
	orgs := map[string]string{}
	for _, o := range d.Organizations {
		orgs[o.ID] = o.Name
	}
	typ := r.URL.Query().Get("type")
	var rows [][]string
	switch typ {
	case "", "people":
		typ = "people"
		rows = append(rows, []string{"id", "kind", "name", "aliases", "gender", "birthday", "nationality", "tags", "summary", "created_at", "updated_at"})
		for _, p := range d.People {
			rows = append(rows, []string{p.ID, p.Kind, p.Name, strings.Join(p.Aliases, "; "), p.Gender, p.Birthday, p.Nationality,
				strings.Join(p.Tags, "; "), p.Summary, p.CreatedAt, p.UpdatedAt})
		}
	case "identifiers":
		rows = append(rows, []string{"person_id", "person", "kind", "value", "label", "status", "source", "confidence", "start_date", "end_date"})
		for _, it := range d.Items {
			rows = append(rows, []string{it.PersonID, names[it.PersonID], it.Kind, it.Value, it.Label, it.Status, it.Source,
				fmt.Sprint(it.Confidence), it.StartDate, it.EndDate})
		}
	case "accounts":
		rows = append(rows, []string{"person_id", "person", "service", "username", "url", "status", "display_name", "bio", "checked_at"})
		for _, a := range d.Accounts {
			rows = append(rows, []string{a.PersonID, names[a.PersonID], a.Service, a.Username, a.URL, a.Status, a.DisplayName, a.Bio, a.CheckedAt})
		}
	case "relations":
		rows = append(rows, []string{"person_id", "person", "type", "other_id", "other", "note"})
		for _, rel := range d.Relations {
			rows = append(rows, []string{rel.PersonID, names[rel.PersonID], rel.Type, rel.OtherID, names[rel.OtherID], rel.Note})
		}
	case "links":
		// Maltego's CSV import maps "source" and "target" columns to
		// entities; the entity type columns use Maltego's standard names.
		rows = append(rows, []string{"source_type", "source", "link", "target_type", "target"})
		maltego := map[string]string{"email": "maltego.EmailAddress", "phone": "maltego.PhoneNumber", "username": "maltego.Alias",
			"ip": "maltego.IPv4Address", "domain": "maltego.Domain", "website": "maltego.Website", "address": "maltego.Location",
			"location": "maltego.Location", "crypto": "maltego.CryptocurrencyAddress"}
		for _, it := range d.Items {
			t := maltego[it.Kind]
			if t == "" {
				t = "maltego.Phrase"
			}
			rows = append(rows, []string{"maltego.Person", names[it.PersonID], it.Kind, t, it.Value})
		}
		for _, a := range d.Accounts {
			if a.Status != store.AccountRejected {
				rows = append(rows, []string{"maltego.Person", names[a.PersonID], a.Service, "maltego.Alias", a.Username + " (" + a.Service + ")"})
			}
		}
		for _, rel := range d.Relations {
			rows = append(rows, []string{"maltego.Person", names[rel.PersonID], rel.Type, "maltego.Person", names[rel.OtherID]})
		}
		for _, m := range d.Memberships {
			rows = append(rows, []string{"maltego.Person", names[m.PersonID], firstNonEmpty(m.Role, "member"), "maltego.Organization", orgs[m.OrgID]})
		}
	default:
		writeError(w, http.StatusBadRequest, "type must be people, identifiers, accounts, relations or links")
		return
	}
	attachment(w, fmt.Sprintf("seekr-%s-%s.csv", typ, time.Now().Format("2006-01-02")), "text/csv; charset=utf-8")
	cw := csv.NewWriter(w)
	for _, row := range rows {
		for i, c := range row {
			// Neutralize spreadsheet formulas.
			if c != "" && strings.ContainsRune("=+-@\t\r", rune(c[0])) {
				row[i] = "'" + c
			}
		}
		cw.Write(row)
	}
	cw.Flush()
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

// --- STIX 2.1 -----------------------------------------------------------------------

// stixID derives a stable STIX identifier (UUIDv5-style) from a seekr ID.
func stixID(typ, key string) string {
	h := sha1.Sum([]byte("seekr:" + typ + ":" + key))
	h[6] = (h[6] & 0x0f) | 0x50
	h[8] = (h[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s--%x-%x-%x-%x-%x", typ, h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func stixTime(ts string) string {
	if t, err := time.Parse(time.RFC3339, ts); err == nil {
		return t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// handleExportSTIX exports people, organizations and identifiers as a STIX
// 2.1 bundle: identities, observables and relationships.
func (s *Server) handleExportSTIX(w http.ResponseWriter, r *http.Request) {
	d, err := s.visibleDump(r)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var objects []map[string]any
	rel := func(src, typ, dst, desc, created string) {
		o := map[string]any{"type": "relationship", "spec_version": "2.1", "id": stixID("relationship", src+typ+dst),
			"created": stixTime(created), "modified": stixTime(created), "relationship_type": typ, "source_ref": src, "target_ref": dst}
		if desc != "" {
			o["description"] = desc
		}
		objects = append(objects, o)
	}
	for _, p := range d.People {
		o := map[string]any{"type": "identity", "spec_version": "2.1", "id": stixID("identity", p.ID),
			"created": stixTime(p.CreatedAt), "modified": stixTime(p.UpdatedAt), "name": p.Name, "identity_class": "individual"}
		if p.Summary != "" {
			o["description"] = p.Summary
		}
		if len(p.Aliases) > 0 || len(p.Tags) > 0 {
			o["x_seekr_aliases"], o["labels"] = []string(p.Aliases), []string(p.Tags)
		}
		if p.Kind == store.KindSockPuppet {
			o["x_seekr_sock_puppet"] = true
		}
		objects = append(objects, o)
	}
	for _, org := range d.Organizations {
		o := map[string]any{"type": "identity", "spec_version": "2.1", "id": stixID("identity", org.ID),
			"created": stixTime(org.CreatedAt), "modified": stixTime(org.UpdatedAt), "name": org.Name, "identity_class": "organization"}
		if org.Description != "" {
			o["description"] = org.Description
		}
		objects = append(objects, o)
	}
	observable := map[string]func(v string) map[string]any{
		"email":    func(v string) map[string]any { return map[string]any{"type": "email-addr", "value": v} },
		"domain":   func(v string) map[string]any { return map[string]any{"type": "domain-name", "value": v} },
		"website":  func(v string) map[string]any { return map[string]any{"type": "url", "value": v} },
		"username": func(v string) map[string]any { return map[string]any{"type": "user-account", "account_login": v} },
		"ip": func(v string) map[string]any {
			if strings.Contains(v, ":") {
				return map[string]any{"type": "ipv6-addr", "value": v}
			}
			return map[string]any{"type": "ipv4-addr", "value": v}
		},
	}
	seen := map[string]bool{}
	for _, it := range d.Items {
		mk := observable[it.Kind]
		if mk == nil {
			continue
		}
		o := mk(it.Value)
		id := stixID(o["type"].(string), strings.ToLower(it.Value))
		o["id"], o["spec_version"] = id, "2.1"
		if !seen[id] {
			seen[id] = true
			objects = append(objects, o)
		}
		desc := it.Label
		if it.Status == store.ItemSuggested {
			desc = strings.TrimSpace(desc + " (unreviewed)")
		}
		rel(stixID("identity", it.PersonID), "related-to", id, desc, it.CreatedAt)
	}
	for _, a := range d.Accounts {
		if a.Status == store.AccountRejected {
			continue
		}
		id := stixID("user-account", strings.ToLower(a.Service+":"+a.Username))
		o := map[string]any{"type": "user-account", "spec_version": "2.1", "id": id, "account_login": a.Username,
			"account_type": strings.ToLower(a.Service)}
		if a.DisplayName != "" {
			o["display_name"] = a.DisplayName
		}
		objects = append(objects, o)
		rel(stixID("identity", a.PersonID), "related-to", id, a.Service+" account ("+a.Status+")", a.CreatedAt)
	}
	for _, x := range d.Relations {
		rel(stixID("identity", x.PersonID), "related-to", stixID("identity", x.OtherID), x.Type, x.CreatedAt)
	}
	for _, m := range d.Memberships {
		rel(stixID("identity", m.PersonID), "related-to", stixID("identity", m.OrgID), firstNonEmpty(m.Role, "member"), m.CreatedAt)
	}
	attachment(w, fmt.Sprintf("seekr-stix-%s.json", time.Now().Format("2006-01-02")), "application/stix+json;version=2.1")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(map[string]any{"type": "bundle", "id": stixID("bundle", time.Now().String()), "objects": objects})
}

// --- encrypted backup ----------------------------------------------------------------

// handleExportEncrypted returns a passphrase-encrypted copy of the whole
// database. Restore it with `seekr restore`.
func (s *Server) handleExportEncrypted(w http.ResponseWriter, r *http.Request) {
	if !actorFrom(r.Context()).Admin {
		writeError(w, http.StatusForbidden, "only admins can create backups")
		return
	}
	var body struct {
		Passphrase string `json:"passphrase"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if len(body.Passphrase) < 8 {
		writeError(w, http.StatusBadRequest, "passphrase must have at least 8 characters")
		return
	}
	data, err := s.backupBytes(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "backup failed: "+err.Error())
		return
	}
	enc, err := backup.Encrypt(data, body.Passphrase)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	attachment(w, fmt.Sprintf("seekr-backup-%s.seekrenc", time.Now().Format("2006-01-02")), "application/octet-stream")
	w.Write(enc)
}

func (s *Server) backupBytes(ctx context.Context) ([]byte, error) {
	dir, err := os.MkdirTemp("", "seekr-backup-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "seekr.db")
	if err := s.Store.Backup(ctx, p); err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// --- reports -------------------------------------------------------------------------

func (s *Server) personSection(ctx context.Context, r *http.Request, id string) (report.PersonSection, error) {
	d, err := s.Store.GetPersonDetail(ctx, id)
	if err != nil {
		return report.PersonSection{}, err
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
	sec := report.PersonSection{PersonDetail: d}
	if d.AvatarID != "" {
		if m, b, err := s.Store.GetMedia(ctx, d.AvatarID); err == nil && allowedImageTypes[m.Mime] {
			sec.Avatar = report.DataURI(m.Mime, b)
		}
	}
	return sec, nil
}

func (s *Server) writeReport(w http.ResponseWriter, r *http.Request, data report.HTMLData, name string) {
	data.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	data.GeneratedBy = actorFrom(r.Context()).Name
	data.Version = s.Version
	b, err := report.HTML(data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// Reports contain no scripts; the CSP keeps it that way.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'")
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.html"`, name))
	}
	w.Write(b)
}

func (s *Server) handlePersonReport(w http.ResponseWriter, r *http.Request) {
	sec, err := s.personSection(r.Context(), r, urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	ev, _ := s.Store.ListEvidence(r.Context(), "", sec.ID)
	acc := actorFrom(r.Context()).Access
	ev = filter(ev, func(e store.Evidence) bool { return e.CaseID == "" || acc.CanSeeCase(e.CaseID) })
	s.writeReport(w, r, report.HTMLData{Title: sec.Name, People: []report.PersonSection{sec}, Evidence: ev}, "seekr-"+safeName(sec.Name))
}

func (s *Server) caseReportData(r *http.Request) (report.HTMLData, error) {
	ctx := r.Context()
	c, err := s.Store.GetCase(ctx, urlParam(r, "id"))
	if err != nil {
		return report.HTMLData{}, err
	}
	people, err := s.Store.CasePeople(ctx, c.ID)
	if err != nil {
		return report.HTMLData{}, err
	}
	data := report.HTMLData{Title: "Case: " + c.Name, Case: &c}
	for _, p := range visiblePeople(r, people) {
		sec, err := s.personSection(ctx, r, p.ID)
		if err != nil {
			return data, err
		}
		data.People = append(data.People, sec)
	}
	tl, _ := s.Store.CaseTimeline(ctx, c.ID)
	data.Timeline = filter(tl, func(e store.TimelineEntry) bool { return e.PersonID == "" || s.canSeePerson(r, e.PersonID) })
	ev, _ := s.Store.ListEvidence(ctx, c.ID, "")
	data.Evidence = filter(ev, func(e store.Evidence) bool { return e.PersonID == "" || s.canSeePerson(r, e.PersonID) })
	return data, nil
}

func (s *Server) handleCaseReport(w http.ResponseWriter, r *http.Request) {
	data, err := s.caseReportData(r)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.writeReport(w, r, data, "seekr-case-"+safeName(data.Case.Name))
}

// handleCaseReportPDF prints the HTML report with the headless browser.
func (s *Server) handleCaseReportPDF(w http.ResponseWriter, r *http.Request) {
	data, err := s.caseReportData(r)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	data.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	data.GeneratedBy = actorFrom(r.Context()).Name
	data.Version = s.Version
	html, err := report.HTML(data)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	pdf, err := s.htmlToPDF(r.Context(), html)
	if err != nil {
		status := http.StatusInternalServerError
		if err == errNoBrowser {
			status = http.StatusNotImplemented
		}
		writeError(w, status, "PDF export failed: "+err.Error())
		return
	}
	attachment(w, "seekr-case-"+safeName(data.Case.Name)+".pdf", "application/pdf")
	w.Write(pdf)
}

// htmlToPDF prints an HTML document. The document is written to a
// temporary file and loaded from disk, with networking disabled.
func (s *Server) htmlToPDF(ctx context.Context, html []byte) ([]byte, error) {
	dir, err := os.MkdirTemp("", "seekr-report-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "report.html")
	if err := os.WriteFile(p, html, 0o600); err != nil {
		return nil, err
	}
	u := "file://" + filepath.ToSlash(p)
	if !strings.HasPrefix(filepath.ToSlash(p), "/") {
		u = "file:///" + filepath.ToSlash(p)
	}
	return s.runBrowser(ctx, "--print-to-pdf", ".pdf", u, "direct://", "--no-pdf-header-footer", "--proxy-bypass-list=*")
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '_':
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "report"
	}
	return b.String()
}

// --- importers -------------------------------------------------------------------------

// handleImportResults imports the output of other OSINT tools into a person:
// Sherlock (CSV or TXT), Maigret (JSON or NDJSON) and SpiderFoot (CSV).
// Accounts are stored as "found" and identifiers as suggestions.
func (s *Server) handleImportResults(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	personID := urlParam(r, "id")
	if _, err := s.Store.GetPerson(ctx, personID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" || format == "auto" {
		format = detectImportFormat(raw)
	}
	var res importedResults
	switch format {
	case "sherlock":
		res, err = parseSherlock(raw)
	case "maigret":
		res, err = parseMaigret(raw)
	case "spiderfoot":
		res, err = parseSpiderFoot(raw)
	default:
		writeError(w, http.StatusBadRequest, "could not detect the format; pass ?format=sherlock, maigret or spiderfoot")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	nAcc, nItems := s.storeImported(ctx, personID, res, format, format+" import")
	writeJSON(w, http.StatusOK, map[string]any{"format": format, "accounts": nAcc, "items": nItems})
}

// storeImported saves accounts (as found, waiting for review) and
// identifiers (as suggestions) from another tool to a person.
func (s *Server) storeImported(ctx context.Context, personID string, res importedResults, from, source string) (nAcc, nItems int) {
	var kept []store.Account
	hostService := s.hostServiceMap()
	for _, a := range res.accounts {
		a.PersonID, a.Status = personID, store.AccountFound
		if a.Service == "" {
			a.Service = hostService[strings.TrimPrefix(parseHost(a.URL), "www.")]
			if a.Service == "" {
				a.Service = strings.TrimPrefix(parseHost(a.URL), "www.")
			}
		}
		if a.Service == "" || a.Username == "" {
			continue
		}
		if svc := s.services().Get(a.Service); svc != nil {
			a.Service = svc.Name
		}
		if a.Data == nil {
			a.Data = store.JSONMap{}
		}
		a.Data["imported_from"] = from
		if err := s.Store.UpsertAccount(ctx, &a); err == nil {
			nAcc++
			kept = append(kept, a)
		}
	}
	s.keepAvatars(ctx, kept)
	for _, it := range res.items {
		it.PersonID, it.Status, it.Source = personID, store.ItemSuggested, source
		if it.Confidence == 0 {
			it.Confidence = 50
		}
		if it.Data == nil {
			it.Data = store.JSONMap{}
		}
		if msg := s.normalizeItem(ctx, &it); msg != "" {
			continue
		}
		if _, err := s.Store.FindItem(ctx, personID, it.Kind, it.Value); err == nil {
			continue
		}
		if err := s.Store.CreateItem(ctx, &it); err == nil {
			nItems++
		}
	}
	s.Store.TouchPerson(ctx, personID)
	return nAcc, nItems
}

type importedResults struct {
	accounts []store.Account
	items    []store.Item
}

// hostServiceMap maps profile hosts to service names.
func (s *Server) hostServiceMap() map[string]string {
	out := map[string]string{}
	for _, svc := range s.services().Services() {
		h := strings.TrimPrefix(parseHost(strings.ReplaceAll(svc.URL, "{{.Username}}", "x")), "www.")
		if h != "" && !strings.Contains(h, "{") {
			if _, ok := out[h]; !ok {
				out[h] = svc.Name
			}
		}
	}
	return out
}

func detectImportFormat(raw []byte) string {
	t := bytes.TrimSpace(raw)
	switch {
	case len(t) > 0 && t[0] == '{':
		return "maigret"
	case bytes.HasPrefix(t, []byte("id,username,name,url_main")) || bytes.HasPrefix(t, []byte("username,name,url_main")):
		return "sherlock"
	case bytes.Contains(firstLine(t), []byte("F/P")) || bytes.Contains(firstLine(t), []byte("Module")):
		return "spiderfoot"
	case bytes.Contains(t, []byte("Total Websites Username Detected On")) || bytes.HasPrefix(t, []byte("http")):
		return "sherlock"
	}
	return ""
}

func firstLine(b []byte) []byte {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i]
	}
	return b
}

func readCSV(raw []byte) ([]map[string]string, error) {
	cr := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("invalid CSV: %w", err)
	}
	if len(recs) == 0 {
		return nil, nil
	}
	head := recs[0]
	var out []map[string]string
	for _, rec := range recs[1:] {
		m := map[string]string{}
		for i, h := range head {
			if i < len(rec) {
				m[strings.TrimSpace(h)] = strings.TrimSpace(rec[i])
			}
		}
		out = append(out, m)
	}
	return out, nil
}

// parseSherlock reads `sherlock --csv` output or the plain text list of URLs.
func parseSherlock(raw []byte) (importedResults, error) {
	var res importedResults
	t := bytes.TrimSpace(raw)
	if bytes.Contains(firstLine(t), []byte("url_user")) {
		rows, err := readCSV(t)
		if err != nil {
			return res, err
		}
		for _, row := range rows {
			if ex := strings.ToLower(row["exists"]); ex != "" && ex != "claimed" {
				continue
			}
			res.accounts = append(res.accounts, store.Account{Service: row["name"], Username: row["username"], URL: row["url_user"]})
		}
		return res, nil
	}
	// Text output: one URL per line; the username is the file name by
	// convention, so it is guessed from the URL's last path segment.
	for _, line := range strings.Split(string(t), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "[+]"))
		if i := strings.Index(line, "http"); i > 0 {
			line = line[i:]
		}
		if !strings.HasPrefix(line, "http") {
			continue
		}
		u := strings.TrimRight(line, "/")
		user := u[strings.LastIndex(u, "/")+1:]
		user = strings.TrimPrefix(user, "@")
		res.accounts = append(res.accounts, store.Account{Username: user, URL: line})
	}
	return res, nil
}

type maigretEntry struct {
	Username string `json:"username"`
	Sitename string `json:"sitename"`
	URLUser  string `json:"url_user"`
	Status   struct {
		Status string         `json:"status"`
		URL    string         `json:"url"`
		IDs    map[string]any `json:"ids"`
		Tags   []string       `json:"tags"`
	} `json:"status"`
}

// parseMaigret reads Maigret's simple JSON report or NDJSON report.
func parseMaigret(raw []byte) (importedResults, error) {
	var res importedResults
	var entries []maigretEntry
	var simple map[string]maigretEntry
	if err := json.Unmarshal(raw, &simple); err == nil {
		for site, e := range simple {
			if e.Sitename == "" {
				e.Sitename = site
			}
			entries = append(entries, e)
		}
	} else {
		for _, line := range bytes.Split(raw, []byte("\n")) {
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			var e maigretEntry
			if err := json.Unmarshal(line, &e); err != nil {
				return res, fmt.Errorf("invalid Maigret report: %w", err)
			}
			entries = append(entries, e)
		}
	}
	for _, e := range entries {
		if e.Status.Status != "" && e.Status.Status != "Claimed" {
			continue
		}
		u := firstNonEmpty(e.Status.URL, e.URLUser)
		data := store.JSONMap{}
		for k, v := range e.Status.IDs {
			data[k] = v
		}
		res.accounts = append(res.accounts, store.Account{Service: e.Sitename, Username: e.Username, URL: u, Data: data})
		for k, v := range e.Status.IDs {
			sv, ok := v.(string)
			if !ok {
				continue
			}
			if kind, ok := accountFieldMap[k]; ok {
				res.items = append(res.items, store.Item{Kind: kind, Value: sv, Label: "from " + e.Sitename})
			}
		}
	}
	return res, nil
}

var spiderfootKinds = map[string]string{
	"EMAILADDR": "email", "EMAILADDR_GENERIC": "email", "PHONE_NUMBER": "phone", "USERNAME": "username",
	"IP_ADDRESS": "ip", "IPV6_ADDRESS": "ip", "INTERNET_NAME": "domain", "DOMAIN_NAME": "domain",
	"PHYSICAL_ADDRESS": "address", "BITCOIN_ADDRESS": "crypto", "ETHEREUM_ADDRESS": "crypto",
	"GEOINFO": "location", "PHYSICAL_COORDINATES": "location", "AFFILIATE_INTERNET_NAME": "domain",
	"CO_HOSTED_SITE": "domain", "JOB_TITLE": "occupation",
}

var sfURLRe = strings.NewReplacer("<SFURL>", "", "</SFURL>", "")

// parseSpiderFoot reads a SpiderFoot CSV export.
func parseSpiderFoot(raw []byte) (importedResults, error) {
	var res importedResults
	rows, err := readCSV(raw)
	if err != nil {
		return res, err
	}
	for _, row := range rows {
		if row["F/P"] == "1" {
			continue
		}
		typ, data := row["Type"], row["Data"]
		if typ == "" || data == "" {
			continue
		}
		// Type may be a description ("Email Address") in UI exports; the
		// raw event names are used by the CLI.
		typ = strings.ToUpper(strings.ReplaceAll(typ, " ", "_"))
		switch typ {
		case "ACCOUNT_EXTERNAL_OWNED", "ACCOUNT_ON_EXTERNAL_SITE", "SOCIAL_MEDIA", "SOCIAL_MEDIA_PRESENCE":
			// "Service (Category)\n<SFURL>https://…</SFURL>" or "Twitter: <SFURL>…</SFURL>"
			lines := strings.Split(sfURLRe.Replace(data), "\n")
			u := strings.TrimSpace(lines[len(lines)-1])
			if i := strings.Index(u, "http"); i >= 0 {
				u = u[i:]
			}
			service := strings.TrimSpace(strings.SplitN(lines[0], "(", 2)[0])
			service = strings.TrimSuffix(strings.SplitN(service, ":", 2)[0], " ")
			if !strings.HasPrefix(u, "http") {
				continue
			}
			trim := strings.TrimRight(u, "/")
			res.accounts = append(res.accounts, store.Account{Service: service, Username: strings.TrimPrefix(trim[strings.LastIndex(trim, "/")+1:], "@"), URL: u})
		default:
			if kind, ok := spiderfootKinds[typ]; ok {
				res.items = append(res.items, store.Item{Kind: kind, Value: sfURLRe.Replace(data), Label: "SpiderFoot " + row["Module"]})
			}
		}
	}
	return res, nil
}
