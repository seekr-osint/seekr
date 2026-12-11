// Package accounts checks whether a username exists on online services.
//
// Services are declared in JSON (see services.json). Every string that ends
// up in a request (URL, headers, body) and every expected body pattern is a
// Go text/template evaluated with {{.Username}}, so new services, including
// user-defined ones, need no code.
package accounts

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"text/template"
)

//go:embed services.json
var builtinJSON []byte

// Service describes how to detect an account and extract profile info.
type Service struct {
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	// URL is the human-facing profile URL.
	URL string `json:"url"`
	// CheckURL is the URL requested for detection; defaults to URL.
	CheckURL string            `json:"check_url,omitempty"`
	Method   string            `json:"method,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     string            `json:"body,omitempty"`
	// UsernameRegex skips the service for usernames it cannot contain.
	UsernameRegex string `json:"username_regex,omitempty"`
	Exists        Exists `json:"exists"`
	Info          Info   `json:"info,omitempty"`
	// Test holds a username known to exist, used by the live test suite.
	Test string `json:"test,omitempty"`
	// Custom is set for services loaded from the user's services.json.
	Custom bool `json:"custom,omitempty"`
	// Source names where the definition comes from: "" for built-in and
	// custom services, otherwise an imported site list (sherlock, maigret,
	// whatsmyname).
	Source string `json:"source,omitempty"`
	// NSFW marks adult sites; site lists skip them unless enabled.
	NSFW bool `json:"nsfw,omitempty"`
	// Errors maps body substrings to an error message: when a response
	// contains one, the check failed (login wall, rate limit, ...).
	Errors map[string]string `json:"errors,omitempty"`

	usernameRe *regexp.Regexp
	tmpl       map[string]*template.Template
}

// Exists lists the conditions that must all hold for an account to exist.
type Exists struct {
	// Status codes meaning "exists". Defaults to [200].
	Status []int `json:"status,omitempty"`
	// Every pattern must occur in the body.
	BodyContains []string `json:"body_contains,omitempty"`
	// No pattern may occur in the body.
	BodyAbsent []string `json:"body_absent,omitempty"`
	// At least one pattern must occur in the body.
	BodyAny []string `json:"body_any,omitempty"`
	// The request must not be redirected elsewhere.
	SameURL bool `json:"same_url,omitempty"`
	// The JSON value at this path must be present and non-empty.
	JSONPath string `json:"json_path,omitempty"`
	// The final URL (after redirects) must not contain this string.
	FinalURLAbsent string `json:"final_url_absent,omitempty"`
}

// Info maps profile attributes to extractors. Extractor syntax:
//
//	json:path.to.0.field   value from a JSON response
//	meta:og:image          <meta property|name="og:image" content=...>
//	css:selector           text of the first matching element
//	css:selector@attr      attribute of the first matching element
//	regex:pattern          first capture group of a regular expression
//
// Extractors can be chained as fallbacks with " || ".
type Info struct {
	DisplayName string            `json:"display_name,omitempty"`
	Bio         string            `json:"bio,omitempty"`
	Avatar      string            `json:"avatar,omitempty"`
	Fields      map[string]string `json:"fields,omitempty"`
	// InfoURL is fetched for info when it differs from the check response.
	InfoURL string `json:"info_url,omitempty"`
}

var funcs = template.FuncMap{
	"lower":    strings.ToLower,
	"upper":    strings.ToUpper,
	"urlquery": url.QueryEscape,
	"pathesc":  url.PathEscape,
	"json": func(s string) string {
		b, _ := json.Marshal(s)
		return string(bytes.Trim(b, `"`))
	},
}

func (s *Service) compile() error {
	if s.Name == "" {
		return fmt.Errorf("service without name")
	}
	if s.URL == "" {
		return fmt.Errorf("%s: url is required", s.Name)
	}
	if s.Method == "" {
		s.Method = "GET"
	}
	s.Method = strings.ToUpper(s.Method)
	if len(s.Exists.Status) == 0 {
		s.Exists.Status = []int{200}
	}
	if s.UsernameRegex != "" {
		re, err := regexp.Compile(s.UsernameRegex)
		if err != nil {
			return fmt.Errorf("%s: username_regex: %w", s.Name, err)
		}
		s.usernameRe = re
	}
	s.tmpl = map[string]*template.Template{}
	add := func(key, text string) error {
		if text == "" {
			return nil
		}
		t, err := template.New(key).Funcs(funcs).Option("missingkey=error").Parse(text)
		if err != nil {
			return fmt.Errorf("%s: template %s: %w", s.Name, key, err)
		}
		s.tmpl[key] = t
		return nil
	}
	if err := add("url", s.URL); err != nil {
		return err
	}
	if err := add("check_url", s.CheckURL); err != nil {
		return err
	}
	if err := add("info_url", s.Info.InfoURL); err != nil {
		return err
	}
	if err := add("body", s.Body); err != nil {
		return err
	}
	for k, v := range s.Headers {
		if err := add("header:"+k, v); err != nil {
			return err
		}
	}
	for i, v := range s.Exists.BodyContains {
		if err := add(fmt.Sprintf("contains:%d", i), v); err != nil {
			return err
		}
	}
	for i, v := range s.Exists.BodyAbsent {
		if err := add(fmt.Sprintf("absent:%d", i), v); err != nil {
			return err
		}
	}
	for i, v := range s.Exists.BodyAny {
		if err := add(fmt.Sprintf("any:%d", i), v); err != nil {
			return err
		}
	}
	return nil
}

type tmplData struct{ Username string }

func (s *Service) render(key, username string) (string, error) {
	t, ok := s.tmpl[key]
	if !ok {
		return "", nil
	}
	var b strings.Builder
	if err := t.Execute(&b, tmplData{Username: username}); err != nil {
		return "", err
	}
	return b.String(), nil
}

// ProfileURL renders the human-facing profile URL.
func (s *Service) ProfileURL(username string) string {
	u, _ := s.render("url", username)
	return u
}

// Accepts reports whether username is valid for this service.
func (s *Service) Accepts(username string) bool {
	return s.usernameRe == nil || s.usernameRe.MatchString(username)
}

// Registry is a set of services.
type Registry struct {
	services []*Service
}

// Builtin returns the services bundled with seekr.
func Builtin() (*Registry, error) {
	return Parse(builtinJSON, false)
}

// Parse decodes and compiles services from JSON (an array of services).
func Parse(data []byte, custom bool) (*Registry, error) {
	var list []*Service
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parse services: %w", err)
	}
	r := &Registry{}
	seen := map[string]bool{}
	for _, s := range list {
		if err := s.compile(); err != nil {
			return nil, err
		}
		key := strings.ToLower(s.Name)
		if seen[key] {
			return nil, fmt.Errorf("duplicate service %q", s.Name)
		}
		seen[key] = true
		s.Custom = custom
		r.services = append(r.services, s)
	}
	return r, nil
}

// Compile builds a registry from services that are not compiled yet,
// skipping invalid ones and later duplicates (by name). It returns the
// number of skipped services.
func Compile(list []*Service) (*Registry, int) {
	r := &Registry{}
	seen := map[string]bool{}
	skipped := 0
	for _, s := range list {
		key := strings.ToLower(s.Name)
		if seen[key] || s.compile() != nil {
			skipped++
			continue
		}
		seen[key] = true
		r.services = append(r.services, s)
	}
	return r, skipped
}

// Merge returns a registry with the services of r and o; services in o
// replace services of r with the same name.
func (r *Registry) Merge(o *Registry) *Registry {
	out := &Registry{}
	byName := map[string]int{}
	for _, s := range r.services {
		byName[strings.ToLower(s.Name)] = len(out.services)
		out.services = append(out.services, s)
	}
	if o != nil {
		for _, s := range o.services {
			if i, ok := byName[strings.ToLower(s.Name)]; ok {
				out.services[i] = s
			} else {
				out.services = append(out.services, s)
			}
		}
	}
	sort.SliceStable(out.services, func(i, j int) bool {
		return strings.ToLower(out.services[i].Name) < strings.ToLower(out.services[j].Name)
	})
	return out
}

// AddMissing returns a registry with the services of r plus those of o
// that r does not already have, by name or by profile URL (services of o
// sharing a profile URL with each other are all kept). It is used for
// imported site lists, which must never replace built-in or custom
// services.
func (r *Registry) AddMissing(o *Registry) *Registry {
	out := &Registry{services: append([]*Service(nil), r.services...)}
	names, urls := map[string]bool{}, map[string]bool{}
	for _, s := range r.services {
		names[strings.ToLower(s.Name)] = true
		urls[URLKey(s.URL)] = true
	}
	if o != nil {
		for _, s := range o.services {
			n, u := strings.ToLower(s.Name), URLKey(s.URL)
			if names[n] || urls[u] {
				continue
			}
			names[n] = true
			out.services = append(out.services, s)
		}
	}
	sort.SliceStable(out.services, func(i, j int) bool {
		return strings.ToLower(out.services[i].Name) < strings.ToLower(out.services[j].Name)
	})
	return out
}

// URLKey normalizes a profile URL template for duplicate detection: host
// without www., path with the username placeholder replaced by *.
func URLKey(tmpl string) string {
	t := strings.ToLower(tmpl)
	if i := strings.Index(t, "{{"); i >= 0 {
		if j := strings.Index(t[i:], "}}"); j >= 0 {
			t = t[:i] + "*" + t[i+j+2:]
		}
	}
	t = strings.TrimPrefix(strings.TrimPrefix(t, "https://"), "http://")
	t = strings.TrimPrefix(t, "www.")
	return strings.TrimRight(t, "/")
}

// Len returns the number of services.
func (r *Registry) Len() int { return len(r.services) }

// Services returns all services.
func (r *Registry) Services() []*Service { return r.services }

// Get returns a service by name (case-insensitive).
func (r *Registry) Get(name string) *Service {
	for _, s := range r.services {
		if strings.EqualFold(s.Name, name) {
			return s
		}
	}
	return nil
}
