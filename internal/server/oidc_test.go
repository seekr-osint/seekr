package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// fakeIDToken builds an unsigned JWT with the given claims. seekr does not
// check signatures on tokens from the token endpoint over TLS (see oidc.go).
func fakeIDToken(claims map[string]any) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(claims) + ".sig"
}

func TestOIDCSignIn(t *testing.T) {
	e := newEnv(t, nil)
	var issuer, nonce string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 issuer,
				"authorization_endpoint": issuer + "/authorize",
				"token_endpoint":         issuer + "/token",
			})
		case "/token":
			r.ParseForm()
			if r.PostForm.Get("client_secret") != "shh-secret" || r.PostForm.Get("code_verifier") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				json.NewEncoder(w).Encode(map[string]string{"error": "invalid_client"})
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"id_token": fakeIDToken(map[string]any{
				"iss": issuer, "aud": "seekr-app", "exp": time.Now().Add(time.Hour).Unix(), "nonce": nonce,
				"sub": "42", "preferred_username": "carol", "email": "carol@example.org", "email_verified": true,
			})})
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	issuer = provider.URL

	// Admin configures SSO; the discovery document is checked on save.
	code := e.do("PUT", "/api/auth/oidc", map[string]any{
		"enabled": true, "issuer": issuer, "client_id": "seekr-app", "client_secret": "shh-secret",
		"name": "Acme SSO", "auto_create": true,
	}, nil)
	if code != 200 {
		t.Fatalf("configure: %d", code)
	}
	var info map[string]any
	e.do("GET", "/api/info", nil, &info)
	if sso, _ := info["sso"].(map[string]any); sso["name"] != "Acme SSO" {
		t.Fatalf("info does not advertise SSO: %v", info["sso"])
	}

	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noRedirect.Get(e.srv.URL + "/api/auth/oidc/start")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	if resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc.String(), issuer+"/authorize") {
		t.Fatalf("start: %d %s", resp.StatusCode, loc)
	}
	q := loc.Query()
	state := q.Get("state")
	nonce = q.Get("nonce")
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || state == "" || nonce == "" {
		t.Fatalf("missing PKCE, state or nonce: %v", q)
	}

	// The callback signs the account in, creating it as a member on first sign-in.
	resp, err = noRedirect.Get(e.srv.URL + "/api/auth/oidc/callback?code=abc&state=" + url.QueryEscape(state))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/" {
		t.Fatalf("callback: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	if !strings.Contains(resp.Header.Get("Set-Cookie"), sessionCookie+"=") {
		t.Fatal("no session cookie after SSO sign-in")
	}
	var users []map[string]any
	e.do("GET", "/api/auth/users", nil, &users)
	found := false
	for _, u := range users {
		if u["username"] == "carol" {
			found = true
			if u["role"] != "member" {
				t.Fatalf("SSO account must be a member, got %v", u["role"])
			}
		}
	}
	if !found {
		t.Fatal("SSO did not create the account")
	}

	// A state works once.
	resp, _ = noRedirect.Get(e.srv.URL + "/api/auth/oidc/callback?code=abc&state=" + url.QueryEscape(state))
	resp.Body.Close()
	if resp.Header.Get("Location") != "/?sso=error" {
		t.Fatalf("replayed state accepted: %s", resp.Header.Get("Location"))
	}

	// With an allowed email domain, other domains are refused.
	// The PUT replaces the whole configuration, so send all of it.
	if code := e.do("PUT", "/api/auth/oidc", map[string]any{
		"enabled": true, "issuer": issuer, "client_id": "seekr-app", "name": "Acme SSO",
		"auto_create": true, "allowed_domain": "@example.net",
	}, nil); code != 200 {
		t.Fatalf("set domain: %d", code)
	}
	resp, _ = noRedirect.Get(e.srv.URL + "/api/auth/oidc/start")
	resp.Body.Close()
	loc, _ = url.Parse(resp.Header.Get("Location"))
	nonce = loc.Query().Get("nonce")
	resp, _ = noRedirect.Get(e.srv.URL + "/api/auth/oidc/callback?code=abc&state=" + url.QueryEscape(loc.Query().Get("state")))
	resp.Body.Close()
	if resp.Header.Get("Location") != "/?sso=error" {
		t.Fatalf("other domain accepted: %s", resp.Header.Get("Location"))
	}
	if ct := e.server.Store.GetSetting(t.Context(), "oidc_allowed_domain", ""); ct != "example.net" {
		t.Fatalf("allowed domain not saved: %q", ct)
	}

	// The discovery check refuses an issuer that is not https or localhost.
	if code := e.do("PUT", "/api/auth/oidc", map[string]any{"enabled": true, "issuer": "http://idp.example.org", "client_id": "x"}, nil); code != 400 {
		t.Fatalf("plain http issuer: %d", code)
	}
}
