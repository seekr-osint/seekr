package sitelists

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/seekr-osint/seekr/internal/scan/accounts"
)

// lit escapes text for use inside a Go template.
func lit(s string) string { return strings.ReplaceAll(s, "{{", `{{"{{"}}`) }

// urlTemplate turns a URL with a username placeholder into a seekr
// template. The username is path-escaped in the path and query-escaped
// after the "?".
func urlTemplate(u, placeholder string) string {
	parts := strings.Split(u, placeholder)
	var b strings.Builder
	for i, p := range parts {
		b.WriteString(lit(p))
		if i < len(parts)-1 {
			if strings.Contains(strings.Join(parts[:i+1], placeholder), "?") {
				b.WriteString("{{urlquery .Username}}")
			} else {
				b.WriteString("{{pathesc .Username}}")
			}
		}
	}
	return b.String()
}

// textTemplate substitutes the placeholder in plain text.
func textTemplate(s, placeholder, action string) string {
	parts := strings.Split(s, placeholder)
	for i := range parts {
		parts[i] = lit(parts[i])
	}
	return strings.Join(parts, action)
}

func textTemplates(list []string, placeholder string) []string {
	var out []string
	for _, s := range list {
		if strings.TrimSpace(s) != "" {
			out = append(out, textTemplate(s, placeholder, "{{.Username}}"))
		}
	}
	return out
}

// payloadTemplate renders a JSON request body with the placeholder as a
// JSON-escaped username.
func payloadTemplate(v any, placeholder string) string {
	if v == nil {
		return ""
	}
	var s string
	if str, ok := v.(string); ok {
		s = str
	} else {
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		s = string(b)
	}
	return textTemplate(s, placeholder, "{{json .Username}}")
}

func headerTemplates(h map[string]string, placeholder string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range h {
		out[k] = textTemplate(v, placeholder, "{{.Username}}")
	}
	return out
}

// goRegex keeps a username regex only when Go's regexp accepts it
// (Python-only features such as lookaheads are dropped).
func goRegex(re string) string {
	if re == "" {
		return ""
	}
	if _, err := regexp.Compile(re); err != nil {
		return ""
	}
	return re
}

// strOrList decodes a JSON string or list of strings.
func strOrList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		if one == "" {
			return nil
		}
		return []string{one}
	}
	var many []string
	json.Unmarshal(raw, &many)
	return many
}

var ok2xx = []int{200, 201, 202, 203, 206}

// --- Sherlock -------------------------------------------------------------------

type sherlockSite struct {
	URL       string            `json:"url"`
	URLMain   string            `json:"urlMain"`
	URLProbe  string            `json:"urlProbe"`
	ErrorType json.RawMessage   `json:"errorType"`
	ErrorMsg  json.RawMessage   `json:"errorMsg"`
	Regex     string            `json:"regexCheck"`
	Method    string            `json:"request_method"`
	Payload   any               `json:"request_payload"`
	Headers   map[string]string `json:"headers"`
	Claimed   string            `json:"username_claimed"`
	NSFW      bool              `json:"isNSFW"`
}

func convertSherlock(data []byte, opts Options) ([]*accounts.Service, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	var out []*accounts.Service
	for name, r := range raw {
		if strings.HasPrefix(name, "$") {
			continue
		}
		var site sherlockSite
		if json.Unmarshal(r, &site) != nil || !strings.Contains(site.URL, "{}") {
			continue
		}
		if site.NSFW && !opts.NSFW {
			continue
		}
		s := &accounts.Service{
			Name: name, Category: "other", Source: "sherlock", NSFW: site.NSFW,
			URL:           urlTemplate(site.URL, "{}"),
			Method:        site.Method,
			Headers:       headerTemplates(site.Headers, "{}"),
			Body:          payloadTemplate(site.Payload, "{}"),
			UsernameRegex: goRegex(site.Regex),
			Test:          site.Claimed,
			Exists:        accounts.Exists{Status: ok2xx},
		}
		if site.URLProbe != "" {
			s.CheckURL = urlTemplate(site.URLProbe, "{}")
		}
		for _, t := range strOrList(site.ErrorType) {
			switch t {
			case "message":
				s.Exists.BodyAbsent = append(s.Exists.BodyAbsent, textTemplates(strOrList(site.ErrorMsg), "{}")...)
			case "response_url":
				// errorUrl is usually the home page, which every URL of the
				// site contains, so "not redirected" is the reliable test.
				s.Exists.SameURL = true
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// --- Maigret ---------------------------------------------------------------------

type maigretSite struct {
	URL        string            `json:"url"`
	URLMain    string            `json:"urlMain"`
	URLSubpath string            `json:"urlSubpath"`
	URLProbe   string            `json:"urlProbe"`
	CheckType  string            `json:"checkType"`
	Presence   []string          `json:"presenseStrs"`
	Absence    []string          `json:"absenceStrs"`
	Errors     map[string]string `json:"errors"`
	Regex      string            `json:"regexCheck"`
	Method     string            `json:"requestMethod"`
	Payload    any               `json:"requestPayload"`
	Headers    map[string]string `json:"headers"`
	Claimed    string            `json:"usernameClaimed"`
	Tags       []string          `json:"tags"`
	Rank       int               `json:"alexaRank"`
	Disabled   bool              `json:"disabled"`
	Engine     string            `json:"engine"`
	Protection []string          `json:"protection"`
	Type       string            `json:"type"`
	HeadOnly   bool              `json:"requestHeadOnly"`
}

var maigretCategories = map[string]bool{
	"social": true, "coding": true, "gaming": true, "forum": true, "video": true, "music": true, "art": true,
	"blog": true, "business": true, "finance": true, "shopping": true, "photo": true, "dating": true, "news": true,
	"education": true, "hobby": true, "tech": true, "crypto": true, "streaming": true, "wiki": true, "sport": true,
	"travel": true, "books": true, "anime": true, "hacking": true, "professional": true, "networking": true,
}

var nsfwTags = map[string]bool{"porn": true, "adult": true, "nsfw": true, "erotic": true, "18+": true}

var doubleSlash = regexp.MustCompile(`([^:])//+`)

func convertMaigret(data []byte, opts Options) ([]*accounts.Service, error) {
	var file struct {
		Sites   map[string]json.RawMessage `json:"sites"`
		Engines map[string]struct {
			Site json.RawMessage `json:"site"`
		} `json:"engines"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Sites == nil {
		return nil, fmt.Errorf("no sites")
	}
	type ranked struct {
		svc  *accounts.Service
		rank int
	}
	var all []ranked
	for name, r := range file.Sites {
		var site maigretSite
		if json.Unmarshal(r, &site) != nil {
			continue
		}
		// Engine defaults first, then the site's own fields on top.
		if site.Engine != "" {
			if e, ok := file.Engines[site.Engine]; ok && len(e.Site) > 0 {
				var merged maigretSite
				json.Unmarshal(e.Site, &merged)
				json.Unmarshal(r, &merged)
				site = merged
			}
		}
		if site.Disabled || site.URL == "" || site.HeadOnly || (site.Type != "" && site.Type != "username") {
			continue
		}
		if len(site.Protection) > 0 && !opts.Protected {
			continue
		}
		nsfw := false
		category := "other"
		for _, t := range site.Tags {
			if nsfwTags[t] {
				nsfw = true
			}
			if category == "other" && maigretCategories[t] {
				category = t
			}
		}
		if nsfw && !opts.NSFW {
			continue
		}
		expand := func(u string) string {
			u = strings.ReplaceAll(u, "{urlMain}", strings.TrimRight(site.URLMain, "/"))
			u = strings.ReplaceAll(u, "{urlSubpath}", site.URLSubpath)
			return doubleSlash.ReplaceAllString(u, "$1/")
		}
		url := expand(site.URL)
		if !strings.Contains(url, "{username}") || strings.Contains(url, "{") && strings.Count(url, "{") != strings.Count(url, "{username}") {
			continue
		}
		s := &accounts.Service{
			Name: name, Category: category, Source: "maigret", NSFW: nsfw,
			URL:           urlTemplate(url, "{username}"),
			Method:        site.Method,
			Headers:       headerTemplates(site.Headers, "{username}"),
			Body:          payloadTemplate(site.Payload, "{username}"),
			UsernameRegex: goRegex(site.Regex),
			Errors:        site.Errors,
			Test:          site.Claimed,
			Exists:        accounts.Exists{Status: ok2xx},
		}
		if site.URLProbe != "" {
			s.CheckURL = urlTemplate(expand(site.URLProbe), "{username}")
		}
		switch site.CheckType {
		case "message":
			s.Exists.BodyAny = textTemplates(site.Presence, "{username}")
			s.Exists.BodyAbsent = textTemplates(site.Absence, "{username}")
			if len(s.Exists.BodyAny) == 0 && len(s.Exists.BodyAbsent) == 0 {
				continue
			}
		case "response_url":
			s.Exists.SameURL = true
		}
		rank := site.Rank
		if rank <= 0 {
			rank = math.MaxInt32
		}
		all = append(all, ranked{s, rank})
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].rank != all[j].rank {
			return all[i].rank < all[j].rank
		}
		return all[i].svc.Name < all[j].svc.Name
	})
	if opts.MaigretTop > 0 && len(all) > opts.MaigretTop {
		all = all[:opts.MaigretTop]
	}
	out := make([]*accounts.Service, len(all))
	for i, a := range all {
		out[i] = a.svc
	}
	return out, nil
}

// --- WhatsMyName -------------------------------------------------------------------

type wmnSite struct {
	Name       string            `json:"name"`
	URICheck   string            `json:"uri_check"`
	URIPretty  string            `json:"uri_pretty"`
	PostBody   string            `json:"post_body"`
	ECode      int               `json:"e_code"`
	EString    string            `json:"e_string"`
	MCode      int               `json:"m_code"`
	MString    string            `json:"m_string"`
	Known      []string          `json:"known"`
	Cat        string            `json:"cat"`
	Headers    map[string]string `json:"headers"`
	Protection []string          `json:"protection"`
	Valid      *bool             `json:"valid"`
}

func convertWMN(data []byte, opts Options) ([]*accounts.Service, error) {
	var file struct {
		Sites []wmnSite `json:"sites"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Sites == nil {
		return nil, fmt.Errorf("no sites")
	}
	var out []*accounts.Service
	for _, site := range file.Sites {
		hasAccount := strings.Contains(site.URICheck, "{account}") || strings.Contains(site.PostBody, "{account}")
		if site.Valid != nil && !*site.Valid || !hasAccount || site.ECode == 0 {
			continue
		}
		nsfw := strings.Contains(strings.ToLower(site.Cat), "nsfw")
		if nsfw && !opts.NSFW {
			continue
		}
		if len(site.Protection) > 0 && !opts.Protected {
			continue
		}
		cat := site.Cat
		if nsfw {
			cat = "adult"
		}
		s := &accounts.Service{
			Name: site.Name, Category: cat, Source: "whatsmyname", NSFW: nsfw,
			URL:     urlTemplate(site.URICheck, "{account}"),
			Headers: headerTemplates(site.Headers, "{account}"),
			Exists:  accounts.Exists{Status: []int{site.ECode}},
		}
		if site.URIPretty != "" && strings.Contains(site.URIPretty, "{account}") {
			s.CheckURL = s.URL
			s.URL = urlTemplate(site.URIPretty, "{account}")
		}
		if site.PostBody != "" {
			s.Method = "POST"
			s.Body = textTemplate(site.PostBody, "{account}", "{{.Username}}")
			if s.Headers == nil || s.Headers["Content-Type"] == "" {
				if s.Headers == nil {
					s.Headers = map[string]string{}
				}
				if strings.HasPrefix(strings.TrimSpace(site.PostBody), "{") {
					s.Headers["Content-Type"] = "application/json"
				} else {
					s.Headers["Content-Type"] = "application/x-www-form-urlencoded"
				}
			}
		}
		if site.EString != "" {
			s.Exists.BodyContains = textTemplates([]string{site.EString}, "{account}")
		}
		if site.MString != "" && site.MCode == site.ECode {
			s.Exists.BodyAbsent = textTemplates([]string{site.MString}, "{account}")
		}
		if len(site.Known) > 0 {
			s.Test = site.Known[0]
		}
		out = append(out, s)
	}
	return out, nil
}
