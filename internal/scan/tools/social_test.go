package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func TestSocialGraphs(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		// Mastodon: two pages of followers via the Link header.
		case p == "/api/v1/accounts/lookup":
			fmt.Fprint(w, `{"id": "7", "acct": "jane", "display_name": "Jane", "url": "https://m.example/@jane", "followers_count": 3, "following_count": 2}`)
		case p == "/api/v1/accounts/7/followers" && r.URL.Query().Get("max_id") == "":
			w.Header().Set("Link", `<`+srv.URL+`/api/v1/accounts/7/followers?limit=80&max_id=2>; rel="next", <x>; rel="prev"`)
			fmt.Fprint(w, `[{"id": "1", "acct": "bob"}, {"id": "2", "acct": "carol@other.social"}]`)
		case p == "/api/v1/accounts/7/followers":
			fmt.Fprint(w, `[{"id": "3", "acct": "dave"}]`)
		case p == "/api/v1/accounts/7/following":
			fmt.Fprint(w, `[{"id": "2", "acct": "carol@other.social"}, {"id": "9", "acct": "erin"}]`)
		// Bluesky
		case strings.HasSuffix(p, "app.bsky.actor.getProfile"):
			fmt.Fprint(w, `{"did": "did:plc:abc", "handle": "jane.bsky.social", "displayName": "Jane", "followersCount": 2, "followsCount": 1}`)
		case strings.HasSuffix(p, "app.bsky.graph.getFollowers"):
			if r.URL.Query().Get("actor") != "did:plc:abc" {
				w.WriteHeader(400)
				return
			}
			if r.URL.Query().Get("cursor") == "" {
				fmt.Fprint(w, `{"followers": [{"handle": "bob.bsky.social"}], "cursor": "c1"}`)
			} else {
				fmt.Fprint(w, `{"followers": [{"handle": "carol.example"}]}`)
			}
		case strings.HasSuffix(p, "app.bsky.graph.getFollows"):
			fmt.Fprint(w, `{"follows": [{"handle": "Carol.example", "displayName": "Carol"}]}`)
		// GitHub
		case p == "/gh/users/jane":
			fmt.Fprint(w, `{"login": "jane", "html_url": "https://github.com/jane", "followers": 1, "following": 1}`)
		case p == "/gh/users/jane/followers":
			fmt.Fprint(w, `[{"login": "bob", "html_url": "https://github.com/bob"}]`)
		case p == "/gh/users/jane/following":
			fmt.Fprint(w, `[{"login": "bob", "html_url": "https://github.com/bob"}]`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	MastodonFmt, BlueskyAPI, GitHubAPI = "http://%s", srv.URL+"/xrpc/", srv.URL+"/gh"
	hc, _ := httpx.New(httpx.Options{Timeout: 5 * time.Second})
	ctx := context.Background()

	g, err := FetchSocialGraph(ctx, hc, "mastodon", "@jane@"+host, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Followers) != 3 || len(g.Following) != 2 || len(g.Mutuals) != 1 || g.Mutuals[0].Handle != "carol@other.social" || g.Followers[0].Handle != "bob@"+host {
		t.Errorf("mastodon: %+v", g)
	}
	if g2, err := FetchSocialGraph(ctx, hc, "mastodon", "http://"+host+"/@jane", ""); err != nil || g2.Account.Handle != "jane@"+host {
		t.Errorf("mastodon by URL: %v %+v", err, g2)
	}
	if _, err := FetchSocialGraph(ctx, hc, "mastodon", "jane", ""); err == nil {
		t.Error("mastodon without instance accepted")
	}

	g, err = FetchSocialGraph(ctx, hc, "bluesky", "https://bsky.app/profile/jane.bsky.social", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Followers) != 2 || len(g.Mutuals) != 1 || g.Mutuals[0].Handle != "carol.example" {
		t.Errorf("bluesky: %+v", g)
	}

	g, err = FetchSocialGraph(ctx, hc, "github", "jane", "")
	if err != nil || len(g.Mutuals) != 1 || g.Account.URL != "https://github.com/jane" {
		t.Errorf("github: %v %+v", err, g)
	}
	if _, err := FetchSocialGraph(ctx, hc, "myspace", "x", ""); err == nil {
		t.Error("unknown network accepted")
	}
}
