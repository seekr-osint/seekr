package store

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Names alone are weak evidence: many people share one. A similar name is
// suggested as a possible link only together with another matching fact (the
// same birthday or nationality), and only for names of a few letters.

// normalizeName lower-cases a name, removes accents and punctuation, and
// collapses spaces: "Doe,  Jané" → "doe jane".
func normalizeName(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// nameMatch says how two names agree: "exact" (the same after normalizing),
// "reordered" (the same words in another order, as in "Doe Jane" and "Jane
// Doe"), "close" (one letter off, for names of at least six letters), or ""
// (no match).
func nameMatch(a, b string) string {
	na, nb := normalizeName(a), normalizeName(b)
	if na == "" || nb == "" {
		return ""
	}
	if na == nb {
		return "exact"
	}
	if sortedWords(na) == sortedWords(nb) {
		return "reordered"
	}
	if len([]rune(na)) >= 6 && len([]rune(nb)) >= 6 && levenshtein(na, nb) <= 1 {
		return "close"
	}
	return ""
}

func sortedWords(s string) string {
	w := strings.Fields(s)
	sort.Strings(w)
	return strings.Join(w, " ")
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// similarPeople returns, for one person, the others with a similar name and a
// matching birthday or nationality, with the reasons.
func (s *Store) similarPeople(ctx context.Context, personID string) (map[string][]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, birthday, nationality FROM people`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type prof struct{ id, name, birthday, nationality string }
	var me *prof
	var others []prof
	for rows.Next() {
		var p prof
		if err := rows.Scan(&p.id, &p.name, &p.birthday, &p.nationality); err != nil {
			return nil, err
		}
		if p.id == personID {
			me = &p
		} else {
			others = append(others, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	if me == nil {
		return out, nil
	}
	for _, o := range others {
		kind := nameMatch(me.name, o.name)
		if kind == "" {
			continue
		}
		var why []string
		if me.birthday != "" && me.birthday == o.birthday {
			why = append(why, "same birthday")
		}
		if me.nationality != "" && strings.EqualFold(me.nationality, o.nationality) {
			why = append(why, "same nationality")
		}
		if len(why) == 0 {
			continue
		}
		reason := "similar name (" + kind + " match): " + strings.Join(why, ", ")
		out[o.id] = []string{reason}
	}
	return out, nil
}
