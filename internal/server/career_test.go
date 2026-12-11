package server

import (
	"net/http"
	"testing"

	"github.com/seekr-osint/seekr/internal/store"
)

func TestNormalizeCareerDate(t *testing.T) {
	for in, want := range map[string]string{
		"2016-03": "2016-03", "2016": "2016", "2016-03-01": "2016-03-01", "Mar 2016": "2016-03", "March 2016": "2016-03",
		"03/2016": "2016-03", "01.03.2016": "2016-03-01", "present": "", "Present": "", " 2021-01 ": "2021-01", "spring 2019": "spring 2019",
	} {
		if got := normalizeCareerDate(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestCareerItems(t *testing.T) {
	e := newEnv(t, nil)
	var p store.Person
	e.do("POST", "/api/people", map[string]any{"name": "Jane"}, &p)
	var it store.Item
	code := e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "occupation", "start_date": "Mar 2016", "end_date": "present",
		"data": map[string]any{"title": " Senior Software Engineer ", "organization": "Google LLC", "location": "", "employment_type": "full-time"}}, &it)
	if code != http.StatusCreated || it.Value != "Senior Software Engineer at Google LLC" || it.StartDate != "2016-03" || it.EndDate != "" {
		t.Fatalf("occupation: %d %+v", code, it)
	}
	if _, ok := it.Data["location"]; ok || it.Data["title"] != "Senior Software Engineer" {
		t.Errorf("fields should be trimmed and empty ones dropped: %+v", it.Data)
	}
	e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "education", "data": map[string]any{"title": "PhD", "organization": "TUM"}}, &it)
	if it.Value != "PhD, TUM" {
		t.Errorf("education value: %q", it.Value)
	}
	if code := e.do("POST", "/api/people/"+p.ID+"/items", map[string]any{"kind": "occupation", "data": map[string]any{}}, nil); code != http.StatusBadRequest {
		t.Errorf("empty occupation accepted: %d", code)
	}
}

func TestPlaceDates(t *testing.T) {
	it := store.Item{Kind: "address", Value: "Karlsruhe", StartDate: "Oct 2019", EndDate: "present", Data: store.JSONMap{}}
	normalizeCareer(&it)
	if it.StartDate != "2019-10" || it.EndDate != "" {
		t.Errorf("place dates: %+v", it)
	}
}
