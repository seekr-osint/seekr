// Package filetext works out what an uploaded file is and extracts the text
// in it, so an investigator or an AI client can read a CV, a PDF report, a
// spreadsheet or a zip of documents without opening each one.
//
// Everything here runs on the bytes in memory. Archives are read with limits
// on entry count and size, so a small zip cannot expand into a huge one.
package filetext

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// Kinds of files.
const (
	KindText    = "text"
	KindPDF     = "pdf"
	KindOffice  = "office"
	KindArchive = "archive"
	KindImage   = "image"
	KindBinary  = "binary"
)

const (
	// MaxText is the most text kept for one file.
	MaxText = 2 << 20
	// MaxEntries is the most entries listed from an archive.
	MaxEntries = 2000
	// MaxEntryBytes is the largest uncompressed entry that is read.
	MaxEntryBytes = 50 << 20
	// maxRatio refuses entries that expand far more than any real document.
	maxRatio = 300
)

// Info describes one file.
type Info struct {
	Kind      string `json:"kind"`
	Mime      string `json:"mime"`
	Text      string `json:"-"`
	Truncated bool   `json:"truncated,omitempty"`
}

// Entry is one file inside an archive.
type Entry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Kind string `json:"kind"`
	Mime string `json:"mime"`
}

var officeExt = map[string]bool{".docx": true, ".pptx": true, ".xlsx": true, ".odt": true, ".ods": true, ".odp": true}

var textExt = map[string]bool{
	".txt": true, ".md": true, ".markdown": true, ".csv": true, ".tsv": true, ".json": true,
	".xml": true, ".html": true, ".htm": true, ".log": true, ".eml": true, ".vcf": true,
	".ini": true, ".yml": true, ".yaml": true, ".rtf": true, ".srt": true, ".vtt": true,
}

// Analyze classifies a file by its name and content and extracts its text.
// Archives return no text: list their entries with Entries and read one with EntryText.
func Analyze(name string, data []byte) Info {
	ext := strings.ToLower(filepath.Ext(name))
	mt := mime.TypeByExtension(ext)
	if mt == "" {
		mt = http.DetectContentType(data[:min(len(data), 512)])
	}
	switch {
	case isPDF(data):
		txt, err := pdfText(data)
		info := Info{Kind: KindPDF, Mime: "application/pdf"}
		if err == nil {
			info.Text, info.Truncated = capText(txt)
		}
		return info
	case isZip(data):
		if officeExt[ext] || looksOffice(data) {
			info := Info{Kind: KindOffice, Mime: officeMime(ext, mt)}
			if txt, err := officeText(data); err == nil {
				info.Text, info.Truncated = capText(txt)
			}
			return info
		}
		return Info{Kind: KindArchive, Mime: "application/zip"}
	case officeExt[ext]:
		return Info{Kind: KindBinary, Mime: mt}
	case looksText(data) || textExt[ext]:
		if !utf8.Valid(data) {
			return Info{Kind: KindBinary, Mime: mt}
		}
		if mt == "" || mt == "application/octet-stream" {
			mt = "text/plain; charset=utf-8"
		}
		info := Info{Kind: KindText, Mime: mt}
		info.Text, info.Truncated = capText(string(data))
		return info
	case strings.HasPrefix(mt, "image/"):
		return Info{Kind: KindImage, Mime: mt}
	}
	return Info{Kind: KindBinary, Mime: mt}
}

// Entries lists the files of a zip archive, in archive order.
func Entries(data []byte) ([]Entry, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a zip archive: %w", err)
	}
	var out []Entry
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if len(out) == MaxEntries {
			break
		}
		out = append(out, Entry{Name: f.Name, Size: int64(f.UncompressedSize64), Kind: kindOfName(f.Name)})
	}
	return out, nil
}

// EntryText reads one file from a zip archive and analyzes it. Nested
// archives are not opened.
func EntryText(data []byte, name string) (Info, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Info{}, fmt.Errorf("not a zip archive: %w", err)
	}
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		if f.UncompressedSize64 > MaxEntryBytes {
			return Info{}, fmt.Errorf("%s is too large to read (over %d MB)", name, MaxEntryBytes>>20)
		}
		if f.CompressedSize64 > 0 && f.UncompressedSize64 > 1<<20 && f.UncompressedSize64/f.CompressedSize64 > maxRatio {
			return Info{}, fmt.Errorf("%s expands too much to read safely", name)
		}
		rc, err := f.Open()
		if err != nil {
			return Info{}, err
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, MaxEntryBytes+1))
		if err != nil {
			return Info{}, err
		}
		if len(b) > MaxEntryBytes {
			return Info{}, fmt.Errorf("%s is too large to read", name)
		}
		info := Analyze(name, b)
		if info.Kind == KindArchive {
			info.Kind, info.Mime = KindBinary, "application/zip"
		}
		return info, nil
	}
	return Info{}, errors.New("no such file in the archive")
}

// Slice returns a part of the text, counted in characters, and whether more
// text follows.
func Slice(text string, offset, max int) (string, bool) {
	r := []rune(text)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(r) {
		return "", false
	}
	if max <= 0 {
		max = 20000
	}
	end := offset + max
	if end >= len(r) {
		return string(r[offset:]), false
	}
	return string(r[offset:end]), true
}

// kindOfName classifies an archive entry by its name alone, without reading it.
func kindOfName(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	mt := mime.TypeByExtension(ext)
	switch {
	case ext == ".pdf":
		return KindPDF
	case officeExt[ext]:
		return KindOffice
	case ext == ".zip":
		return KindArchive
	case textExt[ext] || strings.HasPrefix(mt, "text/"):
		return KindText
	case strings.HasPrefix(mt, "image/"):
		return KindImage
	}
	return KindBinary
}

func capText(s string) (string, bool) {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) <= MaxText {
		return s, false
	}
	cut := MaxText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

func isPDF(data []byte) bool { return bytes.HasPrefix(data, []byte("%PDF-")) }

func isZip(data []byte) bool { return bytes.HasPrefix(data, []byte("PK\x03\x04")) }

// looksText reports whether the first bytes look like text: no NUL bytes and
// few control characters.
func looksText(data []byte) bool {
	head := data[:min(len(data), 8192)]
	if len(head) == 0 {
		return true
	}
	ctrl := 0
	for _, b := range head {
		if b == 0 {
			return false
		}
		if b < 0x20 && b != '\n' && b != '\r' && b != '\t' && b != '\f' && b != 0x1b {
			ctrl++
		}
	}
	return ctrl*100 < len(head)
}

func looksOffice(data []byte) bool {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	for _, f := range zr.File {
		switch f.Name {
		case "word/document.xml", "xl/workbook.xml", "ppt/presentation.xml", "content.xml", "mimetype":
			return true
		}
	}
	return false
}

func officeMime(ext, fallback string) string {
	switch ext {
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".odt":
		return "application/vnd.oasis.opendocument.text"
	case ".ods":
		return "application/vnd.oasis.opendocument.spreadsheet"
	case ".odp":
		return "application/vnd.oasis.opendocument.presentation"
	}
	return fallback
}

// pdfText extracts the text of a PDF. The library can panic on damaged files,
// so a panic is reported as an error.
func pdfText(data []byte) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pdf: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	plain, err := r.GetPlainText()
	if err != nil {
		return "", err
	}
	b, err := io.ReadAll(io.LimitReader(plain, MaxText*2))
	return string(b), err
}

// officeText returns the text of an Office or OpenDocument file, slides and
// sheets in order.
func officeText(data []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	var parts []string
	wanted := func(name string) bool {
		switch {
		case name == "word/document.xml", name == "content.xml", name == "xl/sharedStrings.xml":
			return true
		case strings.HasPrefix(name, "ppt/slides/slide") && strings.HasSuffix(name, ".xml"):
			return true
		case strings.HasPrefix(name, "xl/worksheets/sheet") && strings.HasSuffix(name, ".xml"):
			return true
		}
		return false
	}
	var names []string
	for _, f := range zr.File {
		if wanted(f.Name) {
			names = append(names, f.Name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return naturalLess(names[i], names[j]) })
	for _, f := range zr.File {
		if !contains(names, f.Name) {
			continue
		}
		if f.UncompressedSize64 > MaxEntryBytes {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		b, err := io.ReadAll(io.LimitReader(rc, MaxEntryBytes))
		rc.Close()
		if err != nil {
			return "", err
		}
		if t := xmlText(b); strings.TrimSpace(t) != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// xmlText collects the character data of an XML document, starting a new line
// at paragraph, row and line-break elements.
func xmlText(b []byte) string {
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	var sb strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.CharData:
			sb.Write(t)
		case xml.EndElement:
			switch t.Name.Local {
			case "p", "h", "br", "row", "si", "tr", "table-row", "list-item":
				sb.WriteByte('\n')
			}
		}
	}
	lines := strings.Split(sb.String(), "\n")
	out := lines[:0]
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return strings.Join(out, "\n")
}

var digits = regexp.MustCompile(`\d+`)

// naturalLess orders slide10.xml after slide9.xml.
func naturalLess(a, b string) bool {
	da, db := digits.FindAllString(a, -1), digits.FindAllString(b, -1)
	if len(da) > 0 && len(db) > 0 && path.Dir(a) == path.Dir(b) {
		na, _ := strconv.Atoi(da[len(da)-1])
		nb, _ := strconv.Atoi(db[len(db)-1])
		if na != nb {
			return na < nb
		}
	}
	return a < b
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
