package photos

import (
	"bufio"
	"bytes"
	"testing"
)

// EXIF aus fremden Fotos (JPEG-Segmente, TIFF-IFDs, Boxen in HEIC, CR3, MP4 und MOV,
// Stücke in RAF, PNG und WebP) darf nie abstürzen oder hängen.
func FuzzExif(f *testing.F) {
	f.Add([]byte("\xff\xd8\xff\xe1\x00\x1cExif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x32\x01\x02\x00\x14\x00\x00\x00\x1a\x00\x00\x00"))
	f.Add([]byte("MM\x00*\x00\x00\x00\x08\x00\x01\x87\x69\x00\x04\x00\x00\x00\x01\x00\x00\x00\x08"))
	f.Add([]byte("II*\x00\xff\xff\xff\xff"))
	f.Add(heicMit("2022:08:09 10:11:12"))
	f.Add(cr3Mit("2020:01:01 00:00:00", "2019:05:06 07:08:09"))
	f.Add(append(mkBox("ftyp", []byte("qt  ")), mkBox("moov", mvhd(1, seit1904), appleMeta(false, "2019-12-31T23:15:00+0200"))...))
	f.Add(rafMit("2018:03:04 05:06:07"))
	f.Add(pngMit(tiffMit(0x9003, "2018:03:04 05:06:07")))
	f.Add(webpMit(exifJPEG("2018:03:04 05:06:07")))
	f.Fuzz(func(t *testing.T, b []byte) {
		r, n := bytes.NewReader(b), int64(len(b))
		bmffTime(r, n)
		exifDateTime(rafExif(r, n))
		exifDateTime(pngExif(r, n))
		exifDateTime(webpExif(r, n))
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xD8 {
			if tiff := jpegExif(bufio.NewReader(bytes.NewReader(b[2:]))); tiff != nil {
				exifDateTime(tiff)
			}
		}
		exifDateTime(b)
	})
}
