package store

import (
	"context"
	"testing"
)

func TestVisits(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	p := &Person{Name: "Alice"}
	if err := s.CreatePerson(ctx, p); err != nil {
		t.Fatal(err)
	}
	v := &Visit{PersonID: p.ID, URL: "https://www.instagram.com/alice_b/", Reason: "second account?", RequestedBy: "ai:claude"}
	if err := s.CreateVisit(ctx, v); err != nil || v.ID == "" || v.Status != VisitPending || v.PersonName != "Alice" {
		t.Fatalf("%+v %v", v, err)
	}
	again := &Visit{PersonID: p.ID, URL: "http://instagram.com/alice_b"}
	if err := s.CreateVisit(ctx, again); err != nil || again.ID != v.ID {
		t.Fatalf("duplicate request: %+v", again)
	}
	e := &Evidence{PersonID: p.ID, URL: "https://instagram.com/alice_b"}
	if err := s.CreateEvidence(ctx, e, []byte("<html></html>"), nil); err != nil {
		t.Fatal(err)
	}
	done, err := s.CompleteVisits(ctx, "https://m.instagram.com/alice_b/", p.ID, e.ID)
	if err != nil || len(done) != 1 {
		t.Fatalf("complete: %v %v", done, err)
	}
	got, _ := s.GetVisit(ctx, v.ID)
	if got.Status != VisitDone || got.EvidenceID != e.ID || got.DoneAt == "" {
		t.Fatalf("%+v", got)
	}
	if l, _ := s.ListVisits(ctx, VisitFilter{Status: VisitPending}); len(l) != 0 {
		t.Fatalf("pending: %+v", l)
	}
	if SameVisitURL("https://twitter.com/Jack?lang=en") != "x.com/jack?lang=en" {
		t.Error(SameVisitURL("https://twitter.com/Jack?lang=en"))
	}
}
