package store

import (
	"context"
	"strings"
	"testing"
)

func TestWalletOwnersAndTransactionLinks(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	alice, bob, carol := Person{Name: "Alice"}, Person{Name: "Bob"}, Person{Name: "Carol"}
	for _, p := range []*Person{&alice, &bob, &carol} {
		if err := s.CreatePerson(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	const wa, wb = "0xAAAA000000000000000000000000000000000001", "0xbbbb000000000000000000000000000000000002"
	flows := func(addrs ...string) JSONMap {
		var cps []any
		for i, a := range addrs {
			cps = append(cps, map[string]any{"address": a, "txs": i + 2})
		}
		return JSONMap{"lookup": map[string]any{"flows": map[string]any{"counterparties": cps}}}
	}
	// Alice's wallet was looked up and paid Bob's wallet (address in other case).
	s.CreateItem(ctx, &Item{PersonID: alice.ID, Kind: "crypto", Value: wa, Data: flows(strings.ToUpper(wb[2:])+"x", strings.ToLower(wb))})
	// Bob's wallet was looked up too and lists Alice's: still one link.
	s.CreateItem(ctx, &Item{PersonID: bob.ID, Kind: "crypto", Value: wb, Data: flows(wa)})
	// Carol has an unrelated wallet.
	s.CreateItem(ctx, &Item{PersonID: carol.ID, Kind: "crypto", Value: "bc1qcarol"})

	owners, err := s.WalletOwners(ctx, []string{strings.ToLower(wa), " BC1QCAROL ", "bc1qnobody"})
	if err != nil {
		t.Fatal(err)
	}
	if len(owners) != 2 || owners[0].PersonName != "Alice" || owners[1].PersonName != "Carol" {
		t.Fatalf("owners: %+v", owners)
	}

	links, err := s.TransactionLinks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0].Txs != 3 {
		t.Fatalf("links: %+v", links)
	}
	if !(links[0].PersonA == alice.ID && links[0].PersonB == bob.ID) && !(links[0].PersonA == bob.ID && links[0].PersonB == alice.ID) {
		t.Fatalf("link people: %+v", links[0])
	}

	sug, err := s.SuggestLinks(ctx, bob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sug) != 1 || sug[0].PersonID != alice.ID || !strings.Contains(strings.Join(sug[0].Reasons, ";"), "3 transactions between wallets 0xbbbb…0002 and 0xAAAA…0001") {
		t.Fatalf("suggestions: %+v", sug)
	}
	// Once related, the suggestion disappears.
	if err := s.CreateRelation(ctx, &Relation{PersonID: alice.ID, OtherID: bob.ID, Type: "Business partner"}); err != nil {
		t.Fatal(err)
	}
	if sug, _ = s.SuggestLinks(ctx, bob.ID); len(sug) != 0 {
		t.Fatalf("suggested although related: %+v", sug)
	}
}
