package photos

// Aufnahmedatum aus Fuji RAF, PNG und WebP. Alle drei enthalten gewöhnliches Exif.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
)

const maxChunks = 10000 // mehr Stücke vor dem Exif hat kein echtes Bild

// rafExif liest das JPEG, das in jeder Fuji-RAF-Datei steckt; seine Stelle steht im Kopf.
func rafExif(r io.ReaderAt, size int64) []byte {
	var h [8]byte
	if _, err := r.ReadAt(h[:4], 84); err != nil {
		return nil
	}
	off := int64(binary.BigEndian.Uint32(h[:4]))
	if off < 88 || off >= size-2 {
		return nil
	}
	if _, err := r.ReadAt(h[:2], off); err != nil || h[0] != 0xFF || h[1] != 0xD8 {
		return nil
	}
	return jpegExif(bufio.NewReader(io.NewSectionReader(r, off+2, size-off-2)))
}

// pngExif sucht den Abschnitt „eXIf“; die Bilddaten werden dabei übersprungen.
func pngExif(r io.ReaderAt, size int64) []byte {
	var h [8]byte // Länge und Art; nach den Daten folgen 4 Bytes Prüfsumme
	off := int64(8)
	for i := 0; i < maxChunks && off <= size-8; i++ {
		if _, err := r.ReadAt(h[:], off); err != nil {
			return nil
		}
		n := int64(binary.BigEndian.Uint32(h[:4]))
		switch string(h[4:]) {
		case "eXIf":
			return exifBlock(readRange(r, off+8, n, maxExif))
		case "IEND":
			return nil
		}
		off += 12 + n
	}
	return nil
}

// webpExif sucht das Stück „EXIF“ einer WebP-Datei.
func webpExif(r io.ReaderAt, size int64) []byte {
	var h [8]byte
	off := int64(12) // hinter „RIFF“, Länge und „WEBP“
	for i := 0; i < maxChunks && off <= size-8; i++ {
		if _, err := r.ReadAt(h[:], off); err != nil {
			return nil
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		if string(h[:4]) == "EXIF" {
			return exifBlock(readRange(r, off+8, n, maxExif))
		}
		off += 8 + n + n&1
	}
	return nil
}

// exifBlock entfernt die Kennung, die manche Programme vor die TIFF-Struktur setzen.
func exifBlock(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte("Exif\x00\x00"))
}
