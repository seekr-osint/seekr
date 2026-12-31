package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/seekr-osint/seekr/internal/store"
)

// Single sign-on with OpenID Connect (authorization code flow with PKCE),
// written against the standard library. It is off until an admin configures an
// issuer in Settings.
//
// Trust model: the ID token is received directly from the provider's token
// endpoint over TLS, so its signature is not checked (OIDC Core 3.1.3.7). The
// issuer, audience, expiry and nonce are checked. Accounts are matched by
// username (preferred_username, else the email's first part); SSO never creates
// an admin. An admin can restrict sign-in to one email domain.

const oidcStateTTL = 10 * time.Minute

type oidcPending struct {
	verifier, nonce, redirect string
	expires                   time.Time
}

// oidcStates holds sign-ins that started and are waiting for the provider.
type oidcStates struct {
	mu sync.Mutex
	m  map[string]oidcPending
}

func randomString(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (o *oidcStates) add(p oidcPending) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.m == nil {
		o.m = map[string]oidcPending{}
	}
	now := time.Now()
	for k, v := range o.m {
		if now.After(v.expires) {
			delete(o.m, k)
		}
	}
	state := randomString(24)
	o.m[state] = p
	return state
}

// take returns and removes a pending sign-in. A state works once.
func (o *oidcStates) take(state string) (oidcPending, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	p, ok := o.m[state]
	delete(o.m, state)
	return p, ok && time.Now().Before(p.expires)
}

type oidcConfig struct {
	Enabled      bool
	Issuer       string
	ClientID     string
	ClientSecret string
	Name         string
	AutoCreate   bool
	AllowDomain  string
}

func (s *Server) oidcSettings(ctx context.Context) oidcConfig {
	g := func(k string) string { return s.Store.GetSetting(ctx, k, "") }
	c := oidcConfig{
		Enabled:      g("oidc_enabled") == "1",
		Issuer:       strings.TrimRight(g("oidc_issuer"), "/"),
		ClientID:     g("oidc_client_id"),
		ClientSecret: g("oidc_client_secret"),
		Name:         g("oidc_name"),
		AutoCreate:   g("oidc_auto_create") == "1",
		AllowDomain:  strings.ToLower(strings.TrimPrefix(g("oidc_allowed_domain"), "@")),
	}
	if c.Name == "" {
		c.Name = "Single sign-on"
	}
	return c
}

// oidcUsable reports whether SSO can run.
func (c oidcConfig) usable() bool {
	return c.Enabled && c.Issuer != "" && c.ClientID != "" && c.ClientSecret != ""
}

type oidcMeta struct {
	Issuer        string `json:"issuer"`
	Authorization string `json:"authorization_endpoint"`
	Token         string `json:"token_endpoint"`
}

// oidcHTTP talks to the provider. It refuses redirects, which could send the
// request to another host, and it will not connect to link-local addresses
// (cloud metadata services live there). Loopback stays allowed for local
// providers.
var oidcHTTP = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if ip.IP.IsLinkLocalUnicast() || ip.IP.IsLinkLocalMulticast() || ip.IP.IsUnspecified() {
					return nil, errors.New("the provider address is not allowed")
				}
			}
			var d net.Dialer
			return d.DialContext(ctx, network, addr)
		},
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// checkIssuerURL requires https, except for a local development address.
func checkIssuerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("the issuer must be a full URL, such as https://login.example.org")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1") {
		return nil
	}
	return errors.New("the issuer must use https")
}

// fetchOIDCMeta reads the provider's discovery document and checks it names
// the same issuer.
func fetchOIDCMeta(ctx context.Context, issuer string) (oidcMeta, error) {
	var m oidcMeta
	if err := checkIssuerURL(issuer); err != nil {
		return m, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return m, err
	}
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		return m, fmt.Errorf("could not reach the provider: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return m, fmt.Errorf("the provider's discovery document returned %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m); err != nil {
		return m, fmt.Errorf("the discovery document is not valid JSON: %w", err)
	}
	if strings.TrimRight(m.Issuer, "/") != issuer {
		return m, errors.New("the provider names a different issuer than the one configured")
	}
	if m.Authorization == "" || m.Token == "" {
		return m, errors.New("the discovery document lacks the authorization or token endpoint")
	}
	return m, checkIssuerURL(m.Token)
}

// oidcRedirectURI is this server's callback, built from the request.
func oidcRedirectURI(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/api/auth/oidc/callback"
}

// handleOIDCStart sends the browser to the provider.
func (s *Server) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	cfg := s.oidcSettings(r.Context())
	if !cfg.usable() {
		writeError(w, http.StatusNotFound, "single sign-on is not set up")
		return
	}
	meta, err := fetchOIDCMeta(r.Context(), cfg.Issuer)
	if err != nil {
		http.Redirect(w, r, "/?sso=error", http.StatusFound)
		return
	}
	verifier := randomString(48)
	sum := sha256.Sum256([]byte(verifier))
	pending := oidcPending{
		verifier: verifier,
		nonce:    randomString(24),
		redirect: oidcRedirectURI(r),
		expires:  time.Now().Add(oidcStateTTL),
	}
	state := s.oidc.add(pending)
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", pending.redirect)
	q.Set("scope", "openid email profile")
	q.Set("state", state)
	q.Set("nonce", pending.nonce)
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
	q.Set("code_challenge_method", "S256")
	http.Redirect(w, r, meta.Authorization+"?"+q.Encode(), http.StatusFound)
}

// idClaims are the ID token fields seekr uses.
type idClaims struct {
	Issuer            string          `json:"iss"`
	Audience          json.RawMessage `json:"aud"`
	Expires           int64           `json:"exp"`
	Nonce             string          `json:"nonce"`
	Subject           string          `json:"sub"`
	Email             string          `json:"email"`
	EmailVerified     *bool           `json:"email_verified"`
	PreferredUsername string          `json:"preferred_username"`
}

func (c idClaims) audienceHas(id string) bool {
	var one string
	if json.Unmarshal(c.Audience, &one) == nil {
		return one == id
	}
	var many []string
	if json.Unmarshal(c.Audience, &many) == nil {
		for _, a := range many {
			if a == id {
				return true
			}
		}
	}
	return false
}

// parseIDToken reads the claims of an ID token received from the token endpoint.
func parseIDToken(token string) (idClaims, error) {
	var c idClaims
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return c, errors.New("the ID token is malformed")
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return c, errors.New("the ID token is malformed")
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, errors.New("the ID token is malformed")
	}
	return c, nil
}

// handleOIDCCallback exchanges the code, checks the ID token and signs the
// matching local account in.
func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	fail := func(reason string) {
		s.Log.Info("sso sign-in refused", "reason", reason)
		http.Redirect(w, r, "/?sso=error", http.StatusFound)
	}
	q := r.URL.Query()
	if q.Get("error") != "" {
		fail("provider returned " + q.Get("error"))
		return
	}
	pending, ok := s.oidc.take(q.Get("state"))
	if !ok || q.Get("code") == "" {
		fail("unknown or expired sign-in")
		return
	}
	ctx := r.Context()
	cfg := s.oidcSettings(ctx)
	if !cfg.usable() {
		fail("sso is off")
		return
	}
	meta, err := fetchOIDCMeta(ctx, cfg.Issuer)
	if err != nil {
		fail(err.Error())
		return
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", q.Get("code"))
	form.Set("redirect_uri", pending.redirect)
	form.Set("client_id", cfg.ClientID)
	form.Set("client_secret", cfg.ClientSecret)
	form.Set("code_verifier", pending.verifier)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, meta.Token, strings.NewReader(form.Encode()))
	if err != nil {
		fail(err.Error())
		return
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		fail("token request failed: " + err.Error())
		return
	}
	defer resp.Body.Close()
	var tok struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok)
	if resp.StatusCode != http.StatusOK || tok.IDToken == "" {
		fail("token exchange refused: " + tok.Error)
		return
	}
	claims, err := parseIDToken(tok.IDToken)
	switch {
	case err != nil:
		fail(err.Error())
	case strings.TrimRight(claims.Issuer, "/") != cfg.Issuer:
		fail("ID token from another issuer")
	case !claims.audienceHas(cfg.ClientID):
		fail("ID token for another client")
	case time.Now().Unix() > claims.Expires+120:
		fail("ID token expired")
	case claims.Nonce != pending.nonce:
		fail("nonce mismatch")
	default:
		s.finishSSO(w, r, cfg, claims)
		return
	}
}

// finishSSO picks the local account for a verified sign-in and starts its session.
func (s *Server) finishSSO(w http.ResponseWriter, r *http.Request, cfg oidcConfig, c idClaims) {
	ctx := r.Context()
	email := strings.ToLower(strings.TrimSpace(c.Email))
	if cfg.AllowDomain != "" {
		at := strings.LastIndex(email, "@")
		if at < 0 || email[at+1:] != cfg.AllowDomain || c.EmailVerified == nil || !*c.EmailVerified {
			s.Log.Info("sso sign-in refused", "reason", "email domain not allowed")
			http.Redirect(w, r, "/?sso=error", http.StatusFound)
			return
		}
	}
	name := strings.TrimSpace(c.PreferredUsername)
	if name == "" && email != "" {
		name = strings.SplitN(email, "@", 2)[0]
	}
	if name == "" {
		name = c.Subject
	}
	u, err := s.Store.GetUserByName(ctx, name)
	if err != nil {
		if !cfg.AutoCreate {
			s.Log.Info("sso sign-in refused", "reason", "no local account", "user", name)
			http.Redirect(w, r, "/?sso=no-account", http.StatusFound)
			return
		}
		// A random password nobody knows: the account signs in through SSO only.
		pw := randomString(32)
		hash, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
		if err != nil {
			http.Redirect(w, r, "/?sso=error", http.StatusFound)
			return
		}
		u = store.User{Username: name, PasswordHash: string(hash), Role: store.RoleMember}
		if err := s.Store.CreateUser(ctx, &u); err != nil {
			http.Redirect(w, r, "/?sso=error", http.StatusFound)
			return
		}
	}
	if err := s.startSession(w, r, u); err != nil {
		http.Redirect(w, r, "/?sso=error", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}

// handleGetOIDC and handleSetOIDC configure SSO for admins.
func (s *Server) handleGetOIDC(w http.ResponseWriter, r *http.Request) {
	cfg := s.oidcSettings(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":           cfg.Enabled,
		"issuer":            cfg.Issuer,
		"client_id":         cfg.ClientID,
		"client_secret_set": cfg.ClientSecret != "",
		"name":              cfg.Name,
		"auto_create":       cfg.AutoCreate,
		"allowed_domain":    cfg.AllowDomain,
		"redirect_uri":      oidcRedirectURI(r),
	})
}

func (s *Server) handleSetOIDC(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled       bool    `json:"enabled"`
		Issuer        string  `json:"issuer"`
		ClientID      string  `json:"client_id"`
		ClientSecret  *string `json:"client_secret"`
		Name          string  `json:"name"`
		AutoCreate    bool    `json:"auto_create"`
		AllowedDomain string  `json:"allowed_domain"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	ctx := r.Context()
	issuer := strings.TrimRight(strings.TrimSpace(body.Issuer), "/")
	if body.Enabled {
		if issuer == "" || strings.TrimSpace(body.ClientID) == "" {
			writeError(w, http.StatusBadRequest, "issuer and client ID are required")
			return
		}
		if _, err := fetchOIDCMeta(ctx, issuer); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	yn := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	st := s.Store
	_ = st.SetSetting(ctx, "oidc_enabled", yn(body.Enabled))
	_ = st.SetSetting(ctx, "oidc_issuer", issuer)
	_ = st.SetSetting(ctx, "oidc_client_id", strings.TrimSpace(body.ClientID))
	if body.ClientSecret != nil && *body.ClientSecret != "" {
		_ = st.SetSetting(ctx, "oidc_client_secret", *body.ClientSecret)
	}
	name := strings.TrimSpace(body.Name)
	if len(name) > 40 {
		name = name[:40]
	}
	_ = st.SetSetting(ctx, "oidc_name", name)
	_ = st.SetSetting(ctx, "oidc_auto_create", yn(body.AutoCreate))
	_ = st.SetSetting(ctx, "oidc_allowed_domain", strings.ToLower(strings.TrimPrefix(strings.TrimSpace(body.AllowedDomain), "@")))
	s.handleGetOIDC(w, r)
}
