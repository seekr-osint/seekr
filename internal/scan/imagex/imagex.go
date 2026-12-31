// Package imagex extracts EXIF metadata (including GPS positions) from
// JPEG images and computes perceptual hashes to find similar images.
package imagex

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"  // register decoders
	_ "image/jpeg" //
	_ "image/png"  //
	"math"
	"math/bits"
	"strconv"
	"strings"
)

// Meta is the metadata found in an image.
type Meta struct {
	Width  int               `json:"width,omitempty"`
	Height int               `json:"height,omitempty"`
	EXIF   map[string]string `json:"exif,omitempty"`
	GPS    *GPS              `json:"gps,omitempty"`
}

// GPS is a position from EXIF data.
type GPS struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Altitude  float64 `json:"altitude,omitempty"`
}

// tags of interest: id → name.
var ifd0Tags = map[uint16]string{
	0x010f: "make", 0x0110: "model", 0x0131: "software", 0x0132: "modified", 0x013b: "artist",
	0x8298: "copyright", 0x010e: "description", 0x0112: "orientation",
}
var exifTags = map[uint16]string{
	0x9003: "taken", 0x9004: "digitized", 0xa434: "lens", 0xa433: "lens_make", 0xa431: "body_serial",
	0xa435: "lens_serial", 0x9010: "offset_time", 0xa420: "image_id", 0x9286: "user_comment",
}

// Analyze reads dimensions and, for JPEG files, EXIF data.
func Analyze(b []byte) Meta {
	m := Meta{}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err == nil {
		m.Width, m.Height = cfg.Width, cfg.Height
	}
	if tiff := findEXIF(b); tiff != nil {
		m.EXIF, m.GPS = parseTIFF(tiff)
	}
	return m
}

// findEXIF returns the TIFF block of a JPEG APP1 Exif segment.
func findEXIF(b []byte) []byte {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return nil
	}
	i := 2
	for i+4 <= len(b) {
		if b[i] != 0xff {
			return nil
		}
		marker := b[i+1]
		if marker == 0xda || marker == 0xd9 { // start of scan / end
			return nil
		}
		size := int(binary.BigEndian.Uint16(b[i+2:]))
		if size < 2 || i+2+size > len(b) {
			return nil
		}
		seg := b[i+4 : i+2+size]
		if marker == 0xe1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return seg[6:]
		}
		i += 2 + size
	}
	return nil
}

type tiffReader struct {
	b  []byte
	bo binary.ByteOrder
}

func (t *tiffReader) u16(off int) (uint16, bool) {
	if off < 0 || off+2 > len(t.b) {
		return 0, false
	}
	return t.bo.Uint16(t.b[off:]), true
}

func (t *tiffReader) u32(off int) (uint32, bool) {
	if off < 0 || off+4 > len(t.b) {
		return 0, false
	}
	return t.bo.Uint32(t.b[off:]), true
}

type entry struct {
	tag, typ uint16
	count    uint32
	valueOff int // offset of the value (inline or pointed to)
}

var typeSize = map[uint16]int{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 7: 1, 9: 4, 10: 8}

// ifd reads the entries of an IFD at off.
func (t *tiffReader) ifd(off int) []entry {
	n, ok := t.u16(off)
	if !ok || n > 1000 {
		return nil
	}
	var out []entry
	for k := 0; k < int(n); k++ {
		p := off + 2 + 12*k
		tag, ok1 := t.u16(p)
		typ, ok2 := t.u16(p + 2)
		count, ok3 := t.u32(p + 4)
		if !ok1 || !ok2 || !ok3 {
			break
		}
		size := typeSize[typ] * int(count)
		vo := p + 8
		if size > 4 {
			o, _ := t.u32(p + 8)
			vo = int(o)
		}
		if size == 0 || vo+size > len(t.b) || size > 1<<16 {
			continue
		}
		out = append(out, entry{tag, typ, count, vo})
	}
	return out
}

func (t *tiffReader) str(e entry) string {
	switch e.typ {
	case 2, 7:
		s := string(t.b[e.valueOff : e.valueOff+int(e.count)])
		if e.typ == 7 && strings.HasPrefix(s, "ASCII\x00\x00\x00") {
			s = s[8:]
		}
		s = strings.TrimRight(s, "\x00 ")
		if !isPrintable(s) {
			return ""
		}
		return s
	case 3:
		v, _ := t.u16(e.valueOff)
		return strconv.Itoa(int(v))
	case 4:
		v, _ := t.u32(e.valueOff)
		return strconv.Itoa(int(v))
	case 5:
		return strconv.FormatFloat(t.rational(e.valueOff), 'f', -1, 64)
	}
	return ""
}

func isPrintable(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' {
			return false
		}
	}
	return true
}

func (t *tiffReader) rational(off int) float64 {
	n, ok1 := t.u32(off)
	d, ok2 := t.u32(off + 4)
	if !ok1 || !ok2 || d == 0 {
		return 0
	}
	return float64(n) / float64(d)
}

func (t *tiffReader) dms(e entry) float64 {
	if e.typ != 5 || e.count < 3 {
		return math.NaN()
	}
	return t.rational(e.valueOff) + t.rational(e.valueOff+8)/60 + t.rational(e.valueOff+16)/3600
}

func parseTIFF(b []byte) (map[string]string, *GPS) {
	if len(b) < 8 {
		return nil, nil
	}
	t := &tiffReader{b: b}
	switch string(b[:2]) {
	case "II":
		t.bo = binary.LittleEndian
	case "MM":
		t.bo = binary.BigEndian
	default:
		return nil, nil
	}
	first, _ := t.u32(4)
	tags := map[string]string{}
	var exifOff, gpsOff int
	for _, e := range t.ifd(int(first)) {
		switch e.tag {
		case 0x8769:
			v, _ := t.u32(e.valueOff)
			exifOff = int(v)
		case 0x8825:
			v, _ := t.u32(e.valueOff)
			gpsOff = int(v)
		default:
			if name, ok := ifd0Tags[e.tag]; ok {
				if v := t.str(e); v != "" {
					tags[name] = v
				}
			}
		}
	}
	if exifOff > 0 {
		for _, e := range t.ifd(exifOff) {
			if name, ok := exifTags[e.tag]; ok {
				if v := t.str(e); v != "" {
					tags[name] = v
				}
			}
		}
	}
	var gps *GPS
	if gpsOff > 0 {
		var lat, lon, alt float64 = math.NaN(), math.NaN(), 0
		latRef, lonRef := "N", "E"
		altBelow := false
		for _, e := range t.ifd(gpsOff) {
			switch e.tag {
			case 1:
				latRef = t.str(e)
			case 2:
				lat = t.dms(e)
			case 3:
				lonRef = t.str(e)
			case 4:
				lon = t.dms(e)
			case 5:
				altBelow = e.valueOff < len(b) && b[e.valueOff] == 1
			case 6:
				alt = t.rational(e.valueOff)
			case 0x1d:
				tags["gps_date"] = t.str(e)
			}
		}
		if !math.IsNaN(lat) && !math.IsNaN(lon) && !(lat == 0 && lon == 0) {
			if latRef == "S" {
				lat = -lat
			}
			if lonRef == "W" {
				lon = -lon
			}
			if altBelow {
				alt = -alt
			}
			gps = &GPS{Latitude: round(lat, 6), Longitude: round(lon, 6), Altitude: round(alt, 1)}
		}
	}
	if len(tags) == 0 {
		tags = nil
	}
	return tags, gps
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// DHash returns a 64-bit difference hash as 16 hex digits, or "" when the
// image cannot be decoded. Similar images have hashes with a small Hamming
// distance, even after resizing or recompression.
func DHash(b []byte) string {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return ""
	}
	return DHashImage(img)
}

// DHashImage computes the difference hash of an already-decoded image. It lets
// callers hash a sub-image (such as a cropped face region) without re-encoding.
func DHashImage(img image.Image) string {
	r := img.Bounds()
	if r.Dx() < 9 || r.Dy() < 8 {
		return ""
	}
	// Average grey levels of a 9x8 grid of boxes.
	var grid [8][9]float64
	for gy := 0; gy < 8; gy++ {
		y0, y1 := r.Min.Y+gy*r.Dy()/8, r.Min.Y+(gy+1)*r.Dy()/8
		for gx := 0; gx < 9; gx++ {
			x0, x1 := r.Min.X+gx*r.Dx()/9, r.Min.X+(gx+1)*r.Dx()/9
			var sum float64
			n := 0
			// Sample at most ~16x16 points per box.
			sy, sx := max(1, (y1-y0)/16), max(1, (x1-x0)/16)
			for y := y0; y < y1; y += sy {
				for x := x0; x < x1; x += sx {
					cr, cg, cb, _ := img.At(x, y).RGBA()
					sum += 0.299*float64(cr) + 0.587*float64(cg) + 0.114*float64(cb)
					n++
				}
			}
			if n > 0 {
				grid[gy][gx] = sum / float64(n)
			}
		}
	}
	var h uint64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			h <<= 1
			if grid[y][x] > grid[y][x+1] {
				h |= 1
			}
		}
	}
	return fmt.Sprintf("%016x", h)
}

// Distance returns the Hamming distance of two hashes, or -1 when either
// is invalid.
func Distance(a, b string) int {
	x, err1 := strconv.ParseUint(a, 16, 64)
	y, err2 := strconv.ParseUint(b, 16, 64)
	if err1 != nil || err2 != nil || a == "" || b == "" {
		return -1
	}
	return bits.OnesCount64(x ^ y)
}

// ReverseSearchLinks returns reverse image search URLs for a public image URL.
func ReverseSearchLinks(imageURL string) map[string]string {
	q := urlQueryEscape(imageURL)
	return map[string]string{
		"Google Lens": "https://lens.google.com/uploadbyurl?url=" + q,
		"Bing":        "https://www.bing.com/images/search?view=detailv2&iss=sbi&q=imgurl:" + q,
		"Yandex":      "https://yandex.com/images/search?rpt=imageview&url=" + q,
		"TinEye":      "https://tineye.com/search?url=" + q,
	}
}
