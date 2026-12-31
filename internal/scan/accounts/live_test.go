//go:build live

package accounts

// Live checks against the real services. Run from a normal network with:
//
//	go test -tags live -run TestLive ./internal/scan/accounts/ -v
//
// Sites change and rate-limit; a failure here means the service definition in
// services.json needs attention (or the site blocked the request).

import (
	"context"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

func TestLive(t *testing.T) {
	reg, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	c, _ := httpx.New(httpx.Options{Timeout: 20 * time.Second,
		UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:128.0) Gecko/20100101 Firefox/128.0"})
	sc := &Scanner{Client: c}
	for _, s := range reg.Services() {
		s := s
		t.Run(s.Name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if r := sc.Check(ctx, s, s.Test); r.Status != StatusFound {
				t.Errorf("existing user %q: %s %s", s.Test, r.Status, r.Error)
			} else {
				t.Logf("found %s: name=%q bio=%.40q avatar=%t fields=%v", r.URL, r.DisplayName, r.Bio, r.AvatarURL != "", r.Fields)
			}
			missing := "zq8xkv3nonexist77"
			if r := sc.Check(ctx, s, missing); r.Status != StatusNotFound {
				t.Errorf("missing user: %s %s", r.Status, r.Error)
			}
		})
	}
}
