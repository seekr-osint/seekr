package guide

import (
	"slices"
	"testing"
)

func TestSites(t *testing.T) {
	all := Sites("", "")
	if len(all) < 90 {
		t.Fatalf("only %d sites", len(all))
	}
	for _, s := range all {
		if s.Domain == "" || s.Name == "" || Countries[s.Country] == "" || !slices.Contains(Categories, s.Category) {
			t.Errorf("bad site: %+v", s)
		}
	}
	for _, s := range Sites("de", "name") {
		if s.Category != "name" || (s.Country != "de" && s.Country != "ww") {
			t.Errorf("filter: %+v", s)
		}
	}
	if len(Sites("de", "name")) == 0 {
		t.Error("no German name lookup sites")
	}
}
