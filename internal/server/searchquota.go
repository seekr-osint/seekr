package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// searchQuotaEngines maps the paid search APIs to their settings
// prefix: <prefix>_limit, <prefix>_period and the internal <prefix>_usage.
var searchQuotaEngines = []struct{ engine, prefix string }{
	{"Brave API", "brave_search"},
	{"Google API", "google_search"},
	{"Google Vision", "vision_search"},
}

var searchPeriods = map[string]bool{"day": true, "week": true, "month": true}

func searchQuotaPrefix(engine string) string {
	for _, q := range searchQuotaEngines {
		if q.engine == engine {
			return q.prefix
		}
	}
	return ""
}

// periodBounds returns the calendar day, week (Monday to Sunday) or month
// containing now, in the server's local time.
func periodBounds(now time.Time, period string) (start, end time.Time) {
	y, m, d := now.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch period {
	case "day":
		return day, day.AddDate(0, 0, 1)
	case "week":
		start = day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
		return start, start.AddDate(0, 0, 7)
	default:
		start = time.Date(y, m, 1, 0, 0, 0, 0, now.Location())
		return start, start.AddDate(0, 1, 0)
	}
}

// SearchUsage is an API search engine's usage in the current period.
type SearchUsage struct {
	Engine string    `json:"engine"`
	Used   int       `json:"used"`
	Limit  int       `json:"limit"` // 0 = no limit
	Period string    `json:"period"`
	Resets time.Time `json:"resets"`
}

// searchUsage reads prefix's usage; the caller holds s.searchQuotaMu.
func (s *Server) searchUsage(ctx context.Context, engine, prefix string, now time.Time) SearchUsage {
	period := s.Store.GetSetting(ctx, prefix+"_period", "")
	if !searchPeriods[period] {
		period = "month"
	}
	start, end := periodBounds(now, period)
	u := SearchUsage{Engine: engine, Limit: s.settingInt(ctx, prefix+"_limit", 0), Period: period, Resets: end}
	// Stored as "<period start unix> <count>"; a count from an earlier
	// period (or another period setting) no longer applies.
	if f := strings.Fields(s.Store.GetSetting(ctx, prefix+"_usage", "")); len(f) == 2 {
		if ts, err := strconv.ParseInt(f[0], 10, 64); err == nil && ts == start.Unix() {
			u.Used, _ = strconv.Atoi(f[1])
		}
	}
	return u
}

// searchQuota counts a request to a paid API engine and refuses it when the
// engine's limit for the period is used up. Every request counts, also one
// that fails, since the provider may bill it.
func (s *Server) searchQuota(ctx context.Context, engine string) error {
	prefix := searchQuotaPrefix(engine)
	if prefix == "" {
		return nil
	}
	s.searchQuotaMu.Lock()
	defer s.searchQuotaMu.Unlock()
	now := time.Now()
	u := s.searchUsage(ctx, engine, prefix, now)
	if u.Limit > 0 && u.Used >= u.Limit {
		return fmt.Errorf("search limit reached: %d of %d this %s, resets %s", u.Used, u.Limit, u.Period, u.Resets.Format("2006-01-02 15:04"))
	}
	start, _ := periodBounds(now, u.Period)
	return s.Store.SetSetting(ctx, prefix+"_usage", fmt.Sprintf("%d %d", start.Unix(), u.Used+1))
}

func (s *Server) handleSearchUsage(w http.ResponseWriter, r *http.Request) {
	s.searchQuotaMu.Lock()
	defer s.searchQuotaMu.Unlock()
	out := []SearchUsage{}
	now := time.Now()
	for _, q := range searchQuotaEngines {
		out = append(out, s.searchUsage(r.Context(), q.engine, q.prefix, now))
	}
	out = append(out, s.searchUsage(r.Context(), "AI tokens", "ai_token", now))
	writeJSON(w, http.StatusOK, out)
}

// validateLimitSetting checks the limit and period settings.
func validateLimitSetting(k, v string) error {
	switch {
	case v == "":
	case strings.HasSuffix(k, "_limit"):
		if n, err := strconv.Atoi(v); err != nil || n < 0 {
			return fmt.Errorf("%s must be a whole number (0 or empty = no limit)", k)
		}
	case strings.HasSuffix(k, "_period"):
		if !searchPeriods[v] {
			return fmt.Errorf("%s must be day, week or month", k)
		}
	}
	return nil
}
