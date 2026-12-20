package docmeta

import (
	"archive/zip"
	"bytes"
	"compress/zlib"
	"slices"
	"testing"
)

func field(m Meta, key string) string {
	for _, f := range m.Fields {
		if f.Key == key {
			return f.Value
		}
	}
	return ""
}

func TestPDFInfoDictionary(t *testing.T) {
	doc := "%PDF-1.4\n1 0 obj\n<< /Title (Quarterly \\(draft\\)) /Author (Jane Doe; John Roe) /Creator (Microsoft\\256 Word for Microsoft 365) /Producer (macOS Quartz PDFContext) /CreationDate (D:20240131120000+01'00') >>\nendobj\ntrailer\n%%EOF"
	m := Analyze([]byte(doc))
	if m.Format != "pdf" || field(m, "Version") != "1.4" {
		t.Fatalf("format: %+v", m)
	}
	if got := field(m, "Title"); got != "Quarterly (draft)" {
		t.Errorf("title %q", got)
	}
	if got := field(m, "CreationDate"); got != "2024-01-31T12:00:00+01:00" {
		t.Errorf("date %q", got)
	}
	if !slices.Equal(m.People, []string{"Jane Doe", "John Roe"}) {
		t.Errorf("people %v", m.People)
	}
	if !slices.Contains(m.Software, "Microsoft® Word for Microsoft 365") {
		t.Errorf("software %v", m.Software)
	}
}

func TestPDFCompressedAndXMP(t *testing.T) {
	// UTF-16BE hex author inside a Flate-compressed object stream, plus an
	// uncompressed XMP packet.
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write([]byte("<< /Author <FEFF004A00FC007200670065006E> /Producer (Skia/PDF m120) >>"))
	zw.Close()
	var doc bytes.Buffer
	doc.WriteString("%PDF-1.7\n5 0 obj\n<< /Type /ObjStm /Filter /FlateDecode >>\nstream\n")
	doc.Write(z.Bytes())
	doc.WriteString("\nendstream\nendobj\n")
	doc.WriteString(`<x:xmpmeta><rdf:RDF><rdf:Description xmp:CreatorTool="Canva" xmpMM:DocumentID="uuid:1234"><dc:creator><rdf:Seq><rdf:li>Erika Mustermann</rdf:li></rdf:Seq></dc:creator></rdf:Description></rdf:RDF></x:xmpmeta>`)
	m := Analyze(doc.Bytes())
	if !slices.Contains(m.People, "Jürgen") || !slices.Contains(m.People, "Erika Mustermann") {
		t.Errorf("people %v", m.People)
	}
	if !slices.Contains(m.Software, "Skia/PDF m120") || !slices.Contains(m.Software, "Canva") {
		t.Errorf("software %v", m.Software)
	}
	if field(m, "xmpMM:DocumentID") != "uuid:1234" {
		t.Errorf("fields %+v", m.Fields)
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(content))
	}
	zw.Close()
	return buf.Bytes()
}

func TestDOCX(t *testing.T) {
	data := zipOf(t, map[string]string{
		"word/document.xml": `<w:document xmlns:w="w"><w:body><w:ins w:author="Max Editor" w:date="2024-01-01"><w:r/></w:ins></w:body></w:document>`,
		"word/comments.xml": `<w:comments xmlns:w="w"><w:comment w:author="Rita Reviewer" w:id="1"/></w:comments>`,
		"docProps/core.xml": `<cp:coreProperties xmlns:cp="cp" xmlns:dc="dc" xmlns:dcterms="dcterms"><dc:creator>Jane Doe</dc:creator><cp:lastModifiedBy>J. Doe</cp:lastModifiedBy><dcterms:created>2023-05-01T10:00:00Z</dcterms:created><cp:revision>7</cp:revision></cp:coreProperties>`,
		"docProps/app.xml":  `<Properties><Application>Microsoft Office Word</Application><Company>ACME GmbH</Company><Template>Normal.dotm</Template><HeadingPairs><vt:vector/></HeadingPairs></Properties>`,
	})
	m := Analyze(data)
	if m.Format != "docx" {
		t.Fatalf("format %q", m.Format)
	}
	if field(m, "Company") != "ACME GmbH" || field(m, "revision") != "7" || field(m, "created") != "2023-05-01T10:00:00Z" {
		t.Errorf("fields %+v", m.Fields)
	}
	for _, p := range []string{"Jane Doe", "J. Doe", "Max Editor", "Rita Reviewer"} {
		if !slices.Contains(m.People, p) {
			t.Errorf("missing person %q in %v", p, m.People)
		}
	}
	if !slices.Equal(m.Software, []string{"Microsoft Office Word"}) {
		t.Errorf("software %v", m.Software)
	}
}

func TestODT(t *testing.T) {
	data := zipOf(t, map[string]string{
		"mimetype": "application/vnd.oasis.opendocument.text",
		"meta.xml": `<office:document-meta><office:meta><meta:initial-creator>Erika M</meta:initial-creator><dc:creator>Erika M</dc:creator><meta:generator>LibreOffice/7.6</meta:generator><meta:editing-cycles>3</meta:editing-cycles></office:meta></office:document-meta>`,
	})
	m := Analyze(data)
	if m.Format != "text" || !slices.Equal(m.People, []string{"Erika M"}) || !slices.Equal(m.Software, []string{"LibreOffice/7.6"}) || field(m, "editing-cycles") != "3" {
		t.Errorf("%+v", m)
	}
}

func TestUnknown(t *testing.T) {
	if m := Analyze([]byte("hello")); m.Format != "" || m.Fields == nil {
		t.Errorf("%+v", m)
	}
}
