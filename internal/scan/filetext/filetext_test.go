package filetext

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// makeZip builds an in-memory zip archive from name → content pairs, in order.
func makeZip(t *testing.T, files ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(f[1]))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// makePDF writes a minimal one-page PDF whose text is text.
func makePDF(text string) []byte {
	stream := fmt.Sprintf("BT /F1 18 Tf 72 720 Td (%s) Tj ET", text)
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

func TestPlainTextFile(t *testing.T) {
	info := Analyze("notes.txt", []byte("Jane Doe\nborn 1990\n"))
	if info.Kind != KindText || !strings.Contains(info.Text, "born 1990") {
		t.Fatalf("got %+v", info)
	}
}

func TestBinaryIsNotText(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	info := Analyze("photo.png", png)
	if info.Kind != KindImage || info.Text != "" {
		t.Fatalf("got %+v", info)
	}
	info = Analyze("blob.bin", []byte{0, 1, 2, 3, 0})
	if info.Kind != KindBinary {
		t.Fatalf("got %+v", info)
	}
}

func TestPDFText(t *testing.T) {
	info := Analyze("cv.pdf", makePDF("Curriculum Vitae Jane Doe"))
	if info.Kind != KindPDF {
		t.Fatalf("kind %q", info.Kind)
	}
	if !strings.Contains(info.Text, "Curriculum Vitae") {
		t.Fatalf("pdf text missing: %q", info.Text)
	}
}

func TestDocxText(t *testing.T) {
	doc := `<?xml version="1.0"?><w:document xmlns:w="x"><w:body>
		<w:p><w:r><w:t>Work experience</w:t></w:r></w:p>
		<w:p><w:r><w:t>Analyst at Example Corp</w:t></w:r></w:p></w:body></w:document>`
	data := makeZip(t, [2]string{"word/document.xml", doc})
	info := Analyze("cv.docx", data)
	if info.Kind != KindOffice {
		t.Fatalf("kind %q", info.Kind)
	}
	if !strings.Contains(info.Text, "Work experience\nAnalyst at Example Corp") {
		t.Fatalf("docx text: %q", info.Text)
	}
}

func TestArchiveEntries(t *testing.T) {
	doc := `<w:document xmlns:w="x"><w:p><w:t>Certificate of birth</w:t></w:p></w:document>`
	// A real docx for the second entry.
	var inner bytes.Buffer
	zw := zip.NewWriter(&inner)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(doc))
	zw.Close()
	data := makeZip(t, [2]string{"list.txt", "alpha\nbeta"}, [2]string{"docs/cert.docx", inner.String()})

	info := Analyze("bundle.zip", data)
	if info.Kind != KindArchive {
		t.Fatalf("kind %q", info.Kind)
	}
	entries, err := Entries(data)
	if err != nil || len(entries) != 2 {
		t.Fatalf("entries %v %v", entries, err)
	}
	if entries[1].Kind != KindOffice {
		t.Fatalf("docx entry kind %q", entries[1].Kind)
	}
	txt, err := EntryText(data, "list.txt")
	if err != nil || !strings.Contains(txt.Text, "beta") {
		t.Fatalf("entry text %+v %v", txt, err)
	}
	office, err := EntryText(data, "docs/cert.docx")
	if err != nil || !strings.Contains(office.Text, "Certificate of birth") {
		t.Fatalf("docx entry %+v %v", office, err)
	}
	if _, err := EntryText(data, "missing.txt"); err == nil {
		t.Fatal("expected an error for a missing entry")
	}
}

func TestSlice(t *testing.T) {
	got, more := Slice("abcdef", 0, 4)
	if got != "abcd" || !more {
		t.Fatalf("first part %q %v", got, more)
	}
	got, more = Slice("abcdef", 4, 4)
	if got != "ef" || more {
		t.Fatalf("last part %q %v", got, more)
	}
	if got, more := Slice("abc", 9, 4); got != "" || more {
		t.Fatalf("past end %q %v", got, more)
	}
}
