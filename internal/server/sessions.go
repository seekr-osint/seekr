package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Site sessions let lookups read pages that need a login (X, Instagram,
// Facebook, LinkedIn …) with the cookies of an account the investigator
// logged into in their own browser. The cookies are stored in the settings
// table, are never returned by the API and are only sent to their site.

const siteSessionsKey = "site_sessions"

// SessionCookie is one cookie of a site session.
type SessionCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Secure   bool    `json:"secure"`
	HTTPOnly bool    `json:"http_only"`
	Expires  float64 `json:"expires,omitempty"` // Unix seconds; 0 for a session cookie
}

// SiteSession is a saved login for one site.
type SiteSession struct {
	Domain     string          `json:"domain"`
	Label      string          `json:"label"`
	Cookies    []SessionCookie `json:"cookies"`
	UserAgent  string          `json:"user_agent,omitempty"`
	AddedAt    string          `json:"added_at"`
	LastUsed   string          `json:"last_used,omitempty"`
	LastStatus string          `json:"last_status,omitempty"`
	// Proxy pins the connection logged-in requests use, so the account is
	// always seen from the same place. Empty means the server's default.
	Proxy string `json:"proxy,omitempty"`
	// IntervalSeconds and DailyCap override the site's defaults.
	IntervalSeconds int `json:"interval_seconds,omitempty"`
	DailyCap        int `json:"daily_cap,omitempty"`
	// Day and DayCount count the pages read today (UTC).
	Day      string `json:"day,omitempty"`
	DayCount int    `json:"day_count,omitempty"`
	// PausedUntil is set when the site showed a security check or a rate
	// limit; the login is not used until then.
	PausedUntil string `json:"paused_until,omitempty"`
	PauseReason string `json:"pause_reason,omitempty"`
}

// SiteSessionView is what the API shows of a session: never cookie values.
type SiteSessionView struct {
	Domain      string   `json:"domain"`
	Site        string   `json:"site"`
	Label       string   `json:"label"`
	CookieNames []string `json:"cookie_names"`
	UserAgent   string   `json:"user_agent,omitempty"`
	AddedAt     string   `json:"added_at"`
	LastUsed    string   `json:"last_used,omitempty"`
	LastStatus  string   `json:"last_status,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
	Expired     bool     `json:"expired"`
	Proxy       string   `json:"proxy,omitempty"`
	Interval    int      `json:"interval_seconds"`
	DailyCap    int      `json:"daily_cap"`
	UsedToday   int      `json:"used_today"`
	PausedUntil string   `json:"paused_until,omitempty"`
	PauseReason string   `json:"pause_reason,omitempty"`
	// Custom is set when interval or cap differ from the site's defaults.
	CustomLimits bool `json:"custom_limits"`
}

// sessionSite describes a well-known site: the domains its login covers,
// the cookies that carry the login, and the paths of its login wall.
type sessionSite struct {
	Domain    string   `json:"domain"`
	Name      string   `json:"name"`
	Aliases   []string `json:"aliases,omitempty"`
	Required  []string `json:"required"`
	LoginWall []string `json:"-"`
	// Challenge lists the paths of the site's security checks.
	Challenge []string `json:"-"`
	TestURL   string   `json:"test_url"`
	// Interval is the default number of seconds between logged-in page
	// loads, DailyCap the default number of pages a day.
	Interval int `json:"interval_seconds"`
	DailyCap int `json:"daily_cap"`
}

// Defaults for sites without a preset.
const defaultSessionInterval, defaultSessionCap = 8, 100

var sessionSites = []sessionSite{
	{Domain: "x.com", Name: "X (Twitter)", Aliases: []string{"twitter.com"}, Required: []string{"auth_token", "ct0"},
		LoginWall: []string{"/i/flow/login", "/login", "/i/flow/signup"}, Challenge: []string{"/account/access", "/account/locked", "/i/flow/consent_flow"},
		TestURL: "https://x.com/home", Interval: 10, DailyCap: 60},
	{Domain: "instagram.com", Name: "Instagram", Required: []string{"sessionid"},
		LoginWall: []string{"/accounts/login"}, Challenge: []string{"/challenge", "/accounts/suspended", "/accounts/disabled"},
		TestURL: "https://www.instagram.com/accounts/edit/", Interval: 15, DailyCap: 40},
	{Domain: "facebook.com", Name: "Facebook", Required: []string{"c_user", "xs"},
		LoginWall: []string{"/login"}, Challenge: []string{"/checkpoint"},
		TestURL: "https://www.facebook.com/me", Interval: 12, DailyCap: 40},
	{Domain: "linkedin.com", Name: "LinkedIn", Required: []string{"li_at"},
		LoginWall: []string{"/authwall", "/login", "/uas/login"}, Challenge: []string{"/checkpoint"},
		TestURL: "https://www.linkedin.com/feed/", Interval: 20, DailyCap: 30},
	{Domain: "tiktok.com", Name: "TikTok", Required: []string{"sessionid"},
		LoginWall: []string{"/login"}, TestURL: "https://www.tiktok.com/setting", Interval: 10, DailyCap: 60},
	{Domain: "threads.com", Name: "Threads", Aliases: []string{"threads.net"}, Required: []string{"sessionid"},
		LoginWall: []string{"/login"}, Challenge: []string{"/challenge"}, TestURL: "https://www.threads.com/", Interval: 10, DailyCap: 60},
	{Domain: "reddit.com", Name: "Reddit", Required: []string{"reddit_session"},
		LoginWall: []string{"/login"}, TestURL: "https://www.reddit.com/settings/", Interval: 5, DailyCap: 150},
	{Domain: "vk.com", Name: "VK", Required: []string{"remixsid"},
		LoginWall: []string{"/login"}, Challenge: []string{"/challenge"}, TestURL: "https://vk.com/feed", Interval: 8, DailyCap: 80},
}

// limits returns the interval in seconds and the daily cap of a session.
func (ss *SiteSession) limits() (interval, dailyCap int) {
	interval, dailyCap = defaultSessionInterval, defaultSessionCap
	if site := siteFor(ss.Domain); site != nil {
		interval, dailyCap = site.Interval, site.DailyCap
	}
	if ss.IntervalSeconds > 0 {
		interval = ss.IntervalSeconds
	}
	if ss.DailyCap > 0 {
		dailyCap = ss.DailyCap
	}
	return interval, dailyCap
}

func siteFor(domain string) *sessionSite {
	for i := range sessionSites {
		if sessionSites[i].Domain == domain {
			return &sessionSites[i]
		}
	}
	return nil
}

// sessionDomain normalizes a site domain: "https://www.x.com/home" → x.com,
// twitter.com → x.com.
func sessionDomain(raw string) string {
	d := strings.ToLower(strings.TrimSpace(raw))
	if u, err := url.Parse(d); err == nil && u.Host != "" {
		d = u.Hostname()
	}
	d = strings.TrimPrefix(strings.Trim(d, "./"), "www.")
	if i := strings.IndexAny(d, "/:"); i >= 0 {
		d = d[:i]
	}
	for _, s := range sessionSites {
		for _, a := range s.Aliases {
			if d == a {
				return s.Domain
			}
		}
	}
	return d
}

func hostInDomain(host, domain string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// sessionCovers reports whether a session for domain applies to host,
// including the site's alias domains.
func sessionCovers(domain, host string) bool {
	if hostInDomain(host, domain) {
		return true
	}
	if s := siteFor(domain); s != nil {
		for _, a := range s.Aliases {
			if hostInDomain(host, a) {
				return true
			}
		}
	}
	return false
}

var validDomain = func(d string) bool {
	if d == "" || len(d) > 253 || !strings.Contains(d, ".") || strings.Contains(d, "..") {
		return false
	}
	for _, r := range d {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// parseCookies reads cookies exported from a browser: a JSON array (Cookie-
// Editor, EditThisCookie, Playwright storage state), a Netscape cookies.txt
// file, or a Cookie header ("name=value; name2=value2"). Cookies for other
// sites are dropped.
func parseCookies(input, domain string) ([]SessionCookie, error) {
	in := strings.TrimSpace(input)
	in = strings.TrimPrefix(strings.TrimPrefix(in, "Cookie:"), "cookie:")
	in = strings.TrimSpace(in)
	if in == "" {
		return nil, errors.New("paste the cookies of the site")
	}
	var out []SessionCookie
	switch {
	case strings.HasPrefix(in, "[") || strings.HasPrefix(in, "{"):
		var raw []map[string]any
		if strings.HasPrefix(in, "{") {
			var state struct {
				Cookies []map[string]any `json:"cookies"`
			}
			if err := json.Unmarshal([]byte(in), &state); err != nil {
				return nil, errors.New("the JSON could not be read: " + err.Error())
			}
			raw = state.Cookies
		} else if err := json.Unmarshal([]byte(in), &raw); err != nil {
			return nil, errors.New("the JSON could not be read: " + err.Error())
		}
		for _, m := range raw {
			c := SessionCookie{Name: jsonStr(m, "name"), Value: jsonStr(m, "value"), Domain: jsonStr(m, "domain"),
				Path: jsonStr(m, "path"), Secure: m["secure"] == true, HTTPOnly: m["httpOnly"] == true || m["http_only"] == true}
			for _, k := range []string{"expirationDate", "expires", "expiry"} {
				if f, ok := m[k].(float64); ok && f > 0 {
					c.Expires = f
				}
			}
			out = append(out, c)
		}
	case strings.Contains(in, "\t"):
		sc := bufio.NewScanner(strings.NewReader(in))
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			httpOnly := strings.HasPrefix(line, "#HttpOnly_")
			line = strings.TrimPrefix(line, "#HttpOnly_")
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Split(line, "\t")
			if len(f) < 7 {
				continue
			}
			exp, _ := strconv.ParseFloat(f[4], 64)
			out = append(out, SessionCookie{Domain: f[0], Path: f[2], Secure: strings.EqualFold(f[3], "TRUE"),
				Expires: exp, Name: f[5], Value: strings.Join(f[6:], "\t"), HTTPOnly: httpOnly})
		}
	default:
		for _, part := range strings.Split(in, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
			if !ok || strings.TrimSpace(name) == "" {
				continue
			}
			out = append(out, SessionCookie{Name: strings.TrimSpace(name), Value: strings.TrimSpace(value), Secure: true})
		}
	}
	var kept []SessionCookie
	seen := map[string]bool{}
	for _, c := range out {
		if c.Name == "" || strings.ContainsAny(c.Name, " \t\r\n;,=") || strings.ContainsAny(c.Value, "\r\n;") {
			continue
		}
		d := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if d == "" {
			d = domain
		}
		if !sessionCovers(domain, d) {
			continue // a cookie of another site
		}
		c.Domain = "." + d
		if c.Path == "" {
			c.Path = "/"
		}
		key := c.Domain + "|" + c.Path + "|" + c.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		kept = append(kept, c)
	}
	if len(kept) == 0 {
		return nil, errors.New("no cookies for " + domain + " were found in what you pasted")
	}
	if s := siteFor(domain); s != nil {
		var missing []string
		for _, r := range s.Required {
			if !hasCookie(kept, r) {
				missing = append(missing, r)
			}
		}
		if len(missing) > 0 {
			return nil, errors.New("the login cookie " + strings.Join(missing, ", ") + " is missing; export the cookies while logged in to " + s.Name +
				" (they are often marked HttpOnly, so copy them from the browser's developer tools or a cookie export extension rather than document.cookie)")
		}
	}
	return kept, nil
}

func jsonStr(m map[string]any, k string) string {
	v, _ := m[k].(string)
	return v
}

func hasCookie(cs []SessionCookie, name string) bool {
	for _, c := range cs {
		if c.Name == name {
			return true
		}
	}
	return false
}

// --- storage ------------------------------------------------------------------

var sessionsMu sync.Mutex

func (s *Server) siteSessions(ctx context.Context) []SiteSession {
	var out []SiteSession
	json.Unmarshal([]byte(s.Store.GetSetting(ctx, siteSessionsKey, "[]")), &out)
	return out
}

func (s *Server) saveSiteSessions(ctx context.Context, ss []SiteSession) error {
	sort.Slice(ss, func(i, j int) bool { return ss[i].Domain < ss[j].Domain })
	b, _ := json.Marshal(ss)
	return s.Store.SetSetting(ctx, siteSessionsKey, string(b))
}

// sessionFor returns the saved login that applies to host, if any.
func (s *Server) sessionFor(ctx context.Context, host string) *SiteSession {
	ss := s.siteSessions(ctx)
	var best *SiteSession
	for i := range ss {
		if sessionCovers(ss[i].Domain, host) && (best == nil || len(ss[i].Domain) > len(best.Domain)) {
			best = &ss[i]
		}
	}
	return best
}

// noteSessionUse records when a session was last used and how it went.
func (s *Server) noteSessionUse(ctx context.Context, domain, status string) {
	s.sessionOutcome(ctx, domain, status, "", 0)
}

func (ss SiteSession) view() SiteSessionView {
	v := SiteSessionView{Domain: ss.Domain, Site: ss.Domain, Label: ss.Label, UserAgent: ss.UserAgent,
		AddedAt: ss.AddedAt, LastUsed: ss.LastUsed, LastStatus: ss.LastStatus}
	if s := siteFor(ss.Domain); s != nil {
		v.Site = s.Name
	}
	v.Interval, v.DailyCap = ss.limits()
	v.CustomLimits = ss.IntervalSeconds > 0 || ss.DailyCap > 0
	v.Proxy = ss.Proxy
	if ss.Day == today() {
		v.UsedToday = ss.DayCount
	}
	if pausedUntil(&ss) {
		v.PausedUntil, v.PauseReason = ss.PausedUntil, ss.PauseReason
	}
	var earliest float64
	for _, c := range ss.Cookies {
		v.CookieNames = append(v.CookieNames, c.Name)
		if s := siteFor(ss.Domain); s != nil {
			for _, r := range s.Required {
				if c.Name == r && c.Expires > 0 && (earliest == 0 || c.Expires < earliest) {
					earliest = c.Expires
				}
			}
		}
	}
	if earliest > 0 {
		t := time.Unix(int64(earliest), 0).UTC()
		v.ExpiresAt = t.Format(time.RFC3339)
		v.Expired = t.Before(time.Now())
	}
	return v
}

// loginWall reports whether finalURL is the site's login or checkpoint page,
// which means the session was not accepted.
func loginWall(domain, finalURL string) bool {
	u, err := url.Parse(finalURL)
	if err != nil {
		return false
	}
	walls := []string{"/login", "/signin", "/authwall"}
	if s := siteFor(domain); s != nil {
		walls = s.LoginWall
	}
	p := strings.ToLower(u.Path)
	for _, w := range walls {
		if p == w || strings.HasPrefix(p, w+"/") || strings.HasPrefix(p, w+"?") || (strings.HasPrefix(p, w) && len(p) > len(w) && p[len(w)] == '.') {
			return true
		}
	}
	return false
}

// withSession returns a copy of hc that sends the session's cookies to its
// site (and only there, also across redirects).
func withSession(hc *httpx.Client, ss *SiteSession) *httpx.Client {
	jar, _ := cookiejar.New(nil)
	for _, c := range ss.Cookies {
		host := strings.TrimPrefix(c.Domain, ".")
		u := &url.URL{Scheme: "https", Host: host, Path: "/"}
		hc := &http.Cookie{Name: c.Name, Value: c.Value, Domain: host, Path: c.Path, Secure: c.Secure, HttpOnly: c.HTTPOnly}
		jar.SetCookies(u, []*http.Cookie{hc})
	}
	c := *hc
	h := *hc.HTTP
	h.Jar = jar
	c.HTTP = &h
	if ss.UserAgent != "" {
		c.UserAgent = ss.UserAgent
	}
	return &c
}

func today() string { return time.Now().UTC().Format("2006-01-02") }

func pausedUntil(ss *SiteSession) bool {
	t, err := time.Parse(time.RFC3339, ss.PausedUntil)
	return err == nil && t.After(time.Now())
}

// sessionPacer spaces out logged-in requests to one site at irregular,
// human-like intervals, so an account is less likely to be flagged.
type sessionPacer struct {
	mu   sync.Mutex
	next map[string]time.Time
}

// SessionPacing scales the waits between logged-in requests; tests set it
// to 0.
var SessionPacing = 1.0

func (p *sessionPacer) wait(ctx context.Context, domain string, interval int) error {
	d := time.Duration(float64(interval) * (0.8 + 0.7*rand.Float64()) * SessionPacing * float64(time.Second))
	p.mu.Lock()
	if p.next == nil {
		p.next = map[string]time.Time{}
	}
	now := time.Now()
	at := p.next[domain]
	if at.Before(now) {
		at = now
	}
	p.next[domain] = at.Add(d)
	p.mu.Unlock()
	select {
	case <-time.After(time.Until(at)):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// sessionBlocked is returned while a login is paused or used up for today.
type sessionBlocked struct{ msg string }

func (e *sessionBlocked) Error() string { return e.msg }

// useSession reserves one logged-in page load: it refuses while the login
// is paused or today's cap is reached, counts the load and waits for the
// site's interval.
func (s *Server) useSession(ctx context.Context, domain string) error {
	sessionsMu.Lock()
	ss := s.siteSessions(ctx)
	var cur *SiteSession
	for i := range ss {
		if ss[i].Domain == domain {
			cur = &ss[i]
		}
	}
	if cur == nil {
		sessionsMu.Unlock()
		return errors.New("the login was removed")
	}
	name := sessionName(cur)
	interval, dailyCap := cur.limits()
	if pausedUntil(cur) {
		t, _ := time.Parse(time.RFC3339, cur.PausedUntil)
		sessionsMu.Unlock()
		return &sessionBlocked{"the " + name + " login is paused until " + t.Local().Format("Jan 2 15:04") + " (" + cur.PauseReason +
			"). Do not retry; ask the investigator to open the page in their own browser (request_visit) instead."}
	}
	if cur.Day != today() {
		cur.Day, cur.DayCount = today(), 0
	}
	if cur.DayCount >= dailyCap {
		sessionsMu.Unlock()
		return &sessionBlocked{"the " + name + " login has read its " + strconv.Itoa(dailyCap) +
			" pages for today. It continues tomorrow; until then ask the investigator to open the page in their own browser (request_visit)."}
	}
	cur.DayCount++
	s.saveSiteSessions(context.WithoutCancel(ctx), ss)
	sessionsMu.Unlock()
	return s.sessionPace.wait(ctx, domain, interval)
}

// sessionOutcome records how a logged-in page load went. A security check
// or rate limit pauses the login: retrying through warnings is what turns
// a soft flag into a ban.
func (s *Server) sessionOutcome(ctx context.Context, domain, status, pauseReason string, pause time.Duration) {
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	ss := s.siteSessions(ctx)
	for i := range ss {
		if ss[i].Domain == domain {
			ss[i].LastUsed = time.Now().UTC().Format(time.RFC3339)
			ss[i].LastStatus = status
			if pause > 0 {
				ss[i].PausedUntil = time.Now().Add(pause).UTC().Format(time.RFC3339)
				ss[i].PauseReason = pauseReason
			}
		}
	}
	s.saveSiteSessions(context.WithoutCancel(ctx), ss)
}

// Pauses after a warning from a site.
var (
	PauseAfterRateLimit = time.Hour
	PauseAfterChallenge = 12 * time.Hour
)

var challengeText = []string{"unusual activity", "suspicious activity", "automated behavior", "automated activity", "rate limit exceeded",
	"confirm it's you", "confirm it\u2019s you", "verify you're human", "verify you are human", "are you a robot", "help us confirm",
	"temporarily blocked", "temporarily restricted", "your account has been locked", "your account has been suspended", "too many requests",
	// Bot walls (Cloudflare, Akamai, PerimeterX, DataDome) in front of directory and people-search sites.
	"checking your browser", "checking if the site connection is secure", "enable javascript and cookies to continue",
	"attention required!", "press & hold", "access to this page has been denied", "please verify you are a human"}

var challengeHTML = []string{"g-recaptcha", "h-captcha", "hcaptcha.com/", "arkoselabs.com", "funcaptcha", "challenges.cloudflare.com",
	"captcha-delivery.com", "px-captcha", "_cf_chl_opt"}

// detectChallenge reports why a logged-in page looks like a security check
// or a rate limit, with how long to pause the login; "" if it does not.
func detectChallenge(domain string, status int, finalURL, html, text string) (string, time.Duration) {
	if status == 429 {
		return "the site answered 429 Too Many Requests", PauseAfterRateLimit
	}
	if u, err := url.Parse(finalURL); err == nil {
		if site := siteFor(domain); site != nil {
			p := strings.ToLower(u.Path)
			for _, c := range site.Challenge {
				if p == c || strings.HasPrefix(p, c+"/") {
					return "the site showed a security check (" + u.Path + ")", PauseAfterChallenge
				}
			}
		}
	}
	// Only short pages: a long profile may quote these words in a post.
	if len(text) < 2500 {
		lt := strings.ToLower(text)
		for _, m := range challengeText {
			if strings.Contains(lt, m) {
				return "the site said \"" + m + "\"", PauseAfterChallenge
			}
		}
		lh := strings.ToLower(html)
		for _, m := range challengeHTML {
			if strings.Contains(lh, m) {
				return "the site showed a captcha", PauseAfterChallenge
			}
		}
	}
	return "", 0
}

// --- API ------------------------------------------------------------------------

// requireWebAdmin allows site session management only to admins in the web
// UI: API tokens (and so AI clients) may use sessions but never see, add or
// replace them.
func requireWebAdmin(w http.ResponseWriter, r *http.Request) bool {
	a := actorFrom(r.Context())
	if !a.Admin || a.Via != "web" {
		writeError(w, http.StatusForbidden, "site logins can only be managed by an admin in the web interface")
		return false
	}
	return true
}

func (s *Server) handleListSiteSessions(w http.ResponseWriter, r *http.Request) {
	views := []SiteSessionView{}
	for _, ss := range s.siteSessions(r.Context()) {
		views = append(views, ss.view())
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": views, "sites": sessionSites, "browser": s.browserPath() != ""})
}

func (s *Server) handlePutSiteSession(w http.ResponseWriter, r *http.Request) {
	if !requireWebAdmin(w, r) {
		return
	}
	domain := sessionDomain(urlParam(r, "domain"))
	if !validDomain(domain) {
		writeError(w, http.StatusBadRequest, "enter a site domain such as x.com")
		return
	}
	var body struct {
		Cookies         string `json:"cookies"`
		Label           string `json:"label"`
		UserAgent       string `json:"user_agent"`
		Proxy           string `json:"proxy"`
		IntervalSeconds int    `json:"interval_seconds"`
		DailyCap        int    `json:"daily_cap"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	body.Proxy = strings.TrimSpace(body.Proxy)
	if body.Proxy != "" {
		pu, err := url.Parse(body.Proxy)
		if err != nil || pu.Host == "" || (pu.Scheme != "http" && pu.Scheme != "https" && pu.Scheme != "socks5" && pu.Scheme != "socks5h") {
			writeError(w, http.StatusBadRequest, "the proxy must look like socks5://host:port or http://host:port")
			return
		}
	}
	if body.IntervalSeconds < 0 || body.IntervalSeconds > 3600 || body.DailyCap < 0 || body.DailyCap > 10000 {
		writeError(w, http.StatusBadRequest, "the interval must be 0 to 3600 seconds and the daily cap 0 to 10000 pages")
		return
	}
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	ss := s.siteSessions(r.Context())
	idx := -1
	for i := range ss {
		if ss[i].Domain == domain {
			idx = i
		}
	}
	if strings.TrimSpace(body.Cookies) == "" && idx >= 0 {
		// Only the label or user agent changes.
		ss[idx].Label = strings.TrimSpace(body.Label)
		ss[idx].UserAgent = strings.TrimSpace(body.UserAgent)
		ss[idx].Proxy, ss[idx].IntervalSeconds, ss[idx].DailyCap = body.Proxy, body.IntervalSeconds, body.DailyCap
	} else {
		cookies, err := parseCookies(body.Cookies, domain)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		n := SiteSession{Domain: domain, Label: strings.TrimSpace(body.Label), Cookies: cookies,
			UserAgent: strings.TrimSpace(body.UserAgent), AddedAt: time.Now().UTC().Format(time.RFC3339),
			Proxy: body.Proxy, IntervalSeconds: body.IntervalSeconds, DailyCap: body.DailyCap}
		// A new login starts with a new browser profile.
		s.removeProfile(domain)
		s.pages.clear(domain + "|")
		if idx >= 0 {
			n.Day, n.DayCount = ss[idx].Day, ss[idx].DayCount // today's count stays with the site
			ss[idx] = n
		} else {
			ss = append(ss, n)
			idx = len(ss) - 1
		}
	}
	if err := s.saveSiteSessions(r.Context(), ss); err != nil {
		s.writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ss[idx].view())
}

func (s *Server) handleDeleteSiteSession(w http.ResponseWriter, r *http.Request) {
	if !requireWebAdmin(w, r) {
		return
	}
	domain := sessionDomain(urlParam(r, "domain"))
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	ss := s.siteSessions(r.Context())
	kept := ss[:0]
	for _, x := range ss {
		if x.Domain != domain {
			kept = append(kept, x)
		}
	}
	if err := s.saveSiteSessions(r.Context(), kept); err != nil {
		s.writeStoreError(w, err)
		return
	}
	s.removeProfile(domain)
	s.pages.clear(domain + "|")
	w.WriteHeader(http.StatusNoContent)
}

// handleResumeSiteSession lifts a pause after a security check, once the
// investigator has looked at the account in their browser.
func (s *Server) handleResumeSiteSession(w http.ResponseWriter, r *http.Request) {
	if !requireWebAdmin(w, r) {
		return
	}
	domain := sessionDomain(urlParam(r, "domain"))
	sessionsMu.Lock()
	defer sessionsMu.Unlock()
	ss := s.siteSessions(r.Context())
	for i := range ss {
		if ss[i].Domain == domain {
			ss[i].PausedUntil, ss[i].PauseReason, ss[i].LastStatus = "", "", ""
			if err := s.saveSiteSessions(r.Context(), ss); err != nil {
				s.writeStoreError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, ss[i].view())
			return
		}
	}
	writeError(w, http.StatusNotFound, "no login saved for "+domain)
}

// handleTestSiteSession opens a page of the site that needs a login and
// reports whether the session was accepted.
func (s *Server) handleTestSiteSession(w http.ResponseWriter, r *http.Request) {
	if !requireWebAdmin(w, r) {
		return
	}
	ctx := r.Context()
	domain := sessionDomain(urlParam(r, "domain"))
	ss := s.sessionFor(ctx, domain)
	if ss == nil || ss.Domain != domain {
		writeError(w, http.StatusNotFound, "no login saved for "+domain)
		return
	}
	target := "https://" + domain + "/"
	if site := siteFor(domain); site != nil {
		target = site.TestURL
	}
	p, err := s.readPage(ctx, target, "", 2000, "auto", true)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	ok := p.Warning == ""
	msg := "Logged in: " + firstNonEmpty(p.Title, p.FinalURL)
	if !ok {
		msg = p.Warning
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "message": msg, "rendered": p.Rendered, "final_url": p.FinalURL, "title": p.Title})
}
