package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestNameMatching(t *testing.T) {
	cases := map[[2]string]string{
		{"Jane Doe", "jane  doe"}:  "exact",
		{"Doe, Jane", "Jane Doe"}:  "reordered",
		{"Jané Dóe", "Jane Doe"}:   "exact",
		{"Jane Doe", "Jane Dooe"}:  "close",
		{"Jan Doe", "Jane Doe"}:    "close",
		{"Jan Doe", "Joan Smith"}:  "",
		{"Li", "Li"}:               "exact",
		{"Ali Khan", "Ali Kahn"}:   "",
		{"Jane Doe", "John Smith"}: "",
	}
	for in, want := range cases {
		if got := nameMatch(in[0], in[1]); got != want {
			t.Errorf("nameMatch(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestSuggestLinksUsesSimilarNamesWithAFact(t *testing.T) {
	t.Setenv("SEEKR_CONFIG_DIR", t.TempDir())
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	jane := Person{Name: "Jane Doe", Birthday: "1990-01-02"}
	reordered := Person{Name: "Doe, Jane", Birthday: "1990-01-02"}
	otherDay := Person{Name: "Jane Doe", Birthday: "1975-05-05"}
	noFact := Person{Name: "Jane Doe"}
	for _, p := range []*Person{&jane, &reordered, &otherDay, &noFact} {
		if err := s.CreatePerson(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	sug, err := s.SuggestLinks(ctx, jane.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]LinkSuggestion{}
	for _, x := range sug {
		got[x.PersonID] = x
	}
	if _, ok := got[reordered.ID]; !ok {
		t.Fatalf("reordered name with the same birthday not suggested: %+v", sug)
	}
	if _, ok := got[otherDay.ID]; ok {
		t.Error("same name with another birthday should not be suggested")
	}
	if _, ok := got[noFact.ID]; ok {
		t.Error("same name without a shared fact should not be suggested")
	}
}
