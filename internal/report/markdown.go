// Package report renders people as Markdown reports.
package report

import (
	"fmt"
	"sort"
	"strings"

	"github.com/seekr-osint/seekr/internal/store"
)

var kindTitles = map[string]string{
	"email": "Email addresses", "phone": "Phone numbers", "username": "Usernames", "ip": "IP addresses",
	"address": "Addresses", "domain": "Domains", "website": "Websites", "occupation": "Occupation",
	"education": "Education", "hobby": "Hobbies", "club": "Clubs", "vehicle": "Vehicles",
	"crypto": "Crypto wallets", "document": "Documents", "location": "Locations", "other": "Other",
}

func esc(s string) string {
	return strings.NewReplacer("|", `\|`, "\n", " ").Replace(s)
}

func period(start, end string) string {
	switch {
	case start != "" && end != "":
		return start + " – " + end
	case start != "":
		return "since " + start
	case end != "":
		return "until " + end
	}
	return ""
}

// Markdown renders a person detail as a Markdown document.
func Markdown(d store.PersonDetail) string {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }

	w("# %s\n\n", d.Name)
	if d.Kind == store.KindSockPuppet {
		w("> Sock puppet identity\n\n")
	}
	if d.Summary != "" {
		w("%s\n\n", d.Summary)
	}

	facts := [][2]string{
		{"Aliases", strings.Join(d.Aliases, ", ")},
		{"Gender", d.Gender}, {"Birthday", d.Birthday}, {"Nationality", d.Nationality},
		{"Ethnicity", d.Ethnicity}, {"Civil status", d.CivilStatus}, {"Religion", d.Religion},
		{"Tags", strings.Join(d.Tags, ", ")},
	}
	hasFacts := false
	for _, f := range facts {
		if f[1] != "" {
			if !hasFacts {
				w("## Profile\n\n| Field | Value |\n| --- | --- |\n")
				hasFacts = true
			}
			w("| %s | %s |\n", f[0], esc(f[1]))
		}
	}
	if hasFacts {
		w("\n")
	}

	byKind := map[string][]store.Item{}
	for _, it := range d.Items {
		byKind[it.Kind] = append(byKind[it.Kind], it)
	}
	for _, k := range store.ItemKinds {
		items := byKind[k]
		if len(items) == 0 {
			continue
		}
		w("## %s\n\n", kindTitles[k])
		for _, it := range items {
			line := "- `" + it.Value + "`"
			var extra []string
			if it.Label != "" {
				extra = append(extra, it.Label)
			}
			if p := period(it.StartDate, it.EndDate); p != "" {
				extra = append(extra, p)
			}
			if it.Source != "" {
				extra = append(extra, "source: "+it.Source)
			}
			if it.Status == store.ItemSuggested {
				extra = append(extra, "unreviewed suggestion")
			}
			if len(extra) > 0 {
				line += " (" + strings.Join(extra, "; ") + ")"
			}
			w("%s\n", line)
		}
		w("\n")
	}

	var accounts []store.Account
	for _, a := range d.Accounts {
		if a.Status != store.AccountRejected {
			accounts = append(accounts, a)
		}
	}
	if len(accounts) > 0 {
		w("## Accounts\n\n| Service | Username | Status | URL |\n| --- | --- | --- | --- |\n")
		for _, a := range accounts {
			w("| %s | %s | %s | %s |\n", esc(a.Service), esc(a.Username), a.Status, esc(a.URL))
		}
		w("\n")
		for _, a := range accounts {
			if a.Bio == "" && len(a.Data) == 0 {
				continue
			}
			w("### %s: %s\n\n", a.Service, a.Username)
			if a.DisplayName != "" {
				w("- Name: %s\n", a.DisplayName)
			}
			if a.Bio != "" {
				w("- Bio: %s\n", esc(a.Bio))
			}
			keys := make([]string, 0, len(a.Data))
			for k := range a.Data {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				w("- %s: %v\n", k, a.Data[k])
			}
			w("\n")
		}
	}

	if len(d.Relations) > 0 {
		w("## Relations\n\n")
		for _, r := range d.Relations {
			if r.Outgoing {
				w("- %s: **%s**", r.Type, r.OtherName)
			} else {
				w("- **%s** lists this person as %s", r.OtherName, r.Type)
			}
			if r.Note != "" {
				w(" (%s)", r.Note)
			}
			w("\n")
		}
		w("\n")
	}
	if len(d.Memberships) > 0 {
		w("## Organizations\n\n")
		for _, m := range d.Memberships {
			w("- **%s**", m.OrgName)
			if m.Role != "" {
				w(", %s", m.Role)
			}
			if p := period(m.StartDate, m.EndDate); p != "" {
				w(" (%s)", p)
			}
			w("\n")
		}
		w("\n")
	}
	if strings.TrimSpace(d.Notes) != "" {
		w("## Notes\n\n%s\n", strings.TrimSpace(d.Notes))
	}
	return b.String()
}
