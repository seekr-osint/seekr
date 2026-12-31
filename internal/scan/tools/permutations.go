package tools

import (
	"sort"
	"strconv"
	"strings"
)

// PermutationInput describes a person to generate username candidates for.
type PermutationInput struct {
	First    string
	Last     string
	Middle   string
	Nickname string
	Year     string // birth year, e.g. 1990
	Domain   string // optional email domain
}

// Permutations returns likely usernames and, when a domain is set, email
// addresses for a name.
func Permutations(in PermutationInput) (usernames, emails []string) {
	clean := func(s string) string {
		s = strings.ToLower(asciiFold(strings.TrimSpace(s)))
		return strings.Map(func(r rune) rune {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				return r
			}
			return -1
		}, s)
	}
	f, l, m, n := clean(in.First), clean(in.Last), clean(in.Middle), clean(in.Nickname)
	set := map[string]bool{}
	add := func(parts ...string) {
		for _, sep := range []string{"", ".", "_", "-"} {
			var ps []string
			for _, p := range parts {
				if p != "" {
					ps = append(ps, p)
				}
			}
			if len(ps) == 0 {
				return
			}
			v := strings.Join(ps, sep)
			if len(v) >= 3 && len(v) <= 30 {
				set[v] = true
			}
			if len(ps) == 1 {
				return
			}
		}
	}
	initial := func(s string) string {
		if s == "" {
			return ""
		}
		return s[:1]
	}
	if f != "" && l != "" {
		add(f, l)
		add(l, f)
		add(initial(f), l)
		add(f, initial(l))
		add(l, initial(f))
		add(initial(f), initial(l), l)
		if m != "" {
			add(f, m, l)
			add(f, initial(m), l)
			add(initial(f), initial(m), l)
		}
		set[f+l[:min(len(l), 3)]] = true
	}
	add(f)
	add(l)
	add(n)
	if n != "" && l != "" {
		add(n, l)
	}
	base := make([]string, 0, len(set))
	for k := range set {
		base = append(base, k)
	}
	if y := strings.TrimSpace(in.Year); len(y) == 4 {
		if _, err := strconv.Atoi(y); err == nil {
			for _, b := range base {
				if len(b) <= 24 && strings.ContainsAny(b, "abcdefghijklmnopqrstuvwxyz") {
					set[b+y] = true
					set[b+y[2:]] = true
				}
			}
		}
	}
	for k := range set {
		usernames = append(usernames, k)
	}
	sort.Slice(usernames, func(i, j int) bool {
		if len(usernames[i]) != len(usernames[j]) {
			return len(usernames[i]) < len(usernames[j])
		}
		return usernames[i] < usernames[j]
	})
	if d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Domain), "@")); d != "" && strings.Contains(d, ".") {
		for _, u := range usernames {
			if !strings.Contains(u, "-") {
				emails = append(emails, u+"@"+d)
			}
		}
	}
	return usernames, emails
}
