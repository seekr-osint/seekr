package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Wayback queries the Internet Archive.
type Wayback struct {
	HTTP *httpx.Client
	Base string // defaults to https://web.archive.org
}

// Snapshot is an archived copy of a URL.
type Snapshot struct {
	Timestamp string `json:"timestamp"`
	URL       string `json:"url"`
	Original  string `json:"original"`
	Status    string `json:"status"`
}

// WaybackResult lists snapshots and the link to request a new one.
type WaybackResult struct {
	URL         string     `json:"url"`
	Snapshots   []Snapshot `json:"snapshots"`
	SaveURL     string     `json:"save_url"`
	CalendarURL string     `json:"calendar_url"`
}

// Snapshots lists up to limit unique snapshots of target, newest first.
func (w *Wayback) Snapshots(ctx context.Context, target string, limit int) (WaybackResult, error) {
	base := w.Base
	if base == "" {
		base = "https://web.archive.org"
	}
	target = strings.TrimSpace(target)
	res := WaybackResult{URL: target, Snapshots: []Snapshot{},
		SaveURL: base + "/save/" + target, CalendarURL: base + "/web/*/" + target}
	if target == "" {
		return res, fmt.Errorf("url is required")
	}
	if limit <= 0 {
		limit = 50
	}
	q := url.Values{"url": {target}, "output": {"json"}, "fl": {"timestamp,original,statuscode"},
		"collapse": {"digest"}, "limit": {fmt.Sprint(-limit)}}
	resp, err := w.HTTP.Get(ctx, base+"/cdx/search/cdx?"+q.Encode(), nil)
	if err != nil {
		return res, err
	}
	if resp.StatusCode != 200 {
		return res, &httpx.StatusError{Code: resp.StatusCode, URL: "web.archive.org"}
	}
	var rows [][]string
	if len(strings.TrimSpace(string(resp.Body))) == 0 {
		return res, nil
	}
	if err := json.Unmarshal(resp.Body, &rows); err != nil {
		return res, err
	}
	for i := len(rows) - 1; i >= 1; i-- { // row 0 is the header
		r := rows[i]
		if len(r) < 3 {
			continue
		}
		res.Snapshots = append(res.Snapshots, Snapshot{
			Timestamp: r[0], Original: r[1], Status: r[2],
			URL: base + "/web/" + r[0] + "/" + r[1],
		})
	}
	return res, nil
}
