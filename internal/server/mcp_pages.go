package server

import (
	"fmt"
	"sync"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// Long tool results are split into pages instead of being cut off by the
// client (or the built-in agent): the first page says how many there are,
// and read_result returns the others. This way a model never has to repeat
// a slow, rate-limited lookup such as a username scan to see the rest.

const (
	// mcpPageChars is the size of one page, small enough for every client.
	mcpPageChars = 12000
	mcpResultTTL = 2 * time.Hour
	mcpResultMax = 200
)

type storedResult struct {
	owner, tool string
	pages       []string
	created     time.Time
}

type resultStore struct {
	mu      sync.Mutex
	results map[string]*storedResult
}

func (s *Server) mcpResults() *resultStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mcpPages == nil {
		s.mcpPages = &resultStore{results: map[string]*storedResult{}}
	}
	return s.mcpPages
}

// splitPages cuts text into pages of at most n runes, at a line break or a
// space near the end of each page when there is one.
func splitPages(text string, n int) []string {
	r := []rune(text)
	var pages []string
	for len(r) > n {
		cut := n
		for i := n - 1; i > n*4/5; i-- {
			if r[i] == '\n' {
				cut = i + 1
				break
			}
			if r[i] == ' ' && cut == n {
				cut = i + 1
			}
		}
		pages = append(pages, string(r[:cut]))
		r = r[cut:]
	}
	return append(pages, string(r))
}

// put stores a long result and returns its id.
func (rs *resultStore) put(owner, tool string, pages []string) string {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	now := time.Now()
	for id, r := range rs.results {
		if now.Sub(r.created) > mcpResultTTL {
			delete(rs.results, id)
		}
	}
	for len(rs.results) >= mcpResultMax {
		var oldest string
		for id, r := range rs.results {
			if oldest == "" || r.created.Before(rs.results[oldest].created) {
				oldest = id
			}
		}
		delete(rs.results, oldest)
	}
	id := store.NewID()
	rs.results[id] = &storedResult{owner: owner, tool: tool, pages: pages, created: now}
	return id
}

// page returns page n (1-based) of a stored result of this owner.
func (rs *resultStore) page(owner, id string, n int) (tool, text string, total int, err error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	r := rs.results[id]
	if r == nil || r.owner != owner || time.Since(r.created) > mcpResultTTL {
		return "", "", 0, fmt.Errorf("no stored result %q: results are kept for %s; run the tool again", id, mcpResultTTL)
	}
	if n < 1 || n > len(r.pages) {
		return "", "", 0, fmt.Errorf("page must be between 1 and %d", len(r.pages))
	}
	return r.tool, r.pages[n-1], len(r.pages), nil
}

// pageHeader leads every page of a long result; it comes first so it
// survives when a client shortens old results.
func pageHeader(id string, n, total, chars int) string {
	h := fmt.Sprintf("[Long result: page %d of %d, result_id %q.", n, total, id)
	if chars > 0 {
		h = fmt.Sprintf("[Long result: page %d of %d (%d characters in all), result_id %q.", n, total, chars, id)
	}
	if n < total {
		h += fmt.Sprintf(" Read page %d with read_result {\"result_id\": %q, \"page\": %d} instead of running the tool again.", n+1, id, n+1)
	}
	return h + "]\n"
}
