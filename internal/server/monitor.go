package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/smtp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/store"
)

// --- handlers -----------------------------------------------------------------

func (s *Server) handleListMonitors(w http.ResponseWriter, r *http.Request) {
	ms, err := s.Store.ListMonitors(r.Context(), r.URL.Query().Get("person_id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := []store.Monitor{}
	for _, m := range ms {
		if m.PersonID == "" || s.canSeePerson(r, m.PersonID) {
			out = append(out, m)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateMonitor(w http.ResponseWriter, r *http.Request) {
	var m store.Monitor
	if !readJSON(w, r, &m) {
		return
	}
	m.Target = strings.TrimSpace(m.Target)
	if !slices.Contains(store.MonitorKinds, m.Kind) {
		writeError(w, http.StatusBadRequest, "kind must be one of "+strings.Join(store.MonitorKinds, ", "))
		return
	}
	if m.Target == "" {
		writeError(w, http.StatusBadRequest, "target is required")
		return
	}
	if m.PersonID != "" && !s.canSeePerson(r, m.PersonID) {
		writeError(w, http.StatusBadRequest, "referenced record does not exist")
		return
	}
	if m.Kind == store.MonitorAccount {
		a, err := s.Store.GetAccount(r.Context(), m.Target)
		if err != nil || !s.canSeePerson(r, a.PersonID) {
			writeError(w, http.StatusBadRequest, "target must be the id of an account")
			return
		}
		m.PersonID = a.PersonID
		if m.Label == "" {
			m.Label = a.Service + " " + a.Username
		}
	}
	if m.Label == "" {
		m.Label = m.Kind + " " + m.Target
	}
	if m.IntervalHours < 1 {
		m.IntervalHours = 24
	}
	m.State = store.JSONMap{}
	if err := s.Store.CreateMonitor(r.Context(), &m); err != nil {
		s.writeStoreError(w, err)
		return
	}
	// The first run records the baseline without raising alerts.
	go s.runMonitor(context.WithoutCancel(r.Context()), m.ID)
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleUpdateMonitor(w http.ResponseWriter, r *http.Request) {
	m, err := s.Store.GetMonitor(r.Context(), urlParam(r, "id"))
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	var body struct {
		Label         *string `json:"label"`
		IntervalHours *int    `json:"interval_hours"`
		Enabled       *bool   `json:"enabled"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if body.Label != nil {
		m.Label = *body.Label
	}
	if body.IntervalHours != nil {
		m.IntervalHours = *body.IntervalHours
	}
	if body.Enabled != nil {
		m.Enabled = *body.Enabled
	}
	if err := s.Store.UpdateMonitor(r.Context(), &m); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteMonitor(w http.ResponseWriter, r *http.Request) {
	if err := s.Store.DeleteMonitor(r.Context(), urlParam(r, "id")); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunMonitor(w http.ResponseWriter, r *http.Request) {
	id := urlParam(r, "id")
	alerts, err := s.runMonitor(r.Context(), id)
	if err != nil && err != store.ErrNotFound {
		// Run errors are stored on the monitor and returned with it.
		s.Log.Debug("monitor run failed", "id", id, "err", err)
	}
	m, gerr := s.Store.GetMonitor(r.Context(), id)
	if gerr != nil {
		s.writeStoreError(w, gerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"monitor": m, "alerts": alerts})
}

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	as, err := s.Store.ListAlerts(r.Context(), r.URL.Query().Get("unread") == "1", limit)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	out := []store.Alert{}
	for _, a := range as {
		if a.PersonID == "" || s.canSeePerson(r, a.PersonID) {
			out = append(out, a)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleReadAlerts(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.Store.MarkAlertsRead(r.Context(), body.IDs); err != nil {
		s.writeStoreError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleTestNotification(w http.ResponseWriter, r *http.Request) {
	a := store.Alert{Title: "seekr test notification", Detail: "Notifications are set up correctly.", CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	res := s.notify(r.Context(), a)
	writeJSON(w, http.StatusOK, res)
}

// --- scheduler ----------------------------------------------------------------

// StartMonitors runs due monitors every minute until ctx ends.
func (s *Server) StartMonitors(ctx context.Context) {
	s.lifetime = ctx
	sys := WithActor(ctx, &Actor{Name: "monitor", Via: "system", Scope: store.ScopeWrite, Admin: true})
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			s.monitorTick.Store(time.Now().Unix())
			due, err := s.Store.DueMonitors(sys, time.Now())
			if err != nil {
				s.Log.Warn("listing due monitors failed", "err", err)
			}
			s.startDueChannelJobs(sys)
			s.removeDeletedVideos(sys)
			for _, m := range due {
				if ctx.Err() != nil {
					return
				}
				if _, err := s.runMonitor(sys, m.ID); err != nil {
					s.Log.Debug("monitor failed", "monitor", m.Label, "err", err)
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

// runMonitor checks one monitor, compares the result with its stored state
// and creates alerts for changes. The first run only records a baseline.
func (s *Server) runMonitor(ctx context.Context, id string) ([]store.Alert, error) {
	s.monitorMu.Lock()
	defer s.monitorMu.Unlock()
	m, err := s.Store.GetMonitor(ctx, id)
	if err != nil {
		return nil, err
	}
	baseline := m.LastRun == ""
	cs := s.clientsFor(ctx, m.PersonID)
	var changes []store.Alert
	change := func(title, detail, url string) {
		changes = append(changes, store.Alert{MonitorID: m.ID, PersonID: m.PersonID, Title: title, Detail: detail, URL: url})
	}
	state := store.JSONMap{}
	runErr := func() error {
		switch m.Kind {
		case store.MonitorAccount:
			a, err := s.Store.GetAccount(ctx, m.Target)
			if err != nil {
				return fmt.Errorf("account no longer exists")
			}
			svc := s.services().Get(a.Service)
			if svc == nil {
				return fmt.Errorf("no scanner for service %s", a.Service)
			}
			res := s.scannerWith(cs.HTTP).Check(ctx, svc, a.Username)
			switch res.Status {
			case accounts.StatusError:
				return fmt.Errorf("%s", res.Error)
			case accounts.StatusNotFound:
				state["exists"] = false
				if m.State["exists"] != false {
					change(a.Service+" account of "+a.Username+" is gone", "The profile no longer exists or was renamed.", a.URL)
				}
				return nil
			}
			state["exists"] = true
			state["display_name"], state["bio"], state["avatar_url"] = res.DisplayName, res.Bio, res.AvatarURL
			var diffs []string
			for _, f := range []string{"display_name", "bio", "avatar_url"} {
				if old, ok := m.State[f]; ok && old != state[f] {
					diffs = append(diffs, fmt.Sprintf("%s: %q → %q", strings.ReplaceAll(f, "_", " "), old, state[f]))
				}
			}
			if m.State["exists"] == false {
				diffs = append(diffs, "profile exists again")
			}
			updated := resultToAccount(a.PersonID, res)
			updated.Status = a.Status
			err = s.Store.UpsertAccount(ctx, &updated)
			// Many sites keep the address when the picture changes.
			if err == nil && s.keepAvatar(ctx, updated) && m.State["avatar_url"] == state["avatar_url"] {
				diffs = append(diffs, "new profile picture (see the profile history)")
			}
			if len(diffs) > 0 {
				change(a.Service+" profile of "+a.Username+" changed", strings.Join(diffs, "\n"), a.URL)
			}
			return err
		case store.MonitorUsername:
			results := s.scannerWith(cs.HTTP).Scan(ctx, m.Target, s.services().Services())
			var found []string
			urls := map[string]string{}
			for _, res := range results {
				if res.Status == accounts.StatusFound {
					found = append(found, res.Service)
					urls[res.Service] = res.URL
					if m.PersonID != "" {
						a := resultToAccount(m.PersonID, res)
						a.Status = store.AccountFound
						if s.Store.UpsertAccount(ctx, &a) == nil {
							s.keepAvatars(ctx, []store.Account{a})
						}
					}
				}
			}
			state["found"] = found
			old := stringsOf(m.State["found"])
			for _, f := range found {
				if !slices.Contains(old, f) {
					change("New account for "+m.Target+" on "+f, "A scan found a new account with this username.", urls[f])
				}
			}
			return nil
		case store.MonitorDomain:
			d := cs.Net.LookupDomain(ctx, m.Target, false)
			if !d.Valid {
				return fmt.Errorf("invalid domain")
			}
			state["a"], state["mx"], state["ns"] = sorted(d.DNS.A), sorted(d.DNS.MX), sorted(d.DNS.NS)
			if d.Registration != nil {
				state["registrar"], state["expires"], state["registrant"] = d.Registration.Registrar, d.Registration.Expires, d.Registration.Registrant
			}
			var diffs []string
			for _, f := range []string{"a", "mx", "ns", "registrar", "expires", "registrant"} {
				old, ok := m.State[f]
				if !ok {
					continue
				}
				if fmt.Sprint(normalizeJSON(old)) != fmt.Sprint(normalizeJSON(state[f])) {
					diffs = append(diffs, fmt.Sprintf("%s: %v → %v", f, normalizeJSON(old), normalizeJSON(state[f])))
				}
			}
			if len(diffs) > 0 {
				change(m.Target+" changed", strings.Join(diffs, "\n"), "https://"+m.Target)
			}
			return nil
		case store.MonitorTelegram:
			ch, err := cs.Telegram.Channel(ctx, m.Target, 0)
			if err != nil {
				return err
			}
			last := 0
			for _, msg := range ch.Messages {
				last = max(last, msg.ID)
			}
			state["last_id"] = last
			prev := intOf(m.State["last_id"])
			var newer []string
			url := ""
			for _, msg := range ch.Messages {
				if msg.ID > prev {
					newer = append(newer, truncate(msg.Text, 200))
					url = msg.URL
				}
			}
			if prev > 0 && len(newer) > 0 {
				change(fmt.Sprintf("%d new post(s) in %s", len(newer), ch.Title), strings.Join(newer, "\n---\n"), url)
			}
			return nil
		case store.MonitorWayback:
			res, err := cs.Wayback.Snapshots(ctx, m.Target, 20)
			if err != nil {
				return err
			}
			latest := ""
			url := ""
			for _, sn := range res.Snapshots {
				if sn.Timestamp > latest {
					latest, url = sn.Timestamp, sn.URL
				}
			}
			state["latest"] = latest
			if prev, _ := m.State["latest"].(string); prev != "" && latest > prev {
				change("New Wayback Machine snapshot of "+m.Target, "Captured "+latest, url)
			}
			return nil
		}
		return fmt.Errorf("unknown monitor kind %s", m.Kind)
	}()
	if runErr != nil {
		// Keep the previous state so the next successful run compares
		// against the last known good one.
		s.Store.FinishMonitorRun(ctx, m.ID, m.State, runErr.Error())
		return nil, runErr
	}
	if err := s.Store.FinishMonitorRun(ctx, m.ID, state, ""); err != nil {
		return nil, err
	}
	if baseline {
		return nil, nil
	}
	out := []store.Alert{}
	for _, a := range changes {
		if err := s.Store.CreateAlert(ctx, &a); err != nil {
			return out, err
		}
		a.PersonName = m.PersonName
		go s.notify(context.WithoutCancel(ctx), a)
		out = append(out, a)
	}
	return out, nil
}

func stringsOf(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	if l, ok := v.([]string); ok {
		out = l
	}
	return out
}

func intOf(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	}
	return 0
}

func sorted(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// normalizeJSON makes values read back from JSON comparable with fresh ones.
func normalizeJSON(v any) any {
	b, _ := json.Marshal(v)
	var out any
	json.Unmarshal(b, &out)
	return out
}

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// --- notifications ------------------------------------------------------------

// notify sends an alert to the configured webhook and email address. It
// returns what happened per channel.
func (s *Server) notify(ctx context.Context, a store.Alert) map[string]string {
	out := map[string]string{"webhook": "not configured", "email": "not configured"}
	if hook := s.Store.GetSetting(ctx, "webhook_url", ""); hook != "" {
		payload, _ := json.Marshal(map[string]any{
			"title": a.Title, "detail": a.Detail, "url": a.URL, "person": a.PersonName, "person_id": a.PersonID,
			"created_at": a.CreatedAt, "source": "seekr",
			// "text"/"content" make the payload work with Slack/Mattermost
			// and Discord incoming webhooks as is.
			"text": a.Title + "\n" + a.Detail, "content": a.Title + "\n" + a.Detail,
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			var resp *http.Response
			resp, err = s.HTTP.HTTP.Do(req)
			if err == nil {
				resp.Body.Close()
				if resp.StatusCode >= 300 {
					err = fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
				}
			}
		}
		out["webhook"] = "sent"
		if err != nil {
			out["webhook"] = err.Error()
			s.Log.Warn("webhook notification failed", "err", err)
		}
	}
	host := s.Store.GetSetting(ctx, "smtp_host", "")
	to := s.Store.GetSetting(ctx, "smtp_to", "")
	if host != "" && to != "" {
		err := s.sendMail(ctx, host, to, a)
		out["email"] = "sent"
		if err != nil {
			out["email"] = err.Error()
			s.Log.Warn("email notification failed", "err", err)
		}
	}
	return out
}

func (s *Server) sendMail(ctx context.Context, host, to string, a store.Alert) error {
	port := s.Store.GetSetting(ctx, "smtp_port", "587")
	user := s.Store.GetSetting(ctx, "smtp_user", "")
	pass := s.Store.GetSetting(ctx, "smtp_password", "")
	from := s.Store.GetSetting(ctx, "smtp_from", user)
	if from == "" {
		from = "seekr@localhost"
	}
	var auth smtp.Auth
	if user != "" {
		auth = smtp.PlainAuth("", user, pass, host)
	}
	// Header values lose their line breaks; the subject is MIME-encoded.
	// Body text gets uniform CRLF line endings, so no value can end the
	// headers early or forge SMTP framing.
	clean := func(v string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(v) }
	lines := func(v string) string {
		v = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(v)
		return strings.ReplaceAll(v, "\n", "\r\n")
	}
	var body strings.Builder
	fmt.Fprintf(&body, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n",
		clean(from), clean(to), mime.QEncoding.Encode("utf-8", "[seekr] "+clean(a.Title)))
	if a.PersonName != "" {
		fmt.Fprintf(&body, "Person: %s\r\n", clean(a.PersonName))
	}
	body.WriteString(lines(a.Detail))
	if a.URL != "" {
		fmt.Fprintf(&body, "\r\n\r\n%s", clean(a.URL))
	}
	body.WriteString("\r\n")
	return smtp.SendMail(host+":"+port, auth, from, strings.Split(to, ","), []byte(body.String()))
}
