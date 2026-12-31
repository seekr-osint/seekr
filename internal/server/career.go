package server

import (
	"strings"
	"time"

	"github.com/seekr-osint/seekr/internal/store"
)

// careerKinds are the item kinds shown as a career timeline. Their data
// holds structured fields; the value is a one-line summary built from them.
var careerKinds = map[string]bool{"occupation": true, "education": true}

// careerFields are the structured fields of occupation and education items:
// for education, title is the degree and organization the school.
var careerFields = []string{"title", "organization", "employment_type", "field", "location", "description", "url"}

// normalizeCareer trims the structured fields of an occupation or education
// item, builds its value from them when it is empty, and normalizes its
// dates to YYYY, YYYY-MM or YYYY-MM-DD so they sort.
func normalizeCareer(it *store.Item) {
	if it.Kind == "address" || it.Kind == "location" {
		// Places form a history too: same date handling.
		it.StartDate = normalizeCareerDate(it.StartDate)
		it.EndDate = normalizeCareerDate(it.EndDate)
		return
	}
	if !careerKinds[it.Kind] {
		return
	}
	for _, k := range careerFields {
		if v, ok := it.Data[k].(string); ok {
			if v = strings.TrimSpace(v); v == "" {
				delete(it.Data, k)
			} else {
				it.Data[k] = v
			}
		}
	}
	if it.Value == "" {
		title, _ := it.Data["title"].(string)
		org, _ := it.Data["organization"].(string)
		switch {
		case title != "" && org != "" && it.Kind == "education":
			it.Value = title + ", " + org
		case title != "" && org != "":
			it.Value = title + " at " + org
		default:
			it.Value = title + org
		}
	}
	it.StartDate = normalizeCareerDate(it.StartDate)
	it.EndDate = normalizeCareerDate(it.EndDate)
}

var careerDateLayouts = []struct{ in, out string }{
	{"2006-01-02", "2006-01-02"}, {"2006-01", "2006-01"}, {"2006", "2006"},
	{"2006/01", "2006-01"}, {"01/2006", "2006-01"}, {"1/2006", "2006-01"}, {"01.2006", "2006-01"},
	{"02.01.2006", "2006-01-02"}, {"Jan 2006", "2006-01"}, {"January 2006", "2006-01"}, {"Jan. 2006", "2006-01"},
}

// normalizeCareerDate turns common date spellings into ISO form. "present",
// "current" and "now" mean an ongoing position (empty end date). Anything
// it does not understand is kept as written.
func normalizeCareerDate(v string) string {
	v = strings.TrimSpace(v)
	switch strings.ToLower(v) {
	case "present", "current", "now", "heute", "today", "ongoing":
		return ""
	}
	for _, l := range careerDateLayouts {
		if t, err := time.Parse(l.in, v); err == nil {
			return t.Format(l.out)
		}
	}
	return v
}
