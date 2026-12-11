package sitelists

import (
	"context"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// TestLiveQuality reports how well the converted site lists work: for each
// site, its known account must be found and a random name must not. It
// only reports (run with SEEKR_LIVE=1 -v); set SITELISTS_DIR to reuse
// downloaded lists.
func TestLiveQuality(t *testing.T) {
	if os.Getenv("SEEKR_LIVE") == "" {
		t.Skip("set SEEKR_LIVE=1 to run live checks")
	}
	hc, _ := httpx.New(httpx.Options{Timeout: 12 * time.Second})
	dir := os.Getenv("SITELISTS_DIR")
	if dir == "" {
		dir = t.TempDir()
		for _, l := range Lists {
			if err := Update(context.Background(), hc, dir, l.ID); err != nil {
				t.Fatalf("%s: %v", l.ID, err)
			}
		}
	}
	empty := &accounts.Registry{}
	reg, _ := Load(dir, empty, Options{Enabled: map[string]bool{"sherlock": true, "maigret": true, "whatsmyname": true}, MaigretTop: 500})
	sc := &accounts.Scanner{Client: hc}
	type stat struct{ ok, missed, fp, err int }
	stats := map[string]*stat{}
	var mu sync.Mutex
	sem := make(chan struct{}, 48)
	var wg sync.WaitGroup
	for _, s := range reg.Services() {
		if s.Test == "" {
			continue
		}
		wg.Add(1)
		go func(s *accounts.Service) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx := context.Background()
			a := sc.Check(ctx, s, s.Test)
			b := sc.Check(ctx, s, "noonewouldeverusethis7x9q")
			mu.Lock()
			defer mu.Unlock()
			st := stats[s.Source]
			if st == nil {
				st = &stat{}
				stats[s.Source] = st
			}
			switch {
			case a.Status == accounts.StatusError || b.Status == accounts.StatusError:
				st.err++
			case b.Status == accounts.StatusFound:
				st.fp++
				t.Logf("false positive: %s (%s)", s.Name, s.Source)
			case a.Status == accounts.StatusFound:
				st.ok++
			default:
				st.missed++
			}
		}(s)
	}
	wg.Wait()
	keys := []string{}
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%s: %+v", k, *stats[k])
	}
}
