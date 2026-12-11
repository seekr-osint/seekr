package tools

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadPage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/profile":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><html><head><title>Jane Doe (@jdoe)</title>
			<meta name="description" content="Photographer in Leipzig">
			<meta property="og:image" content="https://cdn.example/jane.jpg">
			<script type="application/ld+json">{"@type":"Person","name":"Jane Doe","homeLocation":"Leipzig"}</script>
			<style>.x{color:red}</style><script>var tracking = 1;</script></head>
			<body><nav><a href="/">Home</a> Menu stuff</nav>
			<main><h1>Jane Doe</h1><p>Hi, I shoot <b>street</b> photos.</p>
			<ul><li>Leipzig, Germany</li><li>Joined March 2019</li></ul>
			<p>Also on <a href="https://mastodon.social/@jdoe">Mastodon</a> and <a href="mailto:jane@example.com">mail</a>.
			Filler text to make the main section long enough to be preferred over the whole body of the page, which includes navigation and other chrome.</p>
			<img src="a.jpg" alt="Jane at the harbour"></main>
			<footer><a href="/about#team">About</a></footer></body></html>`)
		case "/api":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"user":{"name":"jdoe","karma":12}}`)
		case "/file":
			w.Header().Set("Content-Type", "application/zip")
			w.Write([]byte("PK"))
		}
	}))
	defer ts.Close()
	hc := flowClient(t)

	p, err := ReadPage(context.Background(), hc, ts.URL+"/profile", 10000)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "Jane Doe (@jdoe)" || p.Description != "Photographer in Leipzig" || p.Meta["og:image"] == "" {
		t.Fatalf("meta: %q %q %v", p.Title, p.Description, p.Meta)
	}
	if len(p.JSONLD) != 1 || !strings.Contains(p.JSONLD[0], `"homeLocation":"Leipzig"`) {
		t.Fatalf("json-ld: %v", p.JSONLD)
	}
	for _, want := range []string{"Jane Doe", "Hi, I shoot street photos.", "- Leipzig, Germany", "[image: Jane at the harbour]"} {
		if !strings.Contains(p.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, p.Text)
		}
	}
	for _, bad := range []string{"tracking", "color:red", "Menu stuff"} {
		if strings.Contains(p.Text, bad) {
			t.Errorf("text contains %q", bad)
		}
	}
	links := map[string]bool{}
	for _, l := range p.Links {
		links[l.URL] = true
	}
	if !links["https://mastodon.social/@jdoe"] || !links[ts.URL+"/about"] || !links[ts.URL+"/"] || links["mailto:jane@example.com"] {
		t.Errorf("links: %v", p.Links)
	}

	short, _ := ReadPage(context.Background(), hc, ts.URL+"/profile", 20)
	if !short.Truncated || len(short.Text) > 30 {
		t.Errorf("not truncated: %q", short.Text)
	}
	j, err := ReadPage(context.Background(), hc, ts.URL+"/api", 1000)
	if err != nil || !strings.Contains(j.Text, `"karma": 12`) {
		t.Errorf("json: %v %+v", err, j)
	}
	if _, err := ReadPage(context.Background(), hc, ts.URL+"/file", 1000); err == nil {
		t.Error("binary file accepted")
	}
}

func TestPageImages(t *testing.T) {
	body := `<html><head><meta property="og:image" content="https://cdn.example.com/u/42.jpg"></head><body>
		<img src="/static/logo.png" alt="Logo">
		<img src="/px.gif" width="1" height="1">
		<img src="data:image/png;base64,xx">
		<img src="/icons/search.svg">
		<figure><img src="/small.jpg" srcset="/small.jpg 320w, /large.jpg 1280w" alt="Jane at the lab"><figcaption>Jane Doe (left) at KIT</figcaption></figure>
		<img data-src="/lazy.webp" src="data:image/gif;base64,R0" alt="lazy">
		<img src="https://cdn.example.com/u/42.jpg">
	</body></html>`
	p, err := ParsePage("https://example.com/a", "https://example.com/news/a", 200, "text/html", []byte(body), 1000)
	if err != nil {
		t.Fatal(err)
	}
	want := []PageImage{
		{URL: "https://cdn.example.com/u/42.jpg", Source: "meta"},
		{URL: "https://example.com/large.jpg", Source: "img", Alt: "Jane at the lab", Caption: "Jane Doe (left) at KIT"},
		{URL: "https://example.com/lazy.webp", Source: "img", Alt: "lazy"},
	}
	if len(p.Images) != len(want) {
		t.Fatalf("images: %+v", p.Images)
	}
	for i, w := range want {
		if p.Images[i] != w {
			t.Errorf("image %d: %+v, want %+v", i, p.Images[i], w)
		}
	}
}
