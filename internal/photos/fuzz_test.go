package photos

import (
	"bufio"
	"bytes"
	"testing"
)

// EXIF aus fremden Fotos (JPEG-Segmente, TIFF-IFDs) darf nie abstürzen oder hängen.
func FuzzExif(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x1cExif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x32\x01\x02\x00\x14\x00\x00\x00\x1a\x00\x00\x00"))
	f.Add([]byte("MM\x00*\x00\x00\x00\x08\x00\x01\x87\x69\x00\x04\x00\x00\x00\x01\x00\x00\x00\x08"))
	f.Add([]byte("II*\x00\xff\xff\xff\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xD8 {
			if tiff := jpegExif(bufio.NewReader(bytes.NewReader(b[2:]))); tiff != nil {
				exifDateTime(tiff)
			}
		}
		exifDateTime(b)
	})
}
