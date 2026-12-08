package report

import (
	"bytes"
	"encoding/base64"
	"html/template"
	"sort"
	"strings"

	"github.com/seekr-osint/seekr/internal/store"
)

// PersonSection is one person in an HTML report.
type PersonSection struct {
	store.PersonDetail
	// Avatar is the profile picture as a data: URI (may be empty).
	Avatar template.URL
}

// HTMLData is the input of HTML.
type HTMLData struct {
	Title       string
	Case        *store.Case
	People      []PersonSection
	Timeline    []store.TimelineEntry
	Evidence    []store.Evidence
	GeneratedAt string
	GeneratedBy string
	Version     string
}

// DataURI encodes an image for embedding.
func DataURI(mime string, b []byte) template.URL {
	if len(b) == 0 {
		return ""
	}
	return template.URL("data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b))
}

var funcs = template.FuncMap{
	"kindTitle": func(k string) string {
		if t := kindTitles[k]; t != "" {
			return t
		}
		return k
	},
	"period": period,
	"byKind": func(items []store.Item) []kindGroup {
		m := map[string][]store.Item{}
		for _, it := range items {
			m[it.Kind] = append(m[it.Kind], it)
		}
		var out []kindGroup
		for _, k := range store.ItemKinds {
			if len(m[k]) > 0 {
				out = append(out, kindGroup{k, m[k]})
			}
		}
		return out
	},
	"activeAccounts": func(as []store.Account) []store.Account {
		var out []store.Account
		for _, a := range as {
			if a.Status != store.AccountRejected {
				out = append(out, a)
			}
		}
		return out
	},
	"keys": func(m store.JSONMap) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	},
	"join":  strings.Join,
	"short": func(s string) string { return s[:min(len(s), 16)] },
	"date":  func(s string) string { return strings.Replace(strings.TrimSuffix(s, "Z"), "T", " ", 1) },
}

type kindGroup struct {
	Kind  string
	Items []store.Item
}

var htmlTmpl = template.Must(template.New("report").Funcs(funcs).Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}</title>
<style>
:root{--fg:#1b1f24;--muted:#5d6670;--line:#d9dde2;--accent:#2457c5;--warn:#9a5b00}
*{box-sizing:border-box}
body{font:14px/1.5 -apple-system,"Segoe UI",Roboto,Helvetica,Arial,sans-serif;color:var(--fg);margin:0;padding:40px;max-width:1000px;margin:auto}
h1{font-size:26px;margin:0 0 4px}h2{font-size:19px;margin:32px 0 8px;padding-bottom:4px;border-bottom:2px solid var(--fg)}
h3{font-size:15px;margin:20px 0 6px}
.meta{color:var(--muted);font-size:12px}
table{border-collapse:collapse;width:100%;margin:6px 0 12px}th,td{text-align:left;padding:5px 8px;border-bottom:1px solid var(--line);vertical-align:top}
th{font-size:12px;color:var(--muted);font-weight:600}
code,.mono{font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;font-size:12.5px;word-break:break-all}
.person{page-break-before:always}.person:first-of-type{page-break-before:auto}
.head{display:flex;gap:16px;align-items:center}.head img{width:84px;height:84px;object-fit:cover;border-radius:6px;border:1px solid var(--line)}
.tag{display:inline-block;border:1px solid var(--line);border-radius:3px;padding:0 5px;font-size:11px;color:var(--muted)}
.sug{color:var(--warn);border-color:var(--warn)}
.box{border:1px solid var(--line);border-radius:6px;padding:10px 14px;margin:10px 0}
.notes{white-space:pre-wrap}
footer{margin-top:40px;color:var(--muted);font-size:11px;border-top:1px solid var(--line);padding-top:8px}
@media print{body{padding:0}a{color:inherit;text-decoration:none}}
</style></head><body>
<header>
<h1>{{.Title}}</h1>
<div class="meta">Generated {{date .GeneratedAt}} UTC{{if .GeneratedBy}} by {{.GeneratedBy}}{{end}} · seekr {{.Version}}</div>
</header>
{{with .Case}}
<div class="box">
<table>
<tr><th style="width:160px">Status</th><td>{{.Status}}</td></tr>
{{if .Description}}<tr><th>Description</th><td class="notes">{{.Description}}</td></tr>{{end}}
{{if .Purpose}}<tr><th>Purpose</th><td class="notes">{{.Purpose}}</td></tr>{{end}}
{{if .LegalBasis}}<tr><th>Legal basis</th><td class="notes">{{.LegalBasis}}</td></tr>{{end}}
{{if .RetentionUntil}}<tr><th>Retain until</th><td>{{.RetentionUntil}}</td></tr>{{end}}
<tr><th>Opened</th><td>{{date .CreatedAt}}</td></tr>
</table>
</div>
{{end}}
{{range .People}}
<section class="person">
<h2 class="head">{{if .Avatar}}<img src="{{.Avatar}}" alt="">{{end}}<span>{{.Name}}{{if eq .Kind "sockpuppet"}} <span class="tag">sock puppet</span>{{end}}</span></h2>
{{if .Summary}}<p>{{.Summary}}</p>{{end}}
<table>
{{if .Aliases}}<tr><th style="width:160px">Aliases</th><td>{{join .Aliases ", "}}</td></tr>{{end}}
{{if .Gender}}<tr><th>Gender</th><td>{{.Gender}}</td></tr>{{end}}
{{if .Birthday}}<tr><th>Birthday</th><td>{{.Birthday}}</td></tr>{{end}}
{{if .Nationality}}<tr><th>Nationality</th><td>{{.Nationality}}</td></tr>{{end}}
{{if .CivilStatus}}<tr><th>Civil status</th><td>{{.CivilStatus}}</td></tr>{{end}}
{{if .Religion}}<tr><th>Religion</th><td>{{.Religion}}</td></tr>{{end}}
{{if .Tags}}<tr><th>Tags</th><td>{{join .Tags ", "}}</td></tr>{{end}}
</table>
{{range byKind .Items}}
<h3>{{kindTitle .Kind}}</h3>
<table><tr><th>Value</th><th>Label</th><th>Period</th><th>Source</th><th>Confidence</th></tr>
{{range .Items}}<tr><td class="mono">{{.Value}}{{if eq .Status "suggested"}} <span class="tag sug">unreviewed</span>{{end}}</td><td>{{.Label}}</td><td>{{period .StartDate .EndDate}}</td><td>{{.Source}}</td><td>{{if .Confidence}}{{.Confidence}}%{{end}}</td></tr>{{end}}
</table>
{{end}}
{{with activeAccounts .Accounts}}
<h3>Accounts</h3>
<table><tr><th>Service</th><th>Username</th><th>Status</th><th>Profile</th></tr>
{{range .}}<tr><td>{{.Service}}</td><td class="mono">{{.Username}}</td><td>{{.Status}}</td><td class="mono">{{if .URL}}<a href="{{.URL}}">{{.URL}}</a>{{end}}{{if .Bio}}<div class="meta">{{.Bio}}</div>{{end}}</td></tr>{{end}}
</table>
{{end}}
{{with .Relations}}
<h3>Relations</h3>
<ul>{{range .}}<li>{{if .Outgoing}}{{.Type}}: <b>{{.OtherName}}</b>{{else}}<b>{{.OtherName}}</b> lists this person as {{.Type}}{{end}}{{if .Note}} ({{.Note}}){{end}}</li>{{end}}</ul>
{{end}}
{{with .Memberships}}
<h3>Organizations</h3>
<ul>{{range .}}<li><b>{{.OrgName}}</b>{{if .Role}}, {{.Role}}{{end}}{{with period .StartDate .EndDate}} ({{.}}){{end}}</li>{{end}}</ul>
{{end}}
{{if .Notes}}<h3>Notes</h3><div class="notes">{{.Notes}}</div>{{end}}
</section>
{{end}}
{{with .Timeline}}
<h2>Timeline</h2>
<table><tr><th style="width:110px">Date</th><th>Event</th><th>Person</th></tr>
{{range .}}<tr><td class="mono">{{.Date}}</td><td><b>{{.Title}}</b>{{if .Detail}}<div class="meta">{{.Detail}}</div>{{end}}</td><td>{{.PersonName}}</td></tr>{{end}}
</table>
{{end}}
{{with .Evidence}}
<h2>Evidence</h2>
<p class="meta">Captured pages are stored in seekr with the SHA-256 hashes below, which can be used to verify an exported copy.</p>
<table><tr><th>Captured</th><th>Page</th><th>SHA-256</th></tr>
{{range .}}<tr><td class="mono">{{date .CapturedAt}}<div class="meta">{{.CapturedBy}}</div></td><td>{{if .Title}}<b>{{.Title}}</b><br>{{end}}<span class="mono">{{.URL}}</span>{{if ne .FinalURL .URL}}<div class="meta">→ {{.FinalURL}}</div>{{end}}<div class="meta">HTTP {{.StatusCode}}{{if .PersonName}} · {{.PersonName}}{{end}}</div>{{if .Note}}<div class="notes">{{.Note}}</div>{{end}}</td>
<td class="mono">HTML {{.HTMLSHA256}}{{if .HasScreenshot}}<br>PNG {{.ScreenshotSHA256}}{{end}}</td></tr>{{end}}
</table>
{{end}}
<footer>This report was generated from the seekr database. Items marked "unreviewed" were found automatically and have not been verified.</footer>
</body></html>`))

// HTML renders a report.
func HTML(d HTMLData) ([]byte, error) {
	var b bytes.Buffer
	err := htmlTmpl.Execute(&b, d)
	return b.Bytes(), err
}
