package tools

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// SearchQuery is what a query requires of a hit, used to tell real results
// from the unrelated hits an engine serves when it ignores operators.
type SearchQuery struct {
	// Phrases are quoted phrases (and intitle:/intext: values), normalized.
	// A hit must contain at least one, since queries join them with OR.
	Phrases []string
	// Terms are bare words, normalized. Without phrases, a hit must contain
	// at least min(2, len(Terms)) of them.
	Terms []string
	// Sites are site: filters (host, optionally with a path prefix). A hit
	// must be on one of them.
	Sites []siteFilter
}

type siteFilter struct {
	raw, host, path string
}

var queryToken = regexp.MustCompile(`-?[A-Za-z]+:"[^"]*"|-?"[^"]*"|[^\s()]+`)

// operators whose value is matched as text; other operators are ignored.
var textOperators = map[string]bool{"intitle": true, "allintitle": true, "intext": true, "allintext": true, "inurl": true, "allinurl": true}

// ParseSearchQuery extracts the phrases, words and site: filters of query.
func ParseSearchQuery(query string) SearchQuery {
	var q SearchQuery
	for _, tok := range queryToken.FindAllString(query, -1) {
		if strings.HasPrefix(tok, "-") || tok == "OR" || tok == "AND" || tok == "|" {
			continue
		}
		op, val, isOp := "", tok, false
		if i := strings.Index(tok, ":"); i > 0 && !strings.HasPrefix(tok, `"`) && !strings.Contains(tok[:i], "/") {
			op, val, isOp = strings.ToLower(tok[:i]), tok[i+1:], true
		}
		quoted := strings.HasPrefix(val, `"`)
		val = strings.Trim(val, `"`)
		switch {
		case isOp && op == "site":
			if f, ok := parseSite(val); ok {
				q.Sites = append(q.Sites, f)
			}
		case isOp && textOperators[op], !isOp && quoted:
			if n := normalizeText(val); n != "" {
				if quoted || op == "intitle" || op == "intext" {
					q.Phrases = append(q.Phrases, n)
				} else {
					q.Terms = append(q.Terms, strings.Fields(n)...)
				}
			}
		case isOp && (op == "http" || op == "https"):
			// a bare URL: not an operator
			q.Terms = append(q.Terms, strings.Fields(normalizeText(tok))...)
		case isOp:
			// filetype:, after:, before: … cannot be checked against a hit.
		default:
			for _, w := range strings.Fields(normalizeText(val)) {
				if len([]rune(w)) >= 2 {
					q.Terms = append(q.Terms, w)
				}
			}
		}
	}
	return q
}

func parseSite(v string) (siteFilter, bool) {
	v = strings.ToLower(strings.TrimSpace(v))
	v = strings.TrimPrefix(strings.TrimPrefix(v, "https://"), "http://")
	if v == "" {
		return siteFilter{}, false
	}
	host, path, _ := strings.Cut(v, "/")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "*."), ".")
	if path != "" {
		path = "/" + strings.TrimSuffix(path, "*")
	}
	return siteFilter{raw: v, host: strings.TrimPrefix(host, "www."), path: path}, host != ""
}

func (f siteFilter) match(u *url.URL) bool {
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if h != f.host && !strings.HasSuffix(h, "."+f.host) {
		return false
	}
	return f.path == "" || strings.HasPrefix(strings.ToLower(u.Path), f.path)
}

// Empty reports whether the query has nothing a hit can be checked against.
func (q SearchQuery) Empty() bool {
	return len(q.Phrases) == 0 && len(q.Terms) == 0 && len(q.Sites) == 0
}

// Relevant reports whether r satisfies the query.
func (q SearchQuery) Relevant(r SearchResult) bool {
	if len(q.Sites) > 0 {
		u, err := url.Parse(r.URL)
		if err != nil {
			return false
		}
		ok := false
		for _, f := range q.Sites {
			ok = ok || f.match(u)
		}
		if !ok {
			return false
		}
	}
	text := " " + normalizeText(r.Title+" "+r.URL+" "+r.Snippet) + " "
	if len(q.Phrases) > 0 {
		for _, p := range q.Phrases {
			if strings.Contains(text, " "+p+" ") {
				return true
			}
		}
		// Search engines often show a name joined in the URL (mathistenkhoff).
		squashed := strings.ReplaceAll(text, " ", "")
		for _, p := range q.Phrases {
			if strings.Contains(p, " ") && strings.Contains(squashed, strings.ReplaceAll(p, " ", "")) {
				return true
			}
		}
		return false
	}
	if len(q.Terms) == 0 {
		return true
	}
	need, have := min(2, len(q.Terms)), 0
	seen := map[string]bool{}
	for _, t := range q.Terms {
		if !seen[t] && strings.Contains(text, " "+t+" ") {
			have++
		}
		seen[t] = true
	}
	return have >= need
}

// Filter returns the relevant hits of res.
func (q SearchQuery) Filter(res []SearchResult) []SearchResult {
	if q.Empty() {
		return res
	}
	out := []SearchResult{}
	for _, r := range res {
		if q.Relevant(r) {
			out = append(out, r)
		}
	}
	return out
}

// Describe names what hits must contain, for error messages.
func (q SearchQuery) Describe() string {
	var parts []string
	for _, p := range q.Phrases {
		parts = append(parts, `"`+p+`"`)
	}
	if len(q.Phrases) == 0 && len(q.Terms) > 0 {
		parts = append(parts, "the search terms")
	}
	desc := strings.Join(parts, " or ")
	if len(q.Sites) > 0 {
		var s []string
		for _, f := range q.Sites {
			s = append(s, f.raw)
		}
		if desc != "" {
			desc += " "
		}
		desc += "on " + strings.Join(s, ", ")
	}
	if desc == "" {
		return "the query"
	}
	return desc
}

// normalizeText lowercases s, removes accents (ä→a, ß→ss) and turns
// everything but letters and digits into single spaces.
func normalizeText(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "ß", "ss")
	var b strings.Builder
	space := true
	for _, r := range norm.NFD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			space = false
		default:
			if !space {
				b.WriteByte(' ')
				space = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}
