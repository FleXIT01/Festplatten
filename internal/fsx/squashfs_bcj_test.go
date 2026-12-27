package fsx

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/flexit01/festplatten/internal/xz"
)

// x86Aufrufe: lauter CALL-Befehle auf wenige Ziele. Erst der x86-Filter macht daraus Daten, die sich gut packen.
func x86Aufrufe(n int) []byte {
	b := make([]byte, n)
	for at := 0; at+5 <= n; at += 5 {
		b[at] = 0xE8
		binary.LittleEndian.PutUint32(b[at+1:], uint32(1000*(1+at/5%3)-(at+5)))
	}
	return b
}

// armAufrufe: dasselbe mit dem Sprungbefehl BL von ARM.
func armAufrufe(n int) []byte {
	b := make([]byte, n)
	for at := 0; at+4 <= n; at += 4 {
		binary.LittleEndian.PutUint32(b[at:], uint32((4000*(1+at/4%3)-(at+8))/4)&0xFFFFFF|0xEB000000)
	}
	return b
}

// xzBloecke zählt die gepackten Stücke eines Abbilds, die den Filter id benutzen.
func xzBloecke(img []byte, id byte) (n int) {
	for {
		at := bytes.Index(img, []byte{0xFD, '7', 'z', 'X', 'Z', 0})
		if at < 0 {
			return n
		}
		img = img[at+6:]
		if len(img) > 40 && bytes.Contains(img[6:40], []byte{id, 0, 0x21, 1}) {
			n++
		}
	}
}

// Rechnet der Packer Sprungziele um (-Xbcj x86), müssen Programme trotzdem Byte für Byte stimmen.
func TestSquashFSX86Filter(t *testing.T) {
	prog, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(prog) > 4<<20 {
		prog = prog[:4<<20]
	}
	want := map[string][]byte{"aufrufe.bin": x86Aufrufe(700000), "klein": x86Aufrufe(3000), "programm": prog, "text.txt": []byte("hallo")}
	img := squashBild(t, isoBaum(t, want), "-comp", "xz", "-Xbcj", "x86")
	if n := xzBloecke(img, 4); n == 0 {
		t.Fatal("das Abbild benutzt den x86-Filter nicht, der Test prüft nichts")
	}
	got := squashLesen(t, img)
	isoVergleich(t, want, got)
}

// Ein Filter, den fpt nicht kann, ist ein Fehler für die Datei – keine Lücke, die man übersehen kann.
func TestSquashFSFilterFehlt(t *testing.T) {
	want := map[string][]byte{"arm.bin": armAufrufe(5 * 131072), "text.txt": []byte("hallo")}
	img := squashBild(t, isoBaum(t, want), "-comp", "xz", "-Xbcj", "arm")
	if n := xzBloecke(img, 7); n == 0 {
		t.Fatal("das Abbild benutzt den ARM-Filter nicht, der Test prüft nichts")
	}
	f, err := OpenSquashFS(bytes.NewReader(img), 0)
	if err != nil {
		t.Fatal(err)
	}
	files, err := f.List(false, nil)
	if err != nil {
		t.Fatal(err)
	}
	gesehen := 0
	for _, fe := range files {
		var b bytes.Buffer
		switch err := f.Recover(fe, &b); fe.Path {
		case "/arm.bin":
			gesehen++
			var filter *xz.FilterError
			var gap *GapError
			if !errors.As(err, &filter) || errors.As(err, &gap) {
				t.Errorf("arm.bin: %v", err)
			}
		case "/text.txt":
			gesehen++
			if err != nil || b.String() != "hallo" {
				t.Errorf("text.txt: %v, %q", err, b.String())
			}
		default:
			_ = f.Recover(fe, io.Discard)
		}
	}
	if gesehen != 2 {
		t.Fatalf("Dateien gesehen: %d (%v)", gesehen, files)
	}
}
