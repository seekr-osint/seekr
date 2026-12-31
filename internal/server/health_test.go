package server

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHealthzAndMetrics(t *testing.T) {
	e := newEnv(t, nil)

	// Health is public and reports only status.
	var h map[string]any
	e.do("GET", "/healthz", nil, &h)
	if h["status"] == nil || h["database"] != "ok" {
		t.Fatalf("healthz: %+v", h)
	}
	if h["monitor_scheduler"] != "starting" {
		t.Fatalf("scheduler before first tick: %v", h["monitor_scheduler"])
	}

	// A recent tick is ok; an old one is stale.
	e.server.monitorTick.Store(time.Now().Unix())
	if s := e.server.schedulerState(time.Now()); s != "ok" {
		t.Fatalf("fresh tick: %s", s)
	}
	if s := e.server.schedulerState(time.Now().Add(10 * time.Minute)); s != "stale" {
		t.Fatalf("old tick: %s", s)
	}

	// Metrics: the local test actor is an admin, so the page is served.
	resp, err := http.Get(e.srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status: %d", resp.StatusCode)
	}
	raw, _ := io.ReadAll(resp.Body)
	body := string(raw)
	for _, want := range []string{"seekr_people ", "seekr_monitors_due ", "seekr_database_bytes ", "seekr_monitor_scheduler_last_tick_age_seconds "} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
}
