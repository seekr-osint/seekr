package server

import (
	"context"
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// schedulerStaleAfter is how long the monitor scheduler may go without a tick
// before health reports it as stale. It ticks every minute.
const schedulerStaleAfter = 5 * time.Minute

// handleHealthz answers load balancers and uptime checks. It reveals only
// whether the server, its database and its scheduler are working.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	status, code := "ok", http.StatusOK
	dbOK := s.Store.Ping(ctx) == nil
	if !dbOK {
		status, code = "error", http.StatusServiceUnavailable
	}
	sched := s.schedulerState(time.Now())
	if sched != "ok" && status == "ok" {
		// A stale scheduler does not stop the web app; report it as degraded.
		status = "degraded"
	}
	writeJSON(w, code, map[string]any{
		"status":            status,
		"database":          map[bool]string{true: "ok", false: "error"}[dbOK],
		"monitor_scheduler": sched,
		"version":           s.Version,
	})
}

// schedulerState is "ok" while the monitor scheduler ticks, "starting" before
// its first tick, and "stale" once it has stopped.
func (s *Server) schedulerState(now time.Time) string {
	last := s.monitorTick.Load()
	if last == 0 {
		return "starting"
	}
	if now.Sub(time.Unix(last, 0)) > schedulerStaleAfter {
		return "stale"
	}
	return "ok"
}

// metricsAllowed admits an admin session, or a bearer token equal to the
// metrics_token setting (for a Prometheus scraper).
func (s *Server) metricsAllowed(r *http.Request) bool {
	if tok := s.Store.GetSetting(r.Context(), "metrics_token", ""); tok != "" {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(tok)) == 1 {
			return true
		}
	}
	a, _, _ := s.authenticate(r)
	return a != nil && a.Admin
}

// handleMetrics writes Prometheus text: sizes, the monitor queue, failures and
// the scheduler's age.
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.metricsAllowed(r) {
		writeError(w, http.StatusUnauthorized, "metrics need an admin session or the metrics token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	c, err := s.Store.Counts(ctx)
	if err != nil {
		s.writeStoreError(w, err)
		return
	}
	due, _ := s.Store.DueMonitors(ctx, time.Now())
	var b strings.Builder
	gauge := func(name, help string, v any) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n%s %v\n", name, help, name, name, v)
	}
	fmt.Fprintf(&b, "# HELP seekr_build_info Build information.\n# TYPE seekr_build_info gauge\nseekr_build_info{version=%q} 1\n", s.Version)
	gauge("seekr_people", "People recorded.", c.People)
	gauge("seekr_items", "Identifiers recorded.", c.Items)
	gauge("seekr_monitors", "Monitors defined.", c.Monitors)
	gauge("seekr_monitors_enabled", "Monitors enabled.", c.MonitorsEnabled)
	gauge("seekr_monitors_due", "Enabled monitors due to run now (the queue).", len(due))
	gauge("seekr_monitors_failing", "Monitors whose last run failed.", c.MonitorsFailing)
	gauge("seekr_alerts_unread", "Unread alerts.", c.AlertsUnread)
	gauge("seekr_database_bytes", "Size of the database file.", c.DBBytes)
	if dir, err := s.Config.ResolvedDataDir(); err == nil {
		if free, ok := diskFree(dir); ok {
			gauge("seekr_data_dir_free_bytes", "Free space on the data directory's disk.", free)
		}
	}
	age := -1.0
	if last := s.monitorTick.Load(); last != 0 {
		age = time.Since(time.Unix(last, 0)).Seconds()
	}
	gauge("seekr_monitor_scheduler_last_tick_age_seconds", "Seconds since the monitor scheduler last ticked (-1 before its first tick).", age)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, b.String())
}
