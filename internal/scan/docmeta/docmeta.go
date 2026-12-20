// Package docmeta reads metadata from documents without external tools:
// PDF (info dictionary and XMP, also in compressed object streams), Office
// Open XML (docx, xlsx, pptx) and OpenDocument files. Authors, the
// software and dates in these fields often identify the person or
// organization behind a document.
package docmeta

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"encoding/hex"
	"encoding/xml"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Meta is the metadata of a document.
type Meta struct {
	Format string  `json:"format"`
	Fields []Field `json:"fields"`
	// People are names found in author, creator and editor fields.
	People []string `json:"people"`
	// Software are producing applications.
	Software []string `json:"software"`
}

// Field is one metadata value.
type Field struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Value string `json:"value"`
}

// Analyze detects the format and reads its metadata. Unknown formats
// return Format "" and no fields.
func Analyze(data []byte) Meta {
	switch {
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return pdf(data)
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return zipDoc(data)
	}
	return Meta{Fields: []Field{}, People: []string{}, Software: []string{}}
}

type builder struct {
	m    Meta
	seen map[string]bool
	ppl  map[string]bool
	sw   map[string]bool
}

func newBuilder(format string) *builder {
	return &builder{m: Meta{Format: format, Fields: []Field{}, People: []string{}, Software: []string{}},
		seen: map[string]bool{}, ppl: map[string]bool{}, sw: map[string]bool{}}
}

func (b *builder) add(key, label, value string) {
	value = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, value))
	if value == "" || len(value) > 2000 || b.seen[key+"\x00"+value] {
		return
	}
	b.seen[key+"\x00"+value] = true
	b.m.Fields = append(b.m.Fields, Field{Key: key, Label: label, Value: value})
}

func (b *builder) person(v string) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 200 || b.ppl[strings.ToLower(v)] {
		return
	}
	b.ppl[strings.ToLower(v)] = true
	b.m.People = append(b.m.People, v)
}

func (b *builder) software(v string) {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 200 || b.sw[strings.ToLower(v)] {
		return
	}
	b.sw[strings.ToLower(v)] = true
	b.m.Software = append(b.m.Software, v)
}

// --- PDF ----------------------------------------------------------------------------

var (
	pdfInfoRe = regexp.MustCompile(`/(Title|Author|Subject|Keywords|Creator|Producer|CreationDate|ModDate|Company|SourceModified)\s*(\((?:\\.|[^\\)])*\)|<[0-9A-Fa-f\s]*>)`)
	streamRe  = regexp.MustCompile(`(?s)stream\r?\n`)
	xmpTagRe  = regexp.MustCompile(`(?s)<(dc:creator|dc:title|xmp:CreatorTool|pdf:Producer|xmp:CreateDate|xmp:ModifyDate|xmpMM:DocumentID|xmpMM:InstanceID|pdf:Keywords|photoshop:AuthorsPosition|xmp:MetadataDate)\b[^>]*>(.*?)</(?:dc:creator|dc:title|xmp:CreatorTool|pdf:Producer|xmp:CreateDate|xmp:ModifyDate|xmpMM:DocumentID|xmpMM:InstanceID|pdf:Keywords|photoshop:AuthorsPosition|xmp:MetadataDate)>`)
	xmpAttrRe = regexp.MustCompile(`\b(xmp:CreatorTool|pdf:Producer|xmp:CreateDate|xmp:ModifyDate|xmpMM:DocumentID)="([^"]*)"`)
	liRe      = regexp.MustCompile(`(?s)<rdf:li[^>]*>(.*?)</rdf:li>`)
)

var pdfLabels = map[string]string{
	"Title": "Title", "Author": "Author", "Subject": "Subject", "Keywords": "Keywords", "Creator": "Created with",
	"Producer": "PDF producer", "CreationDate": "Created", "ModDate": "Modified", "Company": "Company", "SourceModified": "Source modified",
	"dc:creator": "Author (XMP)", "dc:title": "Title (XMP)", "xmp:CreatorTool": "Created with (XMP)", "pdf:Producer": "PDF producer (XMP)",
	"xmp:CreateDate": "Created (XMP)", "xmp:ModifyDate": "Modified (XMP)", "xmpMM:DocumentID": "Document ID", "xmpMM:InstanceID": "Instance ID",
	"pdf:Keywords": "Keywords (XMP)", "photoshop:AuthorsPosition": "Author position", "xmp:MetadataDate": "Metadata date",
}

func pdf(data []byte) Meta {
	b := newBuilder("pdf")
	if i := bytes.IndexByte(data[:min(len(data), 20)], '\n'); i > 5 {
		b.add("Version", "PDF version", strings.TrimSpace(string(data[5:i])))
	}
	chunks := [][]byte{data}
	// Metadata is often inside compressed object streams (PDF 1.5+).
	budget := 64 << 20
	for _, loc := range streamRe.FindAllIndex(data, 2000) {
		start := loc[1]
		end := bytes.Index(data[start:], []byte("endstream"))
		if end < 0 || budget <= 0 {
			continue
		}
		zr, err := zlib.NewReader(bytes.NewReader(data[start : start+end]))
		if err != nil {
			continue
		}
		dec, _ := io.ReadAll(io.LimitReader(zr, int64(min(budget, 8<<20))))
		zr.Close()
		budget -= len(dec)
		if bytes.Contains(dec, []byte("/Author")) || bytes.Contains(dec, []byte("/Producer")) || bytes.Contains(dec, []byte("/Creator")) || bytes.Contains(dec, []byte("x:xmpmeta")) {
			chunks = append(chunks, dec)
		}
	}
	for _, c := range chunks {
		for _, m := range pdfInfoRe.FindAllSubmatch(c, -1) {
			key, v := string(m[1]), pdfString(m[2])
			if key == "CreationDate" || key == "ModDate" || key == "SourceModified" {
				v = pdfDate(v)
			}
			b.add(key, pdfLabels[key], v)
			switch key {
			case "Author":
				for _, p := range splitPeople(v) {
					b.person(p)
				}
			case "Creator", "Producer":
				b.software(v)
			}
		}
		for _, m := range xmpTagRe.FindAllSubmatch(c, -1) {
			key, inner := string(m[1]), string(m[2])
			vals := []string{}
			if lis := liRe.FindAllStringSubmatch(inner, -1); len(lis) > 0 {
				for _, li := range lis {
					vals = append(vals, xmlText(li[1]))
				}
			} else {
				vals = append(vals, xmlText(inner))
			}
			for _, v := range vals {
				b.add(key, pdfLabels[key], v)
				switch key {
				case "dc:creator":
					b.person(v)
				case "xmp:CreatorTool", "pdf:Producer":
					b.software(v)
				}
			}
		}
		for _, m := range xmpAttrRe.FindAllSubmatch(c, -1) {
			key, v := string(m[1]), xmlText(string(m[2]))
			b.add(key, pdfLabels[key], v)
			if key == "xmp:CreatorTool" || key == "pdf:Producer" {
				b.software(v)
			}
		}
	}
	return b.m
}

// pdfString decodes a PDF literal "(…)" or hex "<…>" string, including
// UTF-16BE strings with a byte order mark.
func pdfString(raw []byte) string {
	var out []byte
	if len(raw) > 1 && raw[0] == '<' {
		h := strings.Map(func(r rune) rune {
			if strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return r
			}
			return -1
		}, string(raw[1:len(raw)-1]))
		if len(h)%2 == 1 {
			h += "0"
		}
		out, _ = hex.DecodeString(h)
	} else if len(raw) > 1 {
		s := raw[1 : len(raw)-1]
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c != '\\' || i+1 >= len(s) {
				out = append(out, c)
				continue
			}
			i++
			switch e := s[i]; e {
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'b', 'f':
			case '\r', '\n':
			default:
				if e >= '0' && e <= '7' {
					j := i
					for j < len(s) && j < i+3 && s[j] >= '0' && s[j] <= '7' {
						j++
					}
					n, _ := strconv.ParseUint(string(s[i:j]), 8, 8)
					out = append(out, byte(n))
					i = j - 1
				} else {
					out = append(out, e)
				}
			}
		}
	}
	if len(out) >= 2 && out[0] == 0xFE && out[1] == 0xFF {
		u := make([]uint16, 0, len(out)/2)
		for i := 2; i+1 < len(out); i += 2 {
			u = append(u, uint16(out[i])<<8|uint16(out[i+1]))
		}
		return string(utf16.Decode(u))
	}
	// PDFDocEncoding is close enough to Latin-1 for names.
	r := make([]rune, len(out))
	for i, c := range out {
		r[i] = rune(c)
	}
	return string(r)
}

var pdfDateRe = regexp.MustCompile(`^D?:?(\d{4})(\d{2})?(\d{2})?(\d{2})?(\d{2})?(\d{2})?([Zz+-])?(\d{2})?'?(\d{2})?`)

// pdfDate formats "D:20240131120000+01'00'" as RFC 3339.
func pdfDate(v string) string {
	m := pdfDateRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return v
	}
	def := func(s, d string) string {
		if s == "" {
			return d
		}
		return s
	}
	tz := "Z"
	switch m[7] {
	case "+", "-":
		tz = m[7] + def(m[8], "00") + ":" + def(m[9], "00")
	}
	s := m[1] + "-" + def(m[2], "01") + "-" + def(m[3], "01") + "T" + def(m[4], "00") + ":" + def(m[5], "00") + ":" + def(m[6], "00") + tz
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format(time.RFC3339)
	}
	return v
}

func splitPeople(v string) []string {
	var out []string
	for _, p := range regexp.MustCompile(`\s*(?:;|,\s+and\s+|\s+and\s+|&)\s*`).Split(v, -1) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func xmlText(s string) string {
	s = tagStrip.ReplaceAllString(s, "")
	return strings.TrimSpace(htmlUnescape(s))
}

var tagStrip = regexp.MustCompile(`<[^>]*>`)

func htmlUnescape(s string) string {
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&#39;", "'", "&amp;", "&").Replace(s)
}

// --- Office Open XML and OpenDocument ---------------------------------------------

var ooxmlLabels = map[string]string{
	"title": "Title", "subject": "Subject", "creator": "Author", "keywords": "Keywords", "description": "Description",
	"lastModifiedBy": "Last modified by", "revision": "Revision", "created": "Created", "modified": "Modified",
	"lastPrinted": "Last printed", "category": "Category", "contentStatus": "Status",
	"Application": "Application", "AppVersion": "Application version", "Company": "Company", "Manager": "Manager",
	"Template": "Template", "TotalTime": "Total editing time (minutes)", "Pages": "Pages", "Words": "Words",
	"initial-creator": "Created by", "creation-date": "Created", "date": "Modified", "generator": "Application",
	"editing-cycles": "Editing sessions", "editing-duration": "Editing time", "printed-by": "Printed by", "print-date": "Last printed",
	"language": "Language",
}

func zipDoc(data []byte) Meta {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Meta{Fields: []Field{}, People: []string{}, Software: []string{}}
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[f.Name] = f
	}
	read := func(name string) []byte {
		f := files[name]
		if f == nil || f.UncompressedSize64 > 32<<20 {
			return nil
		}
		rc, err := f.Open()
		if err != nil {
			return nil
		}
		defer rc.Close()
		b, _ := io.ReadAll(io.LimitReader(rc, 32<<20))
		return b
	}
	switch {
	case files["docProps/core.xml"] != nil || files["docProps/app.xml"] != nil:
		format := "ooxml"
		switch {
		case files["word/document.xml"] != nil:
			format = "docx"
		case files["xl/workbook.xml"] != nil:
			format = "xlsx"
		case files["ppt/presentation.xml"] != nil:
			format = "pptx"
		}
		b := newBuilder(format)
		for _, e := range xmlLeaves(read("docProps/core.xml")) {
			b.add(e[0], label(e[0]), e[1])
			switch e[0] {
			case "creator", "lastModifiedBy":
				b.person(e[1])
			}
		}
		for _, e := range xmlLeaves(read("docProps/app.xml")) {
			if _, ok := ooxmlLabels[e[0]]; !ok {
				continue
			}
			b.add(e[0], label(e[0]), e[1])
			if e[0] == "Application" {
				b.software(e[1])
			}
			if e[0] == "Manager" {
				b.person(e[1])
			}
		}
		// Authors of comments and tracked changes.
		var names []string
		for _, n := range []string{"word/comments.xml", "word/document.xml", "word/people.xml"} {
			names = append(names, attrValues(read(n), "author")...)
		}
		for n := range files {
			if strings.HasPrefix(n, "xl/comments") || strings.HasPrefix(n, "ppt/commentAuthors") {
				names = append(names, xmlElementTexts(read(n), "author")...)
				names = append(names, attrValues(read(n), "name")...)
			}
		}
		sort.Strings(names)
		for _, n := range names {
			b.add("comment_author", "Comment / change author", n)
			b.person(n)
		}
		return b.m
	case files["meta.xml"] != nil:
		b := newBuilder("odf")
		if mt := read("mimetype"); len(mt) > 0 {
			b.m.Format = strings.TrimPrefix(string(mt), "application/vnd.oasis.opendocument.")
		}
		for _, e := range xmlLeaves(read("meta.xml")) {
			if _, ok := ooxmlLabels[e[0]]; !ok {
				continue
			}
			b.add(e[0], label(e[0]), e[1])
			switch e[0] {
			case "initial-creator", "creator", "printed-by":
				b.person(e[1])
			case "generator":
				b.software(e[1])
			}
		}
		return b.m
	}
	return Meta{Format: "zip", Fields: []Field{}, People: []string{}, Software: []string{}}
}

func label(k string) string {
	if l, ok := ooxmlLabels[k]; ok {
		return l
	}
	return k
}

// xmlLeaves returns (local name, text) of elements that contain only text.
func xmlLeaves(b []byte) [][2]string {
	if b == nil {
		return nil
	}
	var out [][2]string
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	var stack []string
	var text strings.Builder
	hasChild := false
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			stack = append(stack, t.Name.Local)
			text.Reset()
			hasChild = false
		case xml.CharData:
			text.Write(t)
		case xml.EndElement:
			if len(stack) > 0 {
				if !hasChild && strings.TrimSpace(text.String()) != "" {
					out = append(out, [2]string{t.Name.Local, strings.TrimSpace(text.String())})
				}
				stack = stack[:len(stack)-1]
			}
			text.Reset()
			hasChild = true
		}
	}
	return out
}

// attrValues returns the distinct values of attributes with this local name.
func attrValues(b []byte, local string) []string {
	if b == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok {
			for _, a := range se.Attr {
				if a.Name.Local == local && strings.TrimSpace(a.Value) != "" && !seen[a.Value] {
					seen[a.Value] = true
					out = append(out, strings.TrimSpace(a.Value))
				}
			}
		}
	}
	return out
}

func xmlElementTexts(b []byte, local string) []string {
	var out []string
	for _, e := range xmlLeaves(b) {
		if e[0] == local {
			out = append(out, e[1])
		}
	}
	return out
}
