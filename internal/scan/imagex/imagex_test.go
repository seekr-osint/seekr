package imagex

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

// exifJPEG builds a JPEG with an Exif segment holding Make and a GPS position.
func exifJPEG(t *testing.T) []byte {
	t.Helper()
	var tiff bytes.Buffer
	le := binary.LittleEndian
	w16 := func(v uint16) { binary.Write(&tiff, le, v) }
	w32 := func(v uint32) { binary.Write(&tiff, le, v) }
	tiff.WriteString("II")
	w16(42)
	w32(8)
	// IFD0 at 8: 2 entries (Make, GPS pointer)
	w16(2)
	w16(0x010f)
	w16(2)
	w32(5)
	w32(38) // "Acme\0" at offset 38
	w16(0x8825)
	w16(4)
	w32(1)
	w32(44) // GPS IFD at 44
	w32(0)  // next IFD
	// offset 38
	tiff.WriteString("Acme\x00\x00")
	// GPS IFD at 44: 4 entries
	w16(4)
	entries := []struct {
		tag, typ   uint16
		count, val uint32
	}{{1, 2, 2, 'N'}, {2, 5, 3, 98}, {3, 2, 2, 'W'}, {4, 5, 3, 122}}
	for _, e := range entries {
		w16(e.tag)
		w16(e.typ)
		w32(e.count)
		w32(e.val)
	}
	w32(0)
	// offset 98: latitude 52/1 31/1 0/1 ; offset 122: longitude 13/1 24/1 36/1
	for _, v := range []uint32{52, 1, 31, 1, 0, 1, 13, 1, 24, 1, 36, 1} {
		w32(v)
	}
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var j bytes.Buffer
	jpeg.Encode(&j, img, nil)
	jb := j.Bytes()
	seg := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	var out bytes.Buffer
	out.Write(jb[:2])
	out.Write([]byte{0xff, 0xe1})
	binary.Write(&out, binary.BigEndian, uint16(len(seg)+2))
	out.Write(seg)
	out.Write(jb[2:])
	return out.Bytes()
}

func TestAnalyzeEXIF(t *testing.T) {
	m := Analyze(exifJPEG(t))
	if m.EXIF["make"] != "Acme" {
		t.Fatalf("make = %q (%v)", m.EXIF["make"], m.EXIF)
	}
	if m.GPS == nil || m.GPS.Latitude != 52.516667 || m.GPS.Longitude != -13.41 {
		t.Fatalf("gps = %+v", m.GPS)
	}
	if m.Width != 16 {
		t.Fatalf("width = %d", m.Width)
	}
}

func gradient(w, h int, invert bool) []byte {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(x * 255 / w)
			if (y/(h/4))%2 == 1 {
				v = 255 - v
			}
			if invert {
				v = 255 - v
			}
			img.SetGray(x, y, color.Gray{v})
		}
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func TestDHash(t *testing.T) {
	a, b, c := DHash(gradient(200, 160, false)), DHash(gradient(90, 72, false)), DHash(gradient(200, 160, true))
	if a == "" || b == "" {
		t.Fatal("no hash")
	}
	if d := Distance(a, b); d > 6 {
		t.Fatalf("resized copy distance %d", d)
	}
	if d := Distance(a, c); d < 20 {
		t.Fatalf("different image distance %d", d)
	}
	if Distance("zz", a) != -1 {
		t.Fatal("invalid hash accepted")
	}
}
