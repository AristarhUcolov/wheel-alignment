package vision

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
)

// jpegHeader is the beginning of a phone's JPEG: an orientation among other
// tags, in either byte order, behind the segment some phones put first.
func jpegHeader(bo binary.ByteOrder, orientation uint16) []byte {
	var t bytes.Buffer
	w := func(vs ...any) {
		for _, v := range vs {
			_ = binary.Write(&t, bo, v)
		}
	}
	if bo == binary.BigEndian {
		t.WriteString("MM")
	} else {
		t.WriteString("II")
	}
	w(uint16(42), uint32(8), uint16(3))
	w(uint16(0x010F), uint16(2), uint32(4), uint32(0))
	w(uint16(0x0112), uint16(3), uint32(1), orientation, uint16(0))
	w(uint16(0x011A), uint16(5), uint32(1), uint32(0), uint32(0))
	seg := func(marker byte, body []byte) []byte {
		b := binary.BigEndian.AppendUint16([]byte{0xFF, marker}, uint16(len(body)+2))
		return append(b, body...)
	}
	out := append([]byte{0xFF, 0xD8}, seg(0xE0, []byte("JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"))...)
	out = append(out, seg(0xE1, append([]byte("Exif\x00\x00"), t.Bytes()...))...)
	return append(out, 0xFF, 0xDA, 0, 2)
}

// TestDownFromExif: the direction of gravity for every way a phone can note, and
// upright for a file that notes nothing — whatever is wrong with it.
func TestDownFromExif(t *testing.T) {
	want := []geom.Vec3{geom.V(0, 1, 0), geom.V(0, 1, 0), geom.V(0, -1, 0), geom.V(0, -1, 0),
		geom.V(1, 0, 0), geom.V(1, 0, 0), geom.V(-1, 0, 0), geom.V(-1, 0, 0)}
	for _, bo := range []binary.ByteOrder{binary.BigEndian, binary.LittleEndian} {
		for i, w := range want {
			if got := downOf(exifOrientation(jpegHeader(bo, uint16(i+1)))); got != w {
				t.Errorf("%v, orientation %d: down is %v, want %v", bo, i+1, got, w)
			}
		}
	}
	whole := jpegHeader(binary.BigEndian, 3)
	rng := rand.New(rand.NewSource(4))
	for n := range whole {
		exifOrientation(whole[:n]) // cut anywhere: must not panic
		bent := bytes.Clone(whole)
		for range 4 {
			bent[rng.Intn(len(bent))] = byte(rng.Intn(256))
		}
		exifOrientation(bent)
	}
	for _, b := range [][]byte{nil, []byte("GIF89a"), jpegHeader(binary.BigEndian, 0), jpegHeader(binary.BigEndian, 77)} {
		if o := exifOrientation(b); o != 1 {
			t.Errorf("orientation %d out of %.12q", o, b)
		}
	}
}

// TestHugePhotoIsRefused: a picture that would not fit in memory is turned down
// by its header, with advice, and not opened.
func TestHugePhotoIsRefused(t *testing.T) {
	var small bytes.Buffer
	if err := png.Encode(&small, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	if p, err := ReadPhotoHeader(bytes.NewReader(small.Bytes())); err != nil || p != (PhotoHeader{W: 4, H: 3, Down: geom.V(0, 1, 0)}) {
		t.Fatalf("a small picture: %+v, %v", p, err)
	}
	// The same file, claiming in its header to be 9000 × 7000.
	b := bytes.Clone(small.Bytes())
	binary.BigEndian.PutUint32(b[16:], 9000)
	binary.BigEndian.PutUint32(b[20:], 7000)
	binary.BigEndian.PutUint32(b[29:], crc32.ChecksumIEEE(b[12:29]))
	if _, err := DecodeImage(bytes.NewReader(b)); err == nil || !strings.Contains(err.Error(), "9000") {
		t.Errorf("63 megapixels: %v", err)
	}
}

// TestHEICIsNamed: what an iPhone stores by default cannot be read here; saying
// "unknown format" would leave the person guessing.
func TestHEICIsNamed(t *testing.T) {
	for _, brand := range []string{"heic", "mif1"} {
		_, err := DecodeImage(strings.NewReader("\x00\x00\x00\x18ftyp" + brand + "\x00\x00\x00\x00"))
		if err == nil || !strings.Contains(err.Error(), "HEIC") || !strings.Contains(err.Error(), "JPEG") {
			t.Errorf("%s: %v", brand, err)
		}
	}
	if _, err := DecodeImage(strings.NewReader("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00")); err == nil || strings.Contains(err.Error(), "HEIC") {
		t.Errorf("a video: %v", err)
	}
}
