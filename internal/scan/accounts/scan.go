package accounts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/PuerkitoBio/goquery"
	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Status of a single check.
const (
	StatusFound    = "found"
	StatusNotFound = "not_found"
	StatusError    = "error"
	StatusSkipped  = "skipped" // username not valid on this service
)

// Result is the outcome of checking one service.
type Result struct {
	Service     string         `json:"service"`
	Category    string         `json:"category"`
	Username    string         `json:"username"`
	URL         string         `json:"url"`
	Status      string         `json:"status"`
	Error       string         `json:"error,omitempty"`
	DisplayName string         `json:"display_name,omitempty"`
	Bio         string         `json:"bio,omitempty"`
	AvatarURL   string         `json:"avatar_url,omitempty"`
	Fields      map[string]any `json:"fields,omitempty"`
}

// Scanner runs checks.
type Scanner struct {
	Client  *httpx.Client
	Workers int
	// Observe, when set, is called with every result (e.g. to track
	// service health).
	Observe func(Result)

	// onResponse, when set, sees the raw answers (for the live tests).
	onResponse func(*httpx.Response)
}

// Scan checks username against all given services concurrently. Results
// are sorted: found first, then by service name.
func (sc *Scanner) Scan(ctx context.Context, username string, services []*Service) []Result {
	workers := sc.Workers
	if workers <= 0 {
		workers = 8
	}
	jobs := make(chan *Service)
	results := make([]Result, 0, len(services))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range jobs {
				r := sc.Check(ctx, s, username)
				mu.Lock()
				results = append(results, r)
				mu.Unlock()
			}
		}()
	}
	for _, s := range services {
		jobs <- s
	}
	close(jobs)
	wg.Wait()
	rank := map[string]int{StatusFound: 0, StatusError: 1, StatusNotFound: 2, StatusSkipped: 3}
	sort.Slice(results, func(i, j int) bool {
		if rank[results[i].Status] != rank[results[j].Status] {
			return rank[results[i].Status] < rank[results[j].Status]
		}
		return strings.ToLower(results[i].Service) < strings.ToLower(results[j].Service)
	})
	return results
}

// Check checks a single service.
func (sc *Scanner) Check(ctx context.Context, s *Service, username string) Result {
	res := sc.check(ctx, s, username)
	if sc.Observe != nil && ctx.Err() == nil {
		sc.Observe(res)
	}
	return res
}

func (sc *Scanner) check(ctx context.Context, s *Service, username string) Result {
	res := Result{Service: s.Name, Category: s.Category, Username: username, URL: s.ProfileURL(username)}
	if !s.Accepts(username) {
		res.Status = StatusSkipped
		return res
	}
	fail := func(err error) Result {
		res.Status = StatusError
		res.Error = err.Error()
		return res
	}
	checkURL := res.URL
	if s.CheckURL != "" {
		u, err := s.render("check_url", username)
		if err != nil {
			return fail(err)
		}
		checkURL = u
	}
	body, err := s.render("body", username)
	if err != nil {
		return fail(err)
	}
	var reqBody *bytes.Reader
	if body != "" {
		reqBody = bytes.NewReader([]byte(body))
	} else {
		reqBody = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, s.Method, checkURL, reqBody)
	if err != nil {
		return fail(err)
	}
	for k := range s.Headers {
		v, err := s.render("header:"+k, username)
		if err != nil {
			return fail(err)
		}
		req.Header.Set(k, v)
	}
	if body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := sc.Client.Do(req)
	if err != nil {
		return fail(simplifyErr(err))
	}
	if sc.onResponse != nil {
		sc.onResponse(resp)
	}
	found, err := s.evaluateURL(resp, username, checkURL)
	if err != nil {
		return fail(err)
	}
	if !found {
		res.Status = StatusNotFound
		return res
	}
	res.Status = StatusFound
	infoResp := resp
	if s.Info.InfoURL != "" {
		if u, err := s.render("info_url", username); err == nil {
			if r, err := sc.Client.Get(ctx, u, nil); err == nil && r.StatusCode == 200 {
				infoResp = r
			}
		}
	}
	s.extractInfo(infoResp, &res)
	return res
}

// normURL compares URLs loosely: scheme, a leading www. and a trailing
// slash do not matter, and neither does letter case.
func normURL(u string) string {
	u = strings.ToLower(u)
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	u = strings.TrimPrefix(u, "www.")
	return strings.TrimRight(u, "/")
}

func simplifyErr(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "deadline exceeded"):
		return fmt.Errorf("timeout")
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("DNS lookup failed")
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("connection refused")
	}
	return err
}

// browserChecks occur in pages that sites show instead of the real answer to
// test for a browser. They can come with HTTP 200, for any username.
var browserChecks = []string{
	"<title>Client Challenge</title>",
	"media-src 'self' data:; object-src 'none'; style-src 'self' 'sha256-", // the same page, by its content policy
}

// meansNotFound reports whether a status code plausibly says that an account
// does not exist. Some APIs answer 400 or 422 for unknown names, and some sites
// redirect. Anything else (a login wall, a bot check) says nothing about the
// account, so it must not be reported as missing.
func meansNotFound(code int) bool {
	switch code {
	case http.StatusBadRequest, http.StatusNotFound, http.StatusGone, http.StatusUnprocessableEntity:
		return true
	}
	return code >= 300 && code < 400
}

func (s *Service) evaluate(resp *httpx.Response, username string) (bool, error) {
	return s.evaluateURL(resp, username, "")
}

func (s *Service) evaluateURL(resp *httpx.Response, username, requested string) (bool, error) {
	for pat, msg := range s.Errors {
		if pat != "" && bytes.Contains(resp.Body, []byte(pat)) {
			return false, fmt.Errorf("%s", msg)
		}
	}
	for _, pat := range browserChecks {
		if bytes.Contains(resp.Body, []byte(pat)) {
			return false, fmt.Errorf("blocked: the site asks for a browser check; open the profile in your browser")
		}
	}
	if !slices.Contains(s.Exists.Status, resp.StatusCode) {
		switch resp.StatusCode {
		case 429:
			return false, fmt.Errorf("rate limited (HTTP 429)")
		case 401:
			return false, fmt.Errorf("login required (HTTP 401)")
		case 403, 999:
			// Only an error when 403 is not a plausible "not found" answer.
			if !slices.Contains(s.Exists.Status, 404) {
				return false, fmt.Errorf("blocked (HTTP %d)", resp.StatusCode)
			}
		}
		if resp.StatusCode >= 500 {
			return false, fmt.Errorf("server error (HTTP %d)", resp.StatusCode)
		}
		if !meansNotFound(resp.StatusCode) {
			return false, fmt.Errorf("unexpected answer (HTTP %d)", resp.StatusCode)
		}
		return false, nil
	}
	bodyStr := string(resp.Body)
	for i := range s.Exists.BodyContains {
		p, err := s.render(fmt.Sprintf("contains:%d", i), username)
		if err != nil {
			return false, err
		}
		if !strings.Contains(bodyStr, p) {
			return false, nil
		}
	}
	for i := range s.Exists.BodyAbsent {
		p, err := s.render(fmt.Sprintf("absent:%d", i), username)
		if err != nil {
			return false, err
		}
		if strings.Contains(bodyStr, p) {
			return false, nil
		}
	}
	if len(s.Exists.BodyAny) > 0 {
		any := false
		for i := range s.Exists.BodyAny {
			p, err := s.render(fmt.Sprintf("any:%d", i), username)
			if err != nil {
				return false, err
			}
			if strings.Contains(bodyStr, p) {
				any = true
				break
			}
		}
		if !any {
			return false, nil
		}
	}
	if s.Exists.FinalURLAbsent != "" && strings.Contains(resp.FinalURL, s.Exists.FinalURLAbsent) {
		return false, nil
	}
	if s.Exists.SameURL && requested != "" && resp.FinalURL != "" && normURL(resp.FinalURL) != normURL(requested) {
		return false, nil
	}
	if s.Exists.JSONPath != "" {
		var v any
		if err := json.Unmarshal(resp.Body, &v); err != nil {
			return false, fmt.Errorf("unexpected response (not JSON)")
		}
		if isEmpty(jsonPath(v, s.Exists.JSONPath)) {
			return false, nil
		}
	}
	return true, nil
}

func (s *Service) extractInfo(resp *httpx.Response, res *Result) {
	ex := newExtractor(resp.Body)
	res.DisplayName = cleanText(ex.get(s.Info.DisplayName))
	res.Bio = cleanText(ex.get(s.Info.Bio))
	res.AvatarURL = absURL(ex.get(s.Info.Avatar))
	if len(s.Info.Fields) > 0 {
		res.Fields = map[string]any{}
		for k, spec := range s.Info.Fields {
			if v := ex.get(spec); v != "" {
				res.Fields[k] = cleanText(v)
			}
		}
		if len(res.Fields) == 0 {
			res.Fields = nil
		}
	}
}

var tagRe = regexp.MustCompile(`<[^>]+>`)
var spaceRe = regexp.MustCompile(`[ \t]+`)

// cleanText strips HTML tags (e.g. Mastodon bios) and collapses spaces.
func cleanText(s string) string {
	if strings.Contains(s, "<") {
		s = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p><p>", "\n\n").Replace(s)
		s = tagRe.ReplaceAllString(s, "")
	}
	s = html.UnescapeString(s)
	s = spaceRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func absURL(u string) string {
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	return u
}

type extractor struct {
	body    []byte
	json    any
	jsonOK  bool
	jsonTry bool
	doc     *goquery.Document
	docTry  bool
}

func newExtractor(body []byte) *extractor { return &extractor{body: body} }

func (e *extractor) getJSON() (any, bool) {
	if !e.jsonTry {
		e.jsonTry = true
		e.jsonOK = json.Unmarshal(e.body, &e.json) == nil
	}
	return e.json, e.jsonOK
}

func (e *extractor) getDoc() *goquery.Document {
	if !e.docTry {
		e.docTry = true
		e.doc, _ = goquery.NewDocumentFromReader(bytes.NewReader(e.body))
	}
	return e.doc
}

func (e *extractor) get(spec string) string {
	for _, alt := range strings.Split(spec, " || ") {
		if v := strings.TrimSpace(e.getOne(strings.TrimSpace(alt))); v != "" {
			return v
		}
	}
	return ""
}

func (e *extractor) getOne(spec string) string {
	kind, arg, ok := strings.Cut(spec, ":")
	if !ok {
		return ""
	}
	switch kind {
	case "json":
		v, ok := e.getJSON()
		if !ok {
			return ""
		}
		return stringify(jsonPath(v, arg))
	case "meta":
		doc := e.getDoc()
		if doc == nil {
			return ""
		}
		sel := doc.Find(fmt.Sprintf(`meta[property=%q], meta[name=%q]`, arg, arg)).First()
		return sel.AttrOr("content", "")
	case "css":
		doc := e.getDoc()
		if doc == nil {
			return ""
		}
		selector, attr, hasAttr := strings.Cut(arg, "@")
		sel := doc.Find(selector).First()
		if hasAttr {
			return sel.AttrOr(attr, "")
		}
		return sel.Text()
	case "regex":
		re, err := regexp.Compile(arg)
		if err != nil {
			return ""
		}
		m := re.FindSubmatch(e.body)
		if len(m) > 1 {
			v := string(m[1])
			// Values scraped from inline JSON are often escaped (\u002F, \").
			if strings.Contains(v, `\`) {
				if u, err := strconv.Unquote(`"` + v + `"`); err == nil {
					return u
				}
			}
			return v
		}
	}
	return ""
}

// jsonPath walks a decoded JSON value with a dot path ("a.b.0.c").
func jsonPath(v any, path string) any {
	if path == "" || path == "." {
		return v
	}
	for _, part := range strings.Split(path, ".") {
		switch cur := v.(type) {
		case map[string]any:
			v = cur[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(cur) {
				return nil
			}
			v = cur[i]
		default:
			return nil
		}
	}
	return v
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	case bool:
		return !x
	}
	return false
}

func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}
