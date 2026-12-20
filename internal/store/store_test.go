package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMigrationsAndVersionGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	v, _ := s.SchemaVersion(context.Background())
	if v != len(migrations) {
		t.Fatalf("schema version %d, want %d", v, len(migrations))
	}
	// Simulate a database written by a newer seekr.
	s.DB().Exec(`PRAGMA user_version = 999`)
	s.Close()
	if _, err := Open(path); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("expected ErrSchemaTooNew, got %v", err)
	}
}

func TestPeopleCRUDAndSearch(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	p := Person{Name: "Jane Roe", Aliases: StringList{"jr", " jr ", ""}, Tags: StringList{"Case-1", "case-1"}}
	if err := s.CreatePerson(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.Kind != KindTarget || len(p.Aliases) != 1 || len(p.Tags) != 1 {
		t.Fatalf("normalization failed: %+v", p)
	}
	other := Person{Name: "John Doe", Kind: KindSockPuppet}
	s.CreatePerson(ctx, &other)
	s.CreateItem(ctx, &Item{PersonID: p.ID, Kind: "email", Value: "jane@example.com"})
	s.UpsertAccount(ctx, &Account{PersonID: other.ID, Service: "GitHub", Username: "jdoe_99"})

	for q, want := range map[string]string{"jane@": "Jane Roe", "JDOE_": "John Doe", "jr": "Jane Roe", "100%": ""} {
		res, err := s.ListPeople(ctx, PeopleFilter{Query: q})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if len(res) == 1 {
			got = res[0].Name
		}
		if got != want {
			t.Errorf("query %q: got %q (%d results), want %q", q, got, len(res), want)
		}
	}
	if res, _ := s.ListPeople(ctx, PeopleFilter{Tag: "CASE-1"}); len(res) != 1 {
		t.Errorf("tag filter: %d", len(res))
	}
	if res, _ := s.ListPeople(ctx, PeopleFilter{Kind: KindSockPuppet}); len(res) != 1 || res[0].AccountCount != 1 {
		t.Errorf("kind filter: %+v", res)
	}
	if tags, _ := s.AllTags(ctx); len(tags) != 1 || tags[0] != "Case-1" {
		t.Errorf("tags: %v", tags)
	}

	p.Summary = "updated"
	if err := s.UpdatePerson(ctx, &p); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePerson(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetPerson(ctx, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("expected not found after delete")
	}
	if items, _ := s.ListItems(ctx, p.ID); len(items) != 0 {
		t.Errorf("items should cascade")
	}
	if err := s.DeletePerson(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting missing person: %v", err)
	}
}

func TestAccountUpsertKeepsStatusAndRecordsHistory(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	p := Person{Name: "A"}
	s.CreatePerson(ctx, &p)
	a := Account{PersonID: p.ID, Service: "GitHub", Username: "a", Bio: "v1", Data: JSONMap{"followers": "1"}}
	if err := s.UpsertAccount(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if a.Status != AccountFound {
		t.Fatalf("new accounts are pending review: %s", a.Status)
	}
	a.Status = AccountRejected
	s.UpdateAccount(ctx, &a)

	// A rescan with the same data must not reset the review status or add history.
	again := Account{PersonID: p.ID, Service: "GitHub", Username: "A", Bio: "v1", Data: JSONMap{"followers": "1"}}
	s.UpsertAccount(ctx, &again)
	if again.ID != a.ID || again.Status != AccountRejected {
		t.Fatalf("upsert should update the existing account and keep its status: %+v", again)
	}
	h, _ := s.AccountHistory(ctx, a.ID)
	if len(h) != 1 {
		t.Fatalf("unchanged profile must not create a snapshot, got %d", len(h))
	}
	changed := Account{PersonID: p.ID, Service: "GitHub", Username: "a", Bio: "v2", Data: JSONMap{"followers": "1"}}
	s.UpsertAccount(ctx, &changed)
	h, _ = s.AccountHistory(ctx, a.ID)
	if len(h) != 2 || h[0].Bio != "v2" || h[1].Bio != "v1" {
		t.Fatalf("history: %+v", h)
	}
}

func TestRelationsOrgsMediaGraphData(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	a, b := Person{Name: "A"}, Person{Name: "B"}
	s.CreatePerson(ctx, &a)
	s.CreatePerson(ctx, &b)
	if err := s.CreateRelation(ctx, &Relation{PersonID: a.ID, OtherID: a.ID, Type: "self"}); err == nil {
		t.Error("self relation must be rejected")
	}
	if err := s.CreateRelation(ctx, &Relation{PersonID: a.ID, OtherID: b.ID, Type: "partner"}); err != nil {
		t.Fatal(err)
	}
	rv, _ := s.ListRelations(ctx, b.ID)
	if len(rv) != 1 || rv[0].Outgoing || rv[0].OtherName != "A" {
		t.Errorf("relation view from B: %+v", rv)
	}
	o := Organization{Name: "ACME"}
	s.CreateOrganization(ctx, &o)
	s.CreateMembership(ctx, &Membership{OrgID: o.ID, PersonID: a.ID, Role: "CEO"})
	if got, _ := s.GetOrganization(ctx, o.ID); got.MemberCount != 1 {
		t.Errorf("member count: %d", got.MemberCount)
	}
	if ms, _ := s.ListMembershipsByPerson(ctx, a.ID); len(ms) != 1 || ms[0].OrgName != "ACME" {
		t.Errorf("memberships: %+v", ms)
	}

	m := MediaInfo{PersonID: a.ID, Mime: "image/png"}
	if err := s.CreateMedia(ctx, &m, []byte("img")); err != nil {
		t.Fatal(err)
	}
	dup := MediaInfo{PersonID: a.ID, Mime: "image/png"}
	s.CreateMedia(ctx, &dup, []byte("img"))
	if dup.ID != m.ID {
		t.Errorf("identical upload should be deduplicated")
	}
	a.AvatarID = m.ID
	s.UpdatePerson(ctx, &a)
	s.DeleteMedia(ctx, m.ID)
	if p, _ := s.GetPerson(ctx, a.ID); p.AvatarID != "" {
		t.Errorf("deleting the avatar image should clear avatar_id")
	}

	s.CreateItem(ctx, &Item{PersonID: a.ID, Kind: "email", Value: "Shared@Example.com"})
	s.CreateItem(ctx, &Item{PersonID: b.ID, Kind: "email", Value: "shared@example.com"})
	s.CreateItem(ctx, &Item{PersonID: b.ID, Kind: "email", Value: "only-b@example.com"})
	shared, _ := s.SharedItems(ctx)
	if len(shared) != 1 || shared[0].Value != "shared@example.com" || len(shared[0].PersonIDs) != 2 {
		t.Errorf("shared items: %+v", shared)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	src := open(t)
	ctx := context.Background()
	a, b := Person{Name: "A", Tags: StringList{"x"}}, Person{Name: "B"}
	src.CreatePerson(ctx, &a)
	src.CreatePerson(ctx, &b)
	src.CreateItem(ctx, &Item{PersonID: a.ID, Kind: "phone", Value: "+49 30 901820"})
	src.UpsertAccount(ctx, &Account{PersonID: a.ID, Service: "GitHub", Username: "a", Status: AccountConfirmed})
	src.CreateRelation(ctx, &Relation{PersonID: a.ID, OtherID: b.ID, Type: "sibling"})
	o := Organization{Name: "Org"}
	src.CreateOrganization(ctx, &o)
	src.CreateMembership(ctx, &Membership{OrgID: o.ID, PersonID: b.ID})
	src.CreateMedia(ctx, &MediaInfo{PersonID: a.ID, Mime: "image/png"}, []byte("\x89PNG\r\n\x1a\n"))

	dump, err := src.Export(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dst := open(t)
	raw := mustJSON(t, dump)
	res, err := dst.Import(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	if res.People != 2 || res.Organizations != 1 {
		t.Fatalf("import result: %+v", res)
	}
	d, err := dst.GetPersonDetail(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 1 || len(d.Accounts) != 1 || d.Accounts[0].Status != AccountConfirmed || len(d.Relations) != 1 || len(d.Media) != 1 {
		t.Errorf("round trip lost data: %+v", d)
	}
	if bd, _ := dst.GetPersonDetail(ctx, b.ID); len(bd.Memberships) != 1 {
		t.Errorf("membership lost")
	}
	// Importing twice skips existing records.
	res, err = dst.Import(ctx, raw)
	if err != nil || res.People != 0 || res.Skipped != 2 {
		t.Errorf("second import: %+v %v", res, err)
	}
}

func TestImportLegacy(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	legacy := `{
	  "1": {"id":"1","name":"Old Target","maidenname":"Smith","age":42,"bday":"1980-01-01","address":"Main St 1",
	        "occupation":"Dev","prevoccupation":"Student","pets":"cat","religion":"Atheism","notes":"n",
	        "phone":{"+4930901820":{"number":"+4930901820"}},
	        "ips":{"1.1.1.1":{"ip":"1.1.1.1"}},
	        "hobbies":{"chess":{"hobby":"chess"}},
	        "email":{"a@b.com":{"mail":"a@b.com","src":"github"}},
	        "pictures":{"1":{"img":"iVBORw0KGgo="}},
	        "accounts":{"GitHub-old":{"input_data":{"user":{"Username":"old"},"service":{"name":"GitHub"}},"info":{"url":"https://github.com/old","bio":{"latest":{"data":{"bio":"hi"}}}}}},
	        "tags":[{"name":"legacy"}]},
	  "2": {"id":"2","name":""}
	}`
	res, err := s.Import(ctx, []byte(legacy))
	if err != nil {
		t.Fatal(err)
	}
	if res.People != 1 {
		t.Fatalf("expected 1 person (empty names skipped), got %+v", res)
	}
	people, _ := s.ListPeople(ctx, PeopleFilter{})
	d, _ := s.GetPersonDetail(ctx, people[0].ID)
	kinds := map[string]int{}
	for _, it := range d.Items {
		kinds[it.Kind]++
	}
	want := map[string]int{"address": 1, "occupation": 2, "phone": 1, "ip": 1, "hobby": 1, "email": 1}
	for k, n := range want {
		if kinds[k] != n {
			t.Errorf("kind %s: %d, want %d", k, kinds[k], n)
		}
	}
	if len(d.Aliases) != 1 || d.Aliases[0] != "Smith" || !strings.Contains(d.Notes, "Pets: cat") || !strings.Contains(d.Notes, "Age") {
		t.Errorf("person fields: %+v", d.Person)
	}
	if len(d.Accounts) != 1 || d.Accounts[0].Bio != "hi" || len(d.Media) != 1 {
		t.Errorf("accounts/media: %+v %+v", d.Accounts, d.Media)
	}
	if _, err := s.Import(ctx, []byte(`not json`)); err == nil {
		t.Error("garbage must fail")
	}
}
