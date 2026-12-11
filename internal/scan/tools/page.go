package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"

	"github.com/seekr-osint/seekr/internal/scan/httpx"
)

// Page is the readable content of a web page.
type Page struct {
	URL         string            `json:"url"`
	FinalURL    string            `json:"final_url"`
	Status      int               `json:"status"`
	ContentType string            `json:"content_type"`
	Title       string            `json:"title,omitempty"`
	Description string            `json:"description,omitempty"`
	Meta        map[string]string `json:"meta,omitempty"`
	// JSONLD holds structured data blocks (schema.org Person, Article, …),
	// which profiles and articles often carry.
	JSONLD    []string   `json:"json_ld,omitempty"`
	Text      string     `json:"text"`
	Truncated bool       `json:"truncated"`
	Links     []PageLink `json:"links,omitempty"`
	// Images are the page's preview image (og:image) and content images,
	// for save_image. Icons, logos and tracking pixels are left out.
	Images []PageImage `json:"images,omitempty"`
	// Rendered is set when the page was loaded in a headless browser.
	Rendered bool `json:"rendered,omitempty"`
	// Session names the saved site login the page was read with.
	Session string `json:"session,omitempty"`
	// Warning explains a likely incomplete result, such as a login wall.
	Warning string `json:"warning,omitempty"`
	// CachedAt is set when the page comes from seekr's cache.
	CachedAt string `json:"cached_at,omitempty"`
}

// PageImage is an image on a page.
type PageImage struct {
	URL     string `json:"url"`
	Alt     string `json:"alt,omitempty"`
	Caption string `json:"caption,omitempty"` // the enclosing figure's caption
	// Source is "meta" for og:image / twitter:image, else "img".
	Source string `json:"source"`
	Width  int    `json:"width,omitempty"` // from the HTML attributes, when given
	Height int    `json:"height,omitempty"`
}

// PageLink is a link on a page.
type PageLink struct {
	Text string `json:"text,omitempty"`
	URL  string `json:"url"`
}

const (
	maxPageLinks  = 150
	maxPageImages = 40
	maxJSONLD     = 3
	maxJSONLDSize = 4000
)

// ReadPage fetches a page and extracts its readable text, metadata and
// links. maxChars limits the text.
func ReadPage(ctx context.Context, hc *httpx.Client, rawURL string, maxChars int) (*Page, error) {
	resp, err := hc.Get(ctx, rawURL, map[string]string{"Accept": "text/html,application/xhtml+xml,application/json,text/plain;q=0.9,*/*;q=0.5"})
	if err != nil {
		return nil, err
	}
	return ParsePage(rawURL, resp.FinalURL, resp.StatusCode, resp.Header.Get("Content-Type"), resp.Body, maxChars)
}

// ParsePage extracts the readable text, metadata and links of a fetched or
// browser-rendered page.
func ParsePage(rawURL, finalURL string, status int, contentType string, body []byte, maxChars int) (*Page, error) {
	p := &Page{URL: rawURL, FinalURL: finalURL, Status: status}
	if p.FinalURL == "" {
		p.FinalURL = rawURL
	}
	ct, _, _ := mime.ParseMediaType(contentType)
	p.ContentType = ct
	switch {
	case ct == "" || strings.Contains(ct, "html"):
		readHTML(p, body, maxChars)
	case strings.Contains(ct, "json") || strings.HasPrefix(ct, "text/"):
		text := string(body)
		if strings.Contains(ct, "json") {
			var v any
			if json.Unmarshal(body, &v) == nil {
				if b, err := json.MarshalIndent(v, "", " "); err == nil {
					text = string(b)
				}
			}
		}
		p.Text, p.Truncated = clip(text, maxChars)
	default:
		return nil, fmt.Errorf("not a text page (%s); use document_metadata for files", ct)
	}
	if !utf8.ValidString(p.Text) {
		p.Text = strings.ToValidUTF8(p.Text, "")
	}
	return p, nil
}

var spaceRe = regexp.MustCompile(`[ \t\f\r\x{00a0}]+`)
var blankLinesRe = regexp.MustCompile(`\n{3,}`)

func readHTML(p *Page, body []byte, maxChars int) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		p.Text, p.Truncated = clip(string(body), maxChars)
		return
	}
	base, _ := url.Parse(p.FinalURL)
	p.Title = strings.TrimSpace(doc.Find("title").First().Text())
	p.Meta = map[string]string{}
	doc.Find("meta").Each(func(_ int, s *goquery.Selection) {
		k := strings.ToLower(s.AttrOr("property", s.AttrOr("name", "")))
		v := strings.TrimSpace(s.AttrOr("content", ""))
		if k == "" || v == "" || len(p.Meta) >= 40 {
			return
		}
		if k == "description" || k == "author" || k == "keywords" || strings.HasPrefix(k, "og:") || strings.HasPrefix(k, "article:") ||
			strings.HasPrefix(k, "profile:") || strings.HasPrefix(k, "twitter:") || k == "geo.position" || k == "geo.placename" {
			p.Meta[k] = clipString(v, 500)
		}
	})
	p.Description = p.Meta["description"]
	if p.Description == "" {
		p.Description = p.Meta["og:description"]
	}
	if href, ok := doc.Find(`link[rel="canonical"]`).Attr("href"); ok {
		p.Meta["canonical"] = href
	}
	doc.Find(`script[type="application/ld+json"]`).Each(func(_ int, s *goquery.Selection) {
		if len(p.JSONLD) < maxJSONLD {
			if t := strings.TrimSpace(s.Text()); t != "" {
				p.JSONLD = append(p.JSONLD, clipString(t, maxJSONLDSize))
			}
		}
	})

	// Links, before the page chrome is removed: profile links often sit in
	// headers and footers.
	seen := map[string]bool{}
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		if len(p.Links) >= maxPageLinks {
			return
		}
		u, err := url.Parse(strings.TrimSpace(s.AttrOr("href", "")))
		if err != nil {
			return
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return
		}
		u.Fragment = ""
		abs := u.String()
		if seen[abs] {
			return
		}
		seen[abs] = true
		p.Links = append(p.Links, PageLink{Text: clipString(strings.Join(strings.Fields(s.Text()), " "), 120), URL: abs})
	})

	p.Images = pageImages(doc, base)

	doc.Find("script, style, noscript, svg, template, iframe, canvas, form, button, select, nav").Remove()
	root := doc.Find("main, article, [role=main]").First()
	if root.Length() == 0 || len(strings.TrimSpace(root.Text())) < 200 {
		root = doc.Find("body")
	}
	var sb strings.Builder
	for _, n := range root.Nodes {
		writeText(&sb, n)
	}
	text := spaceRe.ReplaceAllString(sb.String(), " ")
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(l)
	}
	text = blankLinesRe.ReplaceAllString(strings.Join(lines, "\n"), "\n\n")
	p.Text, p.Truncated = clip(strings.TrimSpace(text), maxChars)
}

var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "header": true, "footer": true, "aside": true, "main": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "li": true, "ul": true, "ol": true,
	"tr": true, "table": true, "blockquote": true, "pre": true, "br": true, "hr": true, "dt": true, "dd": true, "figcaption": true, "time": false,
}

func writeText(sb *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		sb.WriteString(n.Data)
		return
	case html.ElementNode, html.DocumentNode:
	default:
		return
	}
	block := n.Type == html.ElementNode && blockTags[n.Data]
	if block {
		sb.WriteString("\n")
	}
	if n.Type == html.ElementNode && n.Data == "li" {
		sb.WriteString("- ")
	}
	if n.Type == html.ElementNode && n.Data == "img" {
		for _, a := range n.Attr {
			if a.Key == "alt" && strings.TrimSpace(a.Val) != "" {
				sb.WriteString(" [image: " + strings.TrimSpace(a.Val) + "] ")
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		writeText(sb, c)
	}
	if block {
		sb.WriteString("\n")
	}
}

func clip(s string, n int) (string, bool) {
	if n <= 0 || len(s) <= n {
		return s, false
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…", true
}

func clipString(s string, n int) string {
	out, _ := clip(s, n)
	return out
}

// junkImage matches image URLs that are page chrome rather than content.
var junkImage = regexp.MustCompile(`(?i)(^|[/_.-])(logo|icon|favicon|sprite|emoji|spacer|pixel|blank|badge|loader|spinner|placeholder|flag)s?([/_.-]|$)|\.svg(\?|$)|/(ads?|tracking|beacon)/`)

func pageImages(doc *goquery.Document, base *url.URL) []PageImage {
	var out []PageImage
	seen := map[string]bool{}
	add := func(raw string, img PageImage) {
		raw = strings.TrimSpace(raw)
		if raw == "" || strings.HasPrefix(raw, "data:") || len(out) >= maxPageImages {
			return
		}
		u, err := url.Parse(raw)
		if err != nil {
			return
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return
		}
		u.Fragment = ""
		abs := u.String()
		if seen[abs] || junkImage.MatchString(u.Path) {
			return
		}
		// Tracking pixels and icons are tiny.
		if (img.Width > 0 && img.Width < 48) || (img.Height > 0 && img.Height < 48) {
			return
		}
		seen[abs] = true
		img.URL = abs
		out = append(out, img)
	}
	for _, k := range []string{"og:image", "og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src"} {
		doc.Find(`meta[property="` + k + `"], meta[name="` + k + `"]`).Each(func(_ int, s *goquery.Selection) {
			add(s.AttrOr("content", ""), PageImage{Source: "meta", Alt: s.Parent().Find(`meta[property="og:image:alt"]`).AttrOr("content", "")})
		})
	}
	doc.Find("img").Each(func(_ int, s *goquery.Selection) {
		src := largestSrc(s.AttrOr("srcset", s.AttrOr("data-srcset", "")))
		if src == "" {
			for _, a := range []string{"data-src", "data-original", "data-lazy-src", "data-delayed-url", "src"} {
				if v := strings.TrimSpace(s.AttrOr(a, "")); v != "" && !strings.HasPrefix(v, "data:") {
					src = v
					break
				}
			}
		}
		w, _ := strconv.Atoi(strings.TrimSuffix(s.AttrOr("width", ""), "px"))
		h, _ := strconv.Atoi(strings.TrimSuffix(s.AttrOr("height", ""), "px"))
		caption := strings.Join(strings.Fields(s.Closest("figure").Find("figcaption").First().Text()), " ")
		add(src, PageImage{Source: "img", Alt: clipString(strings.TrimSpace(s.AttrOr("alt", "")), 200), Caption: clipString(caption, 300), Width: w, Height: h})
	})
	return out
}

// largestSrc returns the widest candidate of a srcset.
func largestSrc(srcset string) string {
	best, bestW := "", -1.0
	for _, c := range strings.Split(srcset, ",") {
		f := strings.Fields(strings.TrimSpace(c))
		if len(f) == 0 {
			continue
		}
		w := 0.0
		if len(f) > 1 {
			d := strings.TrimRight(f[1], "wx")
			w, _ = strconv.ParseFloat(d, 64)
			if strings.HasSuffix(f[1], "x") {
				w *= 1000
			}
		}
		if w > bestW {
			best, bestW = f[0], w
		}
	}
	return best
}
