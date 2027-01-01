//go:build live

package accounts

// Live checks against the real services. Run from a normal network with:
//
//	go test -tags live -run TestLive ./internal/scan/accounts/ -v
//
// Sites change and rate-limit; a failure here means the service definition in
// services.json needs attention. A site that blocks the request or does not
// answer is skipped, because that says nothing about the definition.

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// unavailable matches errors that come from the network the test runs in.
var unavailable = regexp.MustCompile(`^(blocked|rate limited|timeout|server error)`)

func TestLive(t *testing.T) {
	reg, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	c, _ := httpx.New(httpx.Options{Timeout: 20 * time.Second,
		UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"})
	for _, s := range reg.Services() {
		t.Run(s.Name, func(t *testing.T) {
			t.Parallel()
			var last *httpx.Response
			sc := &Scanner{Client: c, onResponse: func(r *httpx.Response) { last = r }}
			check := func(user, want string) Result {
				last = nil
				r := sc.Check(context.Background(), s, user)
				if r.Status == want {
					return r
				}
				if r.Status == StatusError && unavailable.MatchString(r.Error) {
					t.Skipf("UNAVAILABLE %s: %s", s.Name, r.Error)
				}
				t.Errorf("BROKEN %s: user %q is %s, want %s. %s", s.Name, user, r.Status, want, r.Error)
				if last != nil {
					body := strings.Join(strings.Fields(string(last.Body)), " ")
					t.Logf("%s answered HTTP %d, %s, from %s: %.300q", s.Name, last.StatusCode, last.Header.Get("Content-Type"), last.FinalURL, body)
				}
				return r
			}
			if r := check(s.Test, StatusFound); r.Status == StatusFound {
				t.Logf("found %s: name=%q bio=%.40q avatar=%t fields=%v", r.URL, r.DisplayName, r.Bio, r.AvatarURL != "", r.Fields)
			}
			check(missingUser, StatusNotFound)
		})
	}
}
