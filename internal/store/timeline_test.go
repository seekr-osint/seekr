package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPersonTimelineCollectsDatedHistory(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := Person{Name: "Jane Doe"}
	if err := s.CreatePerson(ctx, &p); err != nil {
		t.Fatal(err)
	}
	it := Item{PersonID: p.ID, Kind: "email", Value: "jane@example.org", Status: ItemConfirmed}
	if err := s.CreateItem(ctx, &it); err != nil {
		t.Fatal(err)
	}
	ev, err := s.PersonTimeline(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]bool{}
	for _, e := range ev {
		kinds[e.Kind] = true
		if e.At == "" {
			t.Errorf("event without a date: %+v", e)
		}
	}
	if !kinds["person"] || !kinds["identifier"] {
		t.Fatalf("missing person or identifier events: %+v", ev)
	}
	for i := 1; i < len(ev); i++ {
		if ev[i-1].At < ev[i].At {
			t.Fatal("events are not newest first")
		}
	}
}
