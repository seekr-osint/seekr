// Package guide holds the Guide: lookup sites (people search, phone
// books, company registers…) by country and kind of input.
package guide

import (
	_ "embed"
	"encoding/json"
	"net/url"
	"strings"
)

//go:embed sites.json
var raw []byte

// Site is one lookup site.
type Site struct {
	Country     string `json:"country"`
	Category    string `json:"category"`
	URL         string `json:"url"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Domain is the site's host without "www.", for site: searches.
	Domain string `json:"domain"`
}

// Countries and Categories name the codes used in Site.
var (
	Countries = map[string]string{"ww": "Worldwide", "us": "United States", "uk": "United Kingdom", "ca": "Canada",
		"au": "Australia", "de": "Germany", "fr": "France", "it": "Italy", "se": "Sweden", "ru": "Russia"}
	Categories = []string{"name", "email", "username", "phone", "address", "business", "vin", "ip", "domain"}
)

var sites = func() []Site {
	var out []Site
	if err := json.Unmarshal(raw, &out); err != nil {
		panic("guide: " + err.Error())
	}
	for i := range out {
		if u, err := url.Parse(out[i].URL); err == nil {
			out[i].Domain = strings.TrimPrefix(u.Hostname(), "www.")
		}
	}
	return out
}()

// Sites returns the sites for a country and category; empty matches all.
// Worldwide sites are included for every country.
func Sites(country, category string) []Site {
	out := []Site{}
	for _, s := range sites {
		if (country == "" || s.Country == country || s.Country == "ww") && (category == "" || s.Category == category) {
			out = append(out, s)
		}
	}
	return out
}
