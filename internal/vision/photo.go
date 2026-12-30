package vision

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"

	"github.com/AristarhUcolov/wheel-alignment/internal/geom"
	"github.com/AristarhUcolov/wheel-alignment/internal/i18n"
)

// maxPixels is the largest picture taken apart. A pixel becomes eight bytes, and
// looking for a target takes several copies of the picture, and all of this has
// to run on an old laptop — while twelve megapixels already show a target better
// than the lens draws it.
const maxPixels = 30e6

// Pictures is a series of photographs. They are unpacked one at a time: a dozen
// from a modern phone do not fit into an old laptop's memory at once.
type Pictures struct {
	Names []string // what each photograph is called; may be empty strings
	Load  func(i int) (*Gray, error)
}

// Loaded is a series of pictures that are in memory already.
func Loaded(imgs ...*Gray) Pictures {
	return Pictures{Names: make([]string, len(imgs)), Load: func(i int) (*Gray, error) { return imgs[i], nil }}
}

// PhotoHeader is what a photograph says about itself before it is unpacked.
type PhotoHeader struct {
	W, H int

	// Down is the direction of gravity in the camera's frame, to the nearest
	// quarter turn. A phone stores a picture the way its sensor is mounted and
	// notes beside it how to turn it for looking at. A phone held the other way
	// up gives the same pixels upside down: every viewer turns them back, and
	// whoever reads the pixels alone gets camber with the wrong sign.
	Down geom.Vec3
}

// ReadPhotoHeader reads the size of a photograph and how the camera was held.
func ReadPhotoHeader(r io.Reader) (PhotoHeader, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return PhotoHeader{}, fmt.Errorf(i18n.T("не удалось разобрать изображение: %w"), err)
	}
	return photoHeader(b)
}

func photoHeader(b []byte) (PhotoHeader, error) {
	if isHEIC(b) {
		return PhotoHeader{}, errors.New(i18n.T("снимок в формате HEIC, а нужен JPEG. На iPhone: Настройки → Камера → Форматы → «Наиболее совместимые»; на Android отключите HEIF в настройках камеры"))
	}
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return PhotoHeader{}, fmt.Errorf(i18n.T("не удалось разобрать изображение: %w"), err)
	}
	if float64(c.Width)*float64(c.Height) > maxPixels {
		return PhotoHeader{}, fmt.Errorf(i18n.T("снимок слишком большой — %d×%d. Переключите камеру в обычный режим, 12 мегапикселей хватает с запасом"), c.Width, c.Height)
	}
	return PhotoHeader{W: c.Width, H: c.Height, Down: downOf(exifOrientation(b))}, nil
}

// DecodeImage reads a PNG or JPEG. The pixels stay as the sensor saw them: that
// is what the camera's calibration is about.
func DecodeImage(r io.Reader) (*Gray, error) {
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf(i18n.T("не удалось разобрать изображение: %w"), err)
	}
	if _, err := photoHeader(b); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf(i18n.T("не удалось разобрать изображение: %w"), err)
	}
	return FromImage(src), nil
}

// isHEIC recognises what iPhones, and some Android phones, store by default.
func isHEIC(b []byte) bool {
	if len(b) < 12 || string(b[4:8]) != "ftyp" {
		return false
	}
	switch string(b[8:12]) {
	case "heic", "heix", "hevc", "heim", "heis", "mif1", "msf1":
		return true
	}
	return false
}

// downOf turns an EXIF orientation into the direction of gravity. The tag says
// which edges of the stored picture are the top and the left of the scene.
func downOf(orientation int) geom.Vec3 {
	switch orientation {
	case 3, 4: // the first row is the bottom
		return geom.V(0, -1, 0)
	case 5, 6: // the first column is the top
		return geom.V(1, 0, 0)
	case 7, 8: // the first column is the bottom
		return geom.V(-1, 0, 0)
	}
	return geom.V(0, 1, 0)
}

// exifOrientation finds the orientation tag of a JPEG; 1, upright, when there is
// none to be found.
func exifOrientation(b []byte) int {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(b) && b[i] == 0xFF; {
		marker := b[i+1]
		if marker == 0xFF { // padding
			i++
			continue
		}
		if marker == 0xDA || marker == 0xD9 { // the picture itself: headers are over
			break
		}
		n := int(binary.BigEndian.Uint16(b[i+2:]))
		if n < 2 || i+2+n > len(b) {
			break
		}
		if seg := b[i+4 : i+2+n]; marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

func tiffOrientation(t []byte) int {
	const tag, entry = 0x0112, 12
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder = binary.LittleEndian
	if string(t[:2]) == "MM" {
		bo = binary.BigEndian
	}
	at := int64(bo.Uint32(t[4:]))
	if at+2 > int64(len(t)) {
		return 1
	}
	n := int64(bo.Uint16(t[at:]))
	for e := at + 2; n > 0 && e+entry <= int64(len(t)); e, n = e+entry, n-1 {
		if bo.Uint16(t[e:]) == tag {
			if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			break
		}
	}
	return 1
}
