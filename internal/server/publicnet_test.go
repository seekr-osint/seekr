package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
	"github.com/seekr-osint/seekr/internal/scan/tools"
	"github.com/seekr-osint/seekr/internal/store"
)

// publicTestHost makes "public.test" stand for a site on the internet that is
// served by the local server at raw, and returns its URL there. Other local
// addresses stay refused.
func publicTestHost(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	old := dialPublic
	dialPublic = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "public.test:"+u.Port() {
			return (&net.Dialer{}).DialContext(ctx, network, u.Host)
		}
		return old(ctx, network, addr)
	}
	t.Cleanup(func() { dialPublic = old })
	return "http://public.test:" + u.Port()
}

func privateServer(t *testing.T) (*httptest.Server, *atomic.Int32) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Write([]byte("internal"))
	}))
	t.Cleanup(ts.Close)
	return ts, &hits
}

// A name that passed publicHost may resolve to a private address when the
// connection is made (DNS rebinding). "localhost" stands for such a name: the
// clients below are used without the publicHost check.
func TestPublicConnectionsRefusePrivateAddresses(t *testing.T) {
	ts, hits := privateServer(t)
	rebound := strings.Replace(ts.URL, "127.0.0.1", "localhost", 1)
	hc, err := httpx.New(httpx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := publicOnly(publicOnly(hc)).Get(context.Background(), rebound, nil); err == nil || !strings.Contains(err.Error(), "private address") {
		t.Errorf("client: err = %v", err)
	}

	addr, stop, err := startPublicProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	viaProxy := &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse("http://" + addr) }}}
	for _, target := range []string{rebound, strings.Replace(rebound, "http:", "https:", 1)} { // plain and CONNECT
		resp, err := viaProxy.Get(target)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadGateway {
				t.Errorf("proxy %s: HTTP %d", target, resp.StatusCode)
			}
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the private server was reached %d times", n)
	}
	if resp, err := hc.Get(context.Background(), ts.URL, nil); err != nil || resp.StatusCode != 200 {
		t.Fatalf("the original client was changed: %v", err)
	}
}

func TestPublicProxyRelays(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("hello " + r.Host)) })
	plain, secure := httptest.NewServer(h), httptest.NewTLSServer(h)
	defer plain.Close()
	defer secure.Close()
	addr, stop, err := startPublicProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, ts := range []*httptest.Server{plain, secure} {
		target := publicTestHost(t, ts.URL)
		tr := ts.Client().Transport.(*http.Transport).Clone()
		tr.Proxy = func(*http.Request) (*url.URL, error) { return url.Parse("http://" + addr) }
		if ts == secure {
			target = strings.Replace(target, "http:", "https:", 1)
			tr.TLSClientConfig.ServerName = "example.com"
		}
		resp, err := (&http.Client{Transport: tr}).Get(target)
		if err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 100)
		n, _ := resp.Body.Read(b)
		resp.Body.Close()
		if !strings.HasPrefix(string(b[:n]), "hello public.test:") {
			t.Errorf("%s: %q", target, b[:n])
		}
		tr.CloseIdleConnections()
	}
}

func TestAPIClientsCannotFetchPrivateAddresses(t *testing.T) {
	ts, hits := privateServer(t)
	e := newEnv(t, nil)
	var tok map[string]any
	e.do("POST", "/api/tokens", map[string]any{"name": "ai", "scope": "write"}, &tok)
	secret := tok["secret"].(string)
	host := strings.TrimPrefix(ts.URL, "http://")
	oldFmt := tools.MastodonFmt
	tools.MastodonFmt = "http://%s"
	t.Cleanup(func() { tools.MastodonFmt = oldFmt })
	for name, args := range map[string]map[string]any{
		"read_page":          {"url": ts.URL},
		"document_metadata":  {"url": ts.URL},
		"social_connections": {"network": "mastodon", "handle": "admin@" + host},
	} {
		r := e.mcp(secret, toolCall(1, name, args))
		res, _ := r["result"].(map[string]any)
		if res == nil || res["isError"] != true {
			t.Errorf("%s: %v", name, r)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("the private server was reached %d times", n)
	}
	// A person in the web interface may fetch any address.
	if code := e.do("POST", "/api/tools/document", map[string]any{"url": ts.URL}, nil); code != 200 || hits.Load() != 1 {
		t.Fatalf("web: HTTP %d, %d hits", code, hits.Load())
	}
}

func TestOrganizationsHidePeopleOfMembersOnlyCases(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	st := e.server.Store
	hidden := store.Person{Name: "Hidden", Tags: store.StringList{"informant"}}
	open := store.Person{Name: "Open", Tags: store.StringList{"public"}}
	org := store.Organization{Name: "Acme"}
	c := store.Case{Name: "Secret", Visibility: "members"}
	for _, err := range []error{st.CreatePerson(ctx, &hidden), st.CreatePerson(ctx, &open), st.CreateOrganization(ctx, &org), st.CreateCase(ctx, &c)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{hidden.ID, open.ID} {
		if err := st.CreateMembership(ctx, &store.Membership{OrgID: org.ID, PersonID: p, Role: "r-" + p}); err != nil {
			t.Fatal(err)
		}
	}
	acc := &store.Access{HiddenCases: map[string]bool{c.ID: true}, HiddenPeople: map[string]bool{hidden.ID: true}}
	as := func(acc *store.Access, h http.HandlerFunc, method string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/", nil)
		rc := chi.NewRouteContext()
		rc.URLParams.Add("id", org.ID)
		r = r.WithContext(context.WithValue(WithActor(ctx, &Actor{Name: "eve", Via: "web", Scope: store.ScopeWrite, Access: acc}), chi.RouteCtxKey, rc))
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	if b := as(acc, e.server.handleGetOrg, "GET").Body.String(); strings.Contains(b, hidden.ID) || !strings.Contains(b, open.ID) || !strings.Contains(b, `"member_count":1`) {
		t.Errorf("get: %s", b)
	}
	if b := as(acc, e.server.handleListOrgs, "GET").Body.String(); !strings.Contains(b, `"member_count":1`) {
		t.Errorf("list: %s", b)
	}
	if b := as(acc, e.server.handleTags, "GET").Body.String(); strings.Contains(b, "informant") || !strings.Contains(b, "public") {
		t.Errorf("tags: %s", b)
	}
	if w := as(acc, e.server.handleDeleteOrg, "DELETE"); w.Code != http.StatusForbidden {
		t.Errorf("delete by non-member: %d", w.Code)
	}
	if b := as(nil, e.server.handleGetOrg, "GET").Body.String(); !strings.Contains(b, hidden.ID) || !strings.Contains(b, `"member_count":2`) {
		t.Errorf("admin get: %s", b)
	}
	if w := as(nil, e.server.handleDeleteOrg, "DELETE"); w.Code != http.StatusNoContent {
		t.Errorf("admin delete: %d", w.Code)
	}
}
