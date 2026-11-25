// Baut das macOS-Programmpaket „Festplatten-Toolkit.app“ als ZIP: ein
// Universal-Programm (Intel + Apple Silicon) aus den beiden fpt-Builds, Symbol
// und Info.plist. Doppelklick startet die grafische Oberfläche; fpt fragt dann
// selbst per Systemdialog nach dem Administratorkennwort.
//
// Aufruf: go run ./scripts/macapp DIST-ORDNER VERSION
package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"time"
)

const appName = "Festplatten-Toolkit.app"

func main() {
	if len(os.Args) < 3 {
		fail("Aufruf: macapp DIST-ORDNER VERSION")
	}
	dist, version := os.Args[1], os.Args[2]
	var thin [][]byte
	for _, n := range []string{"fpt-macos-amd64", "fpt-macos-arm64"} {
		b, err := os.ReadFile(filepath.Join(dist, n))
		if err != nil {
			fail("%v", err)
		}
		thin = append(thin, b)
	}
	fat, err := universal(thin)
	if err != nil {
		fail("%v", err)
	}
	iconPNG, err := os.ReadFile("internal/app/web/icon.png")
	if err != nil {
		fail("%v", err)
	}
	icns, err := makeICNS(iconPNG)
	if err != nil {
		fail("%v", err)
	}
	out := filepath.Join(dist, "fpt-macos-app.zip")
	f, err := os.Create(out)
	if err != nil {
		fail("%v", err)
	}
	zw := zip.NewWriter(f)
	now := time.Now()
	add := func(name string, mode os.FileMode, data []byte) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: now}
		h.SetMode(mode)
		if mode.IsDir() {
			h.Method = zip.Store
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			fail("%v", err)
		}
		w.Write(data)
	}
	for _, d := range []string{"", "Contents/", "Contents/MacOS/", "Contents/Resources/"} {
		add(appName+"/"+d, os.ModeDir|0o755, nil)
	}
	add(appName+"/Contents/Info.plist", 0o644, []byte(fmt.Sprintf(plist, version, version)))
	add(appName+"/Contents/PkgInfo", 0o644, []byte("APPL????"))
	add(appName+"/Contents/MacOS/fpt", 0o755, fat)
	add(appName+"/Contents/Resources/fpt.icns", 0o644, icns)
	add("LIESMICH.txt", 0o644, []byte(readme))
	for _, n := range []string{"LICENSE", "NOTICE"} { // Apache-2.0: Lizenz und Hinweise beilegen
		if b, err := os.ReadFile(n); err == nil {
			add(appName+"/Contents/Resources/"+n, 0o644, b)
		}
	}
	if err := zw.Close(); err != nil {
		fail("%v", err)
	}
	f.Close()
	// das Universal-Programm auch einzeln (für Terminal-Nutzer)
	if err := os.WriteFile(filepath.Join(dist, "fpt-macos-universal"), fat, 0o755); err != nil {
		fail("%v", err)
	}
	fmt.Println("  →", out)
}

func fail(f string, a ...interface{}) {
	fmt.Fprintf(os.Stderr, "macapp: "+f+"\n", a...)
	os.Exit(1)
}

// universal fügt dünne 64-Bit-Mach-O-Programme zu einem „fat“-Programm zusammen
// (wie lipo -create); die Signaturen der Einzelteile bleiben unverändert.
func universal(thin [][]byte) ([]byte, error) {
	const align = 14 // 2^14 = 16 KiB, Seitengröße Apple Silicon
	var hdr bytes.Buffer
	binary.Write(&hdr, binary.BigEndian, []uint32{0xcafebabe, uint32(len(thin))})
	off := uint32(1 << align)
	var body []byte
	for _, b := range thin {
		if len(b) < 32 || binary.LittleEndian.Uint32(b) != 0xfeedfacf {
			return nil, fmt.Errorf("kein 64-Bit-Mach-O-Programm")
		}
		cpu, sub := binary.LittleEndian.Uint32(b[4:]), binary.LittleEndian.Uint32(b[8:])
		binary.Write(&hdr, binary.BigEndian, []uint32{cpu, sub, off, uint32(len(b)), align})
		pad := int(off) - (1 << align) - len(body)
		body = append(body, make([]byte, pad)...)
		body = append(body, b...)
		off += uint32(len(b))
		off = (off + 1<<align - 1) &^ (1<<align - 1)
	}
	out := make([]byte, 1<<align)
	copy(out, hdr.Bytes())
	return append(out, body...), nil
}

// makeICNS erzeugt eine Apple-Symboldatei mit PNG-Einträgen 128, 256 und 512 Pixel.
func makeICNS(src []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, err
	}
	var entries bytes.Buffer
	for _, e := range []struct {
		typ  string
		size int
	}{{"ic09", 512}, {"ic08", 256}, {"ic07", 128}} {
		im := img
		for im.Bounds().Dx() > e.size {
			im = half(im)
		}
		var p bytes.Buffer
		if err := png.Encode(&p, im); err != nil {
			return nil, err
		}
		entries.WriteString(e.typ)
		binary.Write(&entries, binary.BigEndian, uint32(8+p.Len()))
		entries.Write(p.Bytes())
	}
	var out bytes.Buffer
	out.WriteString("icns")
	binary.Write(&out, binary.BigEndian, uint32(8+entries.Len()))
	out.Write(entries.Bytes())
	return out.Bytes(), nil
}

// half verkleinert auf die halbe Größe (2×2-Mittelwert, alphagewichtet).
func half(src image.Image) image.Image {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx()/2, b.Dy()/2))
	for y := 0; y < b.Dy()/2; y++ {
		for x := 0; x < b.Dx()/2; x++ {
			var r, g, bl, a float64
			for _, d := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
				c := color.NRGBAModel.Convert(src.At(b.Min.X+2*x+d[0], b.Min.Y+2*y+d[1])).(color.NRGBA)
				w := float64(c.A)
				r, g, bl, a = r+float64(c.R)*w, g+float64(c.G)*w, bl+float64(c.B)*w, a+w
			}
			if a > 0 {
				dst.SetNRGBA(x, y, color.NRGBA{uint8(r / a), uint8(g / a), uint8(bl / a), uint8(a / 4)})
			}
		}
	}
	return dst
}

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key><string>de</string>
	<key>CFBundleExecutable</key><string>fpt</string>
	<key>CFBundleIconFile</key><string>fpt</string>
	<key>CFBundleIdentifier</key><string>io.github.flexit01.festplatten</string>
	<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	<key>CFBundleName</key><string>Festplatten-Toolkit</string>
	<key>CFBundleDisplayName</key><string>Festplatten-Toolkit</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleShortVersionString</key><string>%s</string>
	<key>CFBundleVersion</key><string>%s</string>
	<key>LSMinimumSystemVersion</key><string>11.0</string>
	<key>LSUIElement</key><true/>
	<key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
`

const readme = `Festplatten-Toolkit für macOS
=============================

1. „Festplatten-Toolkit.app“ in den Ordner „Programme“ ziehen.
2. Doppelklick auf die App. Beim ersten Start meldet macOS, dass die App aus
   dem Internet stammt und nicht von Apple geprüft wurde:
   - macOS 15 und neuer: Systemeinstellungen → Datenschutz & Sicherheit →
     ganz unten „Dennoch öffnen“ klicken, dann die App erneut öffnen.
   - macOS 11–14: Rechtsklick (Ctrl-Klick) auf die App → „Öffnen“ → „Öffnen“.
   Alternativ im Terminal:  xattr -dr com.apple.quarantine "/Applications/Festplatten-Toolkit.app"
3. fpt fragt nach dem Administratorkennwort (für den Zugriff auf Laufwerke)
   und öffnet dann sein Programmfenster. Ohne Kennwort läuft es eingeschränkt.

Für das Programmfenster wird Google Chrome, Microsoft Edge, Chromium oder Brave
verwendet; ist keiner installiert, öffnet sich Safari.

Kommandozeile: Contents/MacOS/fpt ist das vollständige fpt (Intel und Apple
Silicon), z. B.  sudo "/Applications/Festplatten-Toolkit.app/Contents/MacOS/fpt" list
`
