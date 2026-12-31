package store

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// LinkSuggestion proposes that two people are related or the same person,
// because they share identifiers or accounts.
type LinkSuggestion struct {
	PersonID   string   `json:"person_id"`
	PersonName string   `json:"person_name"`
	PersonKind string   `json:"person_kind"`
	Reasons    []string `json:"reasons"`
	Score      int      `json:"score"`
}

// weight of a shared identifier kind for link suggestions: shared emails
// and accounts are strong signals, shared addresses or IPs weaker.
var shareWeight = map[string]int{
	"email": 5, "phone": 4, "username": 3, "crypto": 4, "document": 5, "vehicle": 3,
	"domain": 2, "website": 2, "ip": 1, "address": 2,
}

// SuggestLinks returns people sharing identifiers or accounts with personID
// that are not already related to it.
func (s *Store) SuggestLinks(ctx context.Context, personID string) ([]LinkSuggestion, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT o.person_id, i.kind, i.value FROM items i
		JOIN items o ON o.kind = i.kind AND lower(o.value) = lower(i.value) AND o.person_id <> i.person_id
		WHERE i.person_id = ?
		UNION ALL
		SELECT o.person_id, 'account', a.service || ' ' || a.username FROM accounts a
		JOIN accounts o ON o.service = a.service AND lower(o.username) = lower(a.username) AND o.person_id <> a.person_id
		WHERE a.person_id = ? AND a.status <> 'rejected' AND o.status <> 'rejected'`, personID, personID)
	if err != nil {
		return nil, err
	}
	by := map[string]*LinkSuggestion{}
	for rows.Next() {
		var pid, kind, value string
		if err := rows.Scan(&pid, &kind, &value); err != nil {
			rows.Close()
			return nil, err
		}
		sug := by[pid]
		if sug == nil {
			sug = &LinkSuggestion{PersonID: pid}
			by[pid] = sug
		}
		reason := "same " + kind + " " + value
		for _, r := range sug.Reasons {
			if r == reason {
				reason = ""
			}
		}
		if reason == "" {
			continue
		}
		sug.Reasons = append(sug.Reasons, reason)
		w := shareWeight[kind]
		if kind == "account" {
			w = 4
		}
		if w == 0 {
			w = 1
		}
		sug.Score += w
	}
	rows.Close()
	// Wallets that transacted with each other, from stored wallet lookups.
	links, err := s.TransactionLinks(ctx)
	if err != nil {
		return nil, err
	}
	for _, l := range links {
		other, mine, theirs := l.PersonB, l.WalletA, l.WalletB
		switch personID {
		case l.PersonA:
		case l.PersonB:
			other, mine, theirs = l.PersonA, l.WalletB, l.WalletA
		default:
			continue
		}
		sug := by[other]
		if sug == nil {
			sug = &LinkSuggestion{PersonID: other}
			by[other] = sug
		}
		n := "1 transaction"
		if l.Txs != 1 {
			n = fmt.Sprintf("%d transactions", l.Txs)
		}
		sug.Reasons = append(sug.Reasons, fmt.Sprintf("%s between wallets %s and %s", n, shortAddr(mine), shortAddr(theirs)))
		sug.Score += 3
	}
	// Similar names that agree on a birthday or nationality.
	similar, err := s.similarPeople(ctx, personID)
	if err != nil {
		return nil, err
	}
	for other, reasons := range similar {
		sug := by[other]
		if sug == nil {
			sug = &LinkSuggestion{PersonID: other}
			by[other] = sug
		}
		sug.Reasons = append(sug.Reasons, reasons...)
		sug.Score += 3
	}
	related, err := s.stringColumn(ctx, `SELECT other_id FROM relations WHERE person_id=? UNION SELECT person_id FROM relations WHERE other_id=?`, personID, personID)
	if err != nil {
		return nil, err
	}
	for _, r := range related {
		delete(by, r)
	}
	out := []LinkSuggestion{}
	for _, sug := range by {
		p, err := s.GetPerson(ctx, sug.PersonID)
		if err != nil {
			continue
		}
		sug.PersonName, sug.PersonKind = p.Name, p.Kind
		sort.Strings(sug.Reasons)
		out = append(out, *sug)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].PersonName < out[j].PersonName
	})
	return out, nil
}

// MergePeople moves everything from other into keep and deletes other. The
// other person's name becomes an alias; notes are appended; duplicate
// identifiers and accounts are dropped.
func (s *Store) MergePeople(ctx context.Context, keepID, otherID string) error {
	if keepID == otherID {
		return ErrNotFound
	}
	keep, err := s.GetPerson(ctx, keepID)
	if err != nil {
		return err
	}
	other, err := s.GetPerson(ctx, otherID)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	steps := []string{
		// identifiers: move those keep does not already have
		`DELETE FROM items WHERE person_id = ?2 AND EXISTS (SELECT 1 FROM items k WHERE k.person_id = ?1
			AND k.kind = items.kind AND lower(k.value) = lower(items.value))`,
		`UPDATE items SET person_id = ?1 WHERE person_id = ?2`,
		// duplicate accounts are dropped, but their history and videos are kept
		`UPDATE OR IGNORE account_avatars SET account_id = (SELECT k.id FROM accounts k JOIN accounts o ON k.service = o.service AND k.username = o.username WHERE k.person_id = ?1 AND o.person_id = ?2 AND o.id = account_avatars.account_id)
			WHERE account_id IN (SELECT o.id FROM accounts o JOIN accounts k ON k.service = o.service AND k.username = o.username WHERE o.person_id = ?2 AND k.person_id = ?1)`,
		`UPDATE OR IGNORE account_snapshots SET account_id = (SELECT k.id FROM accounts k JOIN accounts o ON k.service = o.service AND k.username = o.username WHERE k.person_id = ?1 AND o.person_id = ?2 AND o.id = account_snapshots.account_id)
			WHERE account_id IN (SELECT o.id FROM accounts o JOIN accounts k ON k.service = o.service AND k.username = o.username WHERE o.person_id = ?2 AND k.person_id = ?1)`,
		// a picture that both had is stored once
		`UPDATE account_snapshots SET avatar_id = COALESCE((SELECT n.id FROM account_avatars o JOIN account_avatars n ON n.sha256 = o.sha256
			WHERE o.id = account_snapshots.avatar_id AND n.account_id = account_snapshots.account_id), avatar_id)
			WHERE avatar_id <> '' AND account_id IN (SELECT id FROM accounts WHERE person_id = ?1)`,
		`UPDATE OR IGNORE channel_jobs SET account_id = (SELECT k.id FROM accounts k JOIN accounts o ON k.service = o.service AND k.username = o.username WHERE k.person_id = ?1 AND o.person_id = ?2 AND o.id = channel_jobs.account_id)
			WHERE account_id IN (SELECT o.id FROM accounts o JOIN accounts k ON k.service = o.service AND k.username = o.username WHERE o.person_id = ?2 AND k.person_id = ?1)`,
		`UPDATE OR IGNORE channel_videos SET account_id = (SELECT k.id FROM accounts k JOIN accounts o ON k.service = o.service AND k.username = o.username WHERE k.person_id = ?1 AND o.person_id = ?2 AND o.id = channel_videos.account_id)
			WHERE account_id IN (SELECT o.id FROM accounts o JOIN accounts k ON k.service = o.service AND k.username = o.username WHERE o.person_id = ?2 AND k.person_id = ?1)`,
		`DELETE FROM accounts WHERE person_id = ?2 AND EXISTS (SELECT 1 FROM accounts k WHERE k.person_id = ?1
			AND k.service = accounts.service AND k.username = accounts.username)`,
		`UPDATE accounts SET person_id = ?1 WHERE person_id = ?2`,
		// relations between the two disappear; others move
		`DELETE FROM relations WHERE (person_id = ?1 AND other_id = ?2) OR (person_id = ?2 AND other_id = ?1)`,
		`UPDATE relations SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE relations SET other_id = ?1 WHERE other_id = ?2`,
		`UPDATE memberships SET person_id = ?1 WHERE person_id = ?2`,
		`DELETE FROM media WHERE person_id = ?2 AND sha256 IN (SELECT sha256 FROM media WHERE person_id = ?1)`,
		`UPDATE media SET person_id = ?1 WHERE person_id = ?2`,
		`DELETE FROM files WHERE person_id = ?2 AND sha256 IN (SELECT sha256 FROM files WHERE person_id = ?1)`,
		`UPDATE files SET person_id = ?1 WHERE person_id = ?2`,
		`INSERT OR IGNORE INTO case_people (case_id, person_id, added_at) SELECT case_id, ?1, added_at FROM case_people WHERE person_id = ?2`,
		`UPDATE monitors SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE alerts SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE evidence SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE case_events SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE ai_log SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE note_suggestions SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE person_suggestions SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE person_suggestions SET created_id = ?1 WHERE created_id = ?2`,
	}
	for _, q := range steps {
		if _, err := tx.ExecContext(ctx, q, keepID, otherID); err != nil {
			return err
		}
	}
	keep.Aliases = cleanList(append(append(keep.Aliases, other.Name), other.Aliases...))
	keep.Tags = cleanList(append(keep.Tags, other.Tags...))
	if strings.TrimSpace(other.Notes) != "" {
		if keep.Notes != "" {
			keep.Notes += "\n\n"
		}
		keep.Notes += "Merged from " + other.Name + ":\n" + other.Notes
	}
	fill := func(dst *string, src string) {
		if *dst == "" {
			*dst = src
		}
	}
	fill(&keep.Birthday, other.Birthday)
	fill(&keep.Gender, other.Gender)
	fill(&keep.Nationality, other.Nationality)
	fill(&keep.Ethnicity, other.Ethnicity)
	fill(&keep.CivilStatus, other.CivilStatus)
	fill(&keep.Religion, other.Religion)
	fill(&keep.Summary, other.Summary)
	fill(&keep.AvatarID, other.AvatarID)
	if _, err := tx.ExecContext(ctx, `UPDATE people SET aliases=?, tags=?, notes=?, birthday=?, gender=?, nationality=?,
		ethnicity=?, civil_status=?, religion=?, summary=?, avatar_id=?, updated_at=? WHERE id=?`,
		keep.Aliases, keep.Tags, keep.Notes, keep.Birthday, keep.Gender, keep.Nationality, keep.Ethnicity,
		keep.CivilStatus, keep.Religion, keep.Summary, keep.AvatarID, now(), keepID); err != nil {
		return err
	}
	if err := recordNotes(ctx, tx, keepID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM people WHERE id = ?`, otherID); err != nil {
		return err
	}
	return tx.Commit()
}

// FindItem returns a person's identifier with the given kind and value
// (case-insensitive), or ErrNotFound.
func (s *Store) FindItem(ctx context.Context, personID, kind, value string) (Item, error) {
	return scanItem(s.db.QueryRowContext(ctx, `SELECT `+itemCols+` FROM items WHERE person_id=? AND kind=? AND lower(value)=lower(?)`,
		personID, kind, strings.TrimSpace(value)))
}

// shortAddr abbreviates a wallet address for display: 0x1234…abcd.
func shortAddr(a string) string {
	if len(a) <= 14 {
		return a
	}
	return a[:6] + "…" + a[len(a)-4:]
}
