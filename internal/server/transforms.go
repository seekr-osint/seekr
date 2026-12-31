package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/email"
	"github.com/seekr-osint/seekr/internal/scan/netintel"
	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

// A transform pivots from one identifier to new ones. Results are stored as
// suggested identifiers or found accounts, so nothing enters a profile as
// fact before someone reviews it.
type Transform struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Input       []string `json:"input"` // item kinds, or "account"
	Network     bool     `json:"network"`
	run         func(ctx context.Context, t *transformRun, in transformInput) error
}

type transformInput struct {
	Kind  string
	Value string
	// Account is set for account inputs.
	Account *store.Account
}

// accountFieldMap is the declarative mapping from account profile fields
// (as extracted by the service definitions) to identifier kinds.
var accountFieldMap = map[string]string{
	"email": "email", "public_email": "email",
	"blog": "website", "website": "website", "homepage": "website", "url": "website", "external_url": "website",
	"location": "location", "city": "location",
	"company": "occupation", "job_title": "occupation", "occupation": "occupation",
	"twitter": "username", "twitter_username": "username", "telegram": "username", "github": "username",
	"phone": "phone",
}

var (
	emailRe = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	urlRe   = regexp.MustCompile(`https?://[^\s"'<>)]+`)
)

// freeMailDomains are not worth a domain pivot.
var freeMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true, "live.com": true,
	"yahoo.com": true, "icloud.com": true, "me.com": true, "proton.me": true, "protonmail.com": true,
	"gmx.de": true, "gmx.net": true, "web.de": true, "aol.com": true, "mail.ru": true, "yandex.ru": true,
	"tutanota.com": true, "pm.me": true, "zoho.com": true,
}

func (s *Server) transforms() []*Transform {
	return []*Transform{
		{
			ID: "account_fields", Name: "Account profile fields",
			Description: "Turns fields of found and confirmed accounts (website, email, location, company…) and links or addresses in bios into identifiers.",
			Input:       []string{"account"},
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				a := in.Account
				src := "account " + a.Service + " " + a.Username
				for k, v := range a.Data {
					kind, ok := accountFieldMap[strings.ToLower(k)]
					sv, isStr := v.(string)
					if !ok || !isStr || strings.TrimSpace(sv) == "" {
						continue
					}
					t.suggest(ctx, kind, sv, src, 60)
				}
				for _, e := range emailRe.FindAllString(a.Bio, 5) {
					t.suggest(ctx, "email", e, src+" bio", 50)
				}
				for _, u := range urlRe.FindAllString(a.Bio, 5) {
					t.suggest(ctx, "website", u, src+" bio", 50)
				}
				return nil
			},
		},
		{
			ID: "email_username", Name: "Email → username",
			Description: "Suggests the local part of an email address as a username.",
			Input:       []string{"email"},
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				local, domain, ok := email.Parse(in.Value)
				if !ok {
					return nil
				}
				if len(local) >= 4 && !strings.ContainsAny(local, "+") {
					t.suggest(ctx, "username", local, "email "+in.Value, 30)
				}
				if !freeMailDomains[strings.ToLower(domain)] {
					t.suggest(ctx, "domain", strings.ToLower(domain), "email "+in.Value, 50)
				}
				return nil
			},
		},
		{
			ID: "email_lookup", Name: "Email lookup",
			Description: "Gravatar profile, registered services and website of an email address.",
			Input:       []string{"email"}, Network: true,
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				if !t.spend() {
					return errBudget
				}
				res := t.clients.emailLookup(t.s, ctx).Run(ctx, in.Value)
				if g := res.Gravatar; g != nil {
					if g.ProfileURL != "" {
						t.suggest(ctx, "website", g.ProfileURL, "gravatar of "+in.Value, 70)
					}
					if g.Location != "" {
						t.suggest(ctx, "location", g.Location, "gravatar of "+in.Value, 50)
					}
				}
				for _, h := range res.Hits {
					t.note(fmt.Sprintf("%s is registered on %s", in.Value, h.Service))
					if h.Username != "" {
						t.suggest(ctx, "username", h.Username, h.Service+" account of "+in.Value, 60)
					}
				}
				return nil
			},
		},
		{
			ID: "github_emails", Name: "GitHub commit emails",
			Description: "Email addresses in the public commits of a GitHub username.",
			Input:       []string{"username"}, Network: true,
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				if !t.spend() {
					return errBudget
				}
				g := &tools.GitHub{HTTP: t.clients.HTTP, Token: t.s.githubToken(ctx), MaxRepos: 10}
				res, err := g.Emails(ctx, in.Value)
				if err != nil {
					return err
				}
				for _, e := range res.Emails {
					if !e.Noreply {
						t.suggest(ctx, "email", e.Email, "GitHub commits of "+in.Value, 60)
					}
				}
				return nil
			},
		},
		{
			ID: "username_scan", Name: "Username account scan",
			Description: "Checks every service for the username; hits are stored as found accounts.",
			Input:       []string{"username"}, Network: true,
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				if !t.spend() {
					return errBudget
				}
				for _, res := range t.s.scannerWith(t.clients.HTTP).Scan(ctx, in.Value, t.s.services().Services()) {
					if res.Status == accounts.StatusFound {
						t.account(ctx, res)
					}
				}
				return nil
			},
		},
		{
			ID: "website_domain", Name: "Website → domain",
			Description: "The domain of a website.",
			Input:       []string{"website"},
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				if d, ok := netintel.NormalizeDomain(in.Value); ok {
					t.suggest(ctx, "domain", strings.TrimPrefix(d, "www."), "website "+in.Value, 80)
				}
				return nil
			},
		},
		{
			ID: "domain_lookup", Name: "Domain lookup",
			Description: "IP addresses and the registrant of a domain.",
			Input:       []string{"domain"}, Network: true,
			run: func(ctx context.Context, t *transformRun, in transformInput) error {
				if !t.spend() {
					return errBudget
				}
				d := t.clients.Net.LookupDomain(ctx, in.Value, false)
				for _, ip := range d.DNS.A {
					t.suggest(ctx, "ip", ip, "DNS of "+in.Value, 40)
				}
				if d.Registration != nil {
					for _, e := range emailRe.FindAllString(d.Registration.Registrant, 2) {
						t.suggest(ctx, "email", e, "registration of "+in.Value, 60)
					}
				}
				return nil
			},
		},
	}
}

const errBudget = constError("lookup budget used up")

// transformRun is one expansion of a person.
type transformRun struct {
	s        *Server
	clients  *clientSet
	personID string
	budget   int
	used     int
	// queue receives newly created identifiers for the next depth.
	queue    []transformInput
	known    map[string]bool
	Created  []store.Item    `json:"created_items"`
	Accounts []store.Account `json:"created_accounts"`
	Log      []string        `json:"log"`
}

func (t *transformRun) spend() bool {
	if t.used >= t.budget {
		return false
	}
	t.used++
	return true
}

func (t *transformRun) note(msg string) { t.Log = append(t.Log, msg) }

func itemKey(kind, value string) string {
	return kind + "\x00" + strings.ToLower(strings.TrimSpace(value))
}

// suggest stores a new suggested identifier unless the person has it.
func (t *transformRun) suggest(ctx context.Context, kind, value, source string, confidence int) {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 500 || t.known[itemKey(kind, value)] {
		return
	}
	it := store.Item{PersonID: t.personID, Kind: kind, Value: value, Source: source, Confidence: confidence,
		Status: store.ItemSuggested, Data: store.JSONMap{}}
	if msg := t.s.normalizeItem(ctx, &it); msg != "" {
		return
	}
	if t.known[itemKey(it.Kind, it.Value)] {
		return
	}
	t.known[itemKey(it.Kind, it.Value)] = true
	if err := t.s.Store.CreateItem(ctx, &it); err != nil {
		return
	}
	t.Created = append(t.Created, it)
	t.queue = append(t.queue, transformInput{Kind: it.Kind, Value: it.Value})
}

func (t *transformRun) account(ctx context.Context, res accounts.Result) {
	a := resultToAccount(t.personID, res)
	a.Status = store.AccountFound
	if t.known["account\x00"+strings.ToLower(a.Service+" "+a.Username)] {
		return
	}
	t.known["account\x00"+strings.ToLower(a.Service+" "+a.Username)] = true
	if err := t.s.Store.UpsertAccount(ctx, &a); err == nil {
		t.Accounts = append(t.Accounts, a)
		t.s.keepAvatars(ctx, []store.Account{a})
		t.queue = append(t.queue, transformInput{Kind: "account", Account: &a})
	}
}

// ExpandRequest configures an expansion.
type ExpandRequest struct {
	Transforms []string `json:"transforms"`
	Depth      int      `json:"depth"`
	MaxLookups int      `json:"max_lookups"`
	// From limits the start to identifiers with these values; empty means
	// all identifiers and accounts of the person.
	From []string `json:"from"`
}

// expandPerson runs transforms breadth-first from a person's identifiers.
func (s *Server) expandPerson(ctx context.Context, personID string, req ExpandRequest) (*transformRun, error) {
	maxDepth := s.settingInt(ctx, "transform_max_depth", 2)
	maxLookups := s.settingInt(ctx, "transform_max_lookups", 25)
	if req.Depth <= 0 || req.Depth > maxDepth {
		req.Depth = min(max(req.Depth, 1), maxDepth)
	}
	if req.MaxLookups <= 0 || req.MaxLookups > maxLookups {
		req.MaxLookups = maxLookups
	}
	t := &transformRun{s: s, clients: s.clientsFor(ctx, personID), personID: personID, budget: req.MaxLookups,
		known: map[string]bool{}, Created: []store.Item{}, Accounts: []store.Account{}, Log: []string{}}
	items, err := s.Store.ListItems(ctx, personID)
	if err != nil {
		return nil, err
	}
	accs, err := s.Store.ListAccounts(ctx, personID)
	if err != nil {
		return nil, err
	}
	from := func(v string) bool {
		return len(req.From) == 0 || slices.ContainsFunc(req.From, func(f string) bool { return strings.EqualFold(f, v) })
	}
	var level []transformInput
	for _, it := range items {
		t.known[itemKey(it.Kind, it.Value)] = true
		if from(it.Value) {
			level = append(level, transformInput{Kind: it.Kind, Value: it.Value})
		}
	}
	for i := range accs {
		a := accs[i]
		t.known["account\x00"+strings.ToLower(a.Service+" "+a.Username)] = true
		if a.Status != store.AccountRejected && from(a.Username) {
			level = append(level, transformInput{Kind: "account", Account: &a})
		}
	}
	var selected []*Transform
	for _, tr := range s.transforms() {
		if len(req.Transforms) == 0 || slices.Contains(req.Transforms, tr.ID) {
			selected = append(selected, tr)
		}
	}
	for depth := 1; depth <= req.Depth && len(level) > 0; depth++ {
		t.queue = nil
		for _, in := range level {
			for _, tr := range selected {
				if !slices.Contains(tr.Input, in.Kind) {
					continue
				}
				if ctx.Err() != nil {
					return t, nil
				}
				label := in.Value
				if in.Account != nil {
					label = in.Account.Service + " " + in.Account.Username
				}
				if err := tr.run(ctx, t, in); err != nil {
					t.note(fmt.Sprintf("%s on %s: %v", tr.Name, label, err))
					if err == errBudget {
						return t, nil
					}
				}
			}
		}
		level = t.queue
	}
	return t, nil
}

func (s *Server) handleExpandPerson(w http.ResponseWriter, r *http.Request) {
	var req ExpandRequest
	if !readJSON(w, r, &req) {
		return
	}
	id := urlParam(r, "id")
	if _, err := s.Store.GetPerson(r.Context(), id); err != nil {
		s.writeStoreError(w, err)
		return
	}
	t, err := s.expandPerson(r.Context(), id, req)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.Store.TouchPerson(r.Context(), id)
	writeJSON(w, http.StatusOK, map[string]any{
		"created_items": t.Created, "created_accounts": t.Accounts, "lookups": t.used, "log": t.Log,
	})
}

func (s *Server) handleListTransforms(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	writeJSON(w, http.StatusOK, map[string]any{
		"transforms":    s.transforms(),
		"field_mapping": accountFieldMap,
		"max_depth":     s.settingInt(ctx, "transform_max_depth", 2),
		"max_lookups":   s.settingInt(ctx, "transform_max_lookups", 25),
	})
}

// --- review queue -------------------------------------------------------------

// handleReviewItems confirms or rejects suggested identifiers of a person.
// Rejected suggestions are deleted.
func (s *Server) handleReviewItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	personID := urlParam(r, "id")
	var body struct {
		IDs    []string `json:"ids"`
		Action string   `json:"action"` // confirm, reject
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Action != "confirm" && body.Action != "reject" {
		writeError(w, http.StatusBadRequest, "action must be confirm or reject")
		return
	}
	n := 0
	for _, id := range body.IDs {
		it, err := s.Store.GetItem(ctx, id)
		if err != nil || it.PersonID != personID {
			continue
		}
		if body.Action == "reject" {
			err = s.Store.DeleteItem(ctx, id)
		} else {
			it.Status = store.ItemConfirmed
			err = s.Store.UpdateItem(ctx, &it)
		}
		if err != nil {
			s.writeStoreError(w, err)
			return
		}
		n++
	}
	writeJSON(w, http.StatusOK, map[string]int{"updated": n})
}

// --- link suggestions and merge ------------------------------------------------

func (s *Server) handleSuggestions(w http.ResponseWriter, r *http.Request) {
	sug, err := s.Store.SuggestLinks(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := []store.LinkSuggestion{}
	for _, x := range sug {
		if s.canSeePerson(r, x.PersonID) {
			out = append(out, x)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMerge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OtherID string `json:"other_id"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	keep := urlParam(r, "id")
	if body.OtherID == "" || body.OtherID == keep || !s.canSeePerson(r, body.OtherID) {
		writeError(w, http.StatusBadRequest, "other_id must be another person")
		return
	}
	if err := s.Store.MergePeople(r.Context(), keep, body.OtherID); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.removeDeletedVideos(r.Context())
	d, err := s.Store.GetPersonDetail(r.Context(), keep)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// parseHost returns the host of a URL-ish string.
func parseHost(v string) string {
	if !strings.Contains(v, "://") {
		v = "https://" + v
	}
	u, err := url.Parse(v)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
