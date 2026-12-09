package store

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
)

// WalletOwner is a person with a crypto wallet identifier.
type WalletOwner struct {
	Address    string `json:"address"`
	ItemID     string `json:"item_id"`
	PersonID   string `json:"person_id"`
	PersonName string `json:"person_name"`
}

// WalletOwners finds the people whose crypto wallet identifiers match the
// given addresses (case-insensitively).
func (s *Store) WalletOwners(ctx context.Context, addresses []string) ([]WalletOwner, error) {
	out := []WalletOwner{}
	if len(addresses) == 0 {
		return out, nil
	}
	lower := make([]string, len(addresses))
	for i, a := range addresses {
		lower[i] = strings.ToLower(strings.TrimSpace(a))
	}
	list, _ := json.Marshal(lower)
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.value, i.id, i.person_id, p.name FROM items i JOIN people p ON p.id = i.person_id
		WHERE i.kind = 'crypto' AND lower(i.value) IN (SELECT value FROM json_each(?))
		ORDER BY p.name`, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var o WalletOwner
		if err := rows.Scan(&o.Address, &o.ItemID, &o.PersonID, &o.PersonName); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// TxLink connects two people whose wallets transacted with each other,
// as recorded by wallet lookups (the counterparties stored on a crypto
// identifier).
type TxLink struct {
	PersonA string `json:"person_a"`
	WalletA string `json:"wallet_a"`
	PersonB string `json:"person_b"`
	WalletB string `json:"wallet_b"`
	// Txs is the number of transactions between the two wallets.
	Txs int `json:"txs"`
}

// TransactionLinks returns all links between people found in the stored
// counterparties of their wallets. A pair seen from both sides (both
// wallets looked up) is reported once, with the higher count.
func (s *Store) TransactionLinks(ctx context.Context) ([]TxLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.person_id, i.value, o.person_id, o.value, COALESCE(json_extract(c.value, '$.txs'), 1)
		FROM items i, json_each(i.data, '$.lookup.flows.counterparties') c
		JOIN items o ON o.kind = 'crypto' AND lower(o.value) = lower(json_extract(c.value, '$.address'))
		WHERE i.kind = 'crypto' AND o.person_id <> i.person_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type key struct{ a, wa, b, wb string }
	by := map[key]*TxLink{}
	for rows.Next() {
		var l TxLink
		if err := rows.Scan(&l.PersonA, &l.WalletA, &l.PersonB, &l.WalletB, &l.Txs); err != nil {
			return nil, err
		}
		// Normalize the direction so both sides of a pair share one key.
		if l.PersonA > l.PersonB || (l.PersonA == l.PersonB && strings.ToLower(l.WalletA) > strings.ToLower(l.WalletB)) {
			l.PersonA, l.PersonB, l.WalletA, l.WalletB = l.PersonB, l.PersonA, l.WalletB, l.WalletA
		}
		k := key{l.PersonA, strings.ToLower(l.WalletA), l.PersonB, strings.ToLower(l.WalletB)}
		if have := by[k]; have == nil {
			by[k] = &l
		} else if l.Txs > have.Txs {
			have.Txs = l.Txs
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []TxLink{}
	for _, l := range by {
		out = append(out, *l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].PersonA != out[j].PersonA {
			return out[i].PersonA < out[j].PersonA
		}
		if out[i].PersonB != out[j].PersonB {
			return out[i].PersonB < out[j].PersonB
		}
		return out[i].WalletA < out[j].WalletA
	})
	return out, nil
}
