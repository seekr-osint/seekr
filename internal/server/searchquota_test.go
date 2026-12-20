package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPeriodBounds(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 30, 0, 0, time.Local) // a Thursday
	for _, c := range []struct{ period, start, end string }{
		{"day", "2026-12-10", "2026-12-11"},
		{"week", "2026-12-07", "2026-12-14"},
		{"month", "2026-12-01", "2027-01-01"},
	} {
		s, e := periodBounds(now, c.period)
		if s.Format("2006-01-02") != c.start || e.Format("2006-01-02") != c.end {
			t.Errorf("%s: %v – %v", c.period, s, e)
		}
	}
	// Sunday belongs to the week that started on Monday.
	if s, _ := periodBounds(time.Date(2026, 12, 13, 23, 0, 0, 0, time.Local), "week"); s.Format("2006-01-02") != "2026-12-07" {
		t.Errorf("sunday: %v", s)
	}
}

func TestSearchQuota(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()
	if code := e.do(http.MethodPut, "/api/settings", map[string]any{"brave_search_limit": "abc"}, nil); code != http.StatusBadRequest {
		t.Errorf("invalid limit accepted: %d", code)
	}
	if code := e.do(http.MethodPut, "/api/settings", map[string]any{"brave_search_period": "year"}, nil); code != http.StatusBadRequest {
		t.Errorf("invalid period accepted: %d", code)
	}
	if code := e.do(http.MethodPut, "/api/settings", map[string]any{"brave_search_limit": "2", "brave_search_period": "week"}, nil); code != http.StatusOK {
		t.Fatalf("save limit: %d", code)
	}
	s := e.server
	for i := 0; i < 2; i++ {
		if err := s.searchQuota(ctx, "Brave API"); err != nil {
			t.Fatalf("request %d refused: %v", i, err)
		}
	}
	if err := s.searchQuota(ctx, "Brave API"); err == nil || !strings.Contains(err.Error(), "2 of 2 this week") {
		t.Errorf("expected limit error, got %v", err)
	}
	if err := s.searchQuota(ctx, "SearXNG"); err != nil {
		t.Errorf("SearXNG has no limit: %v", err)
	}
	var usage []SearchUsage
	e.do(http.MethodGet, "/api/search/usage", nil, &usage)
	if len(usage) != 2 || usage[0].Engine != "Brave API" || usage[0].Used != 2 || usage[0].Limit != 2 || usage[0].Period != "week" {
		t.Errorf("usage: %+v", usage)
	}
	// A count from an earlier period no longer applies.
	s.Store.SetSetting(ctx, "brave_search_usage", "12345 99")
	if err := s.searchQuota(ctx, "Brave API"); err != nil {
		t.Errorf("old period should not count: %v", err)
	}
	// Raising the limit lets searches through again; 0 means no limit.
	e.do(http.MethodPut, "/api/settings", map[string]any{"brave_search_limit": "0"}, nil)
	for i := 0; i < 5; i++ {
		if err := s.searchQuota(ctx, "Brave API"); err != nil {
			t.Fatalf("no limit: %v", err)
		}
	}
}
