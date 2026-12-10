package wipe

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/flexit01/festplatten/internal/testutil"
)

func TestAllMethodsDefined(t *testing.T) {
	if len(Methods) < 25 {
		t.Fatalf("erwartet >= 25 Verfahren, gefunden %d", len(Methods))
	}
	if n := len(Methods["gutmann"].Passes); n != 35 {
		t.Fatalf("Gutmann muss 35 Durchgänge haben, hat %d", n)
	}
	if n := len(Methods["pfitzner"].Passes); n != 33 {
		t.Fatalf("Pfitzner: %d", n)
	}
}

func TestWipeZeroVerify(t *testing.T) {
	d := testutil.NewMemDisk(8 << 20)
	rand.Read(d.Data)
	m, _ := Get("zero")
	r := Run(d, Options{Method: m, Verify: VerifyAll, ChunkSize: 1 << 20})
	if !r.Success {
		t.Fatalf("fehlgeschlagen: %s", r.Error)
	}
	if !bytes.Equal(d.Data, make([]byte, len(d.Data))) {
		t.Fatal("nicht alles genullt")
	}
	if r.Passes[0].VerifiedBytes != int64(len(d.Data)) {
		t.Fatalf("verifiziert %d", r.Passes[0].VerifiedBytes)
	}
}

func TestRandomPassIsVerifiableAndNotRepeating(t *testing.T) {
	d := testutil.NewMemDisk(4 << 20)
	m, _ := Get("dod-3")
	r := Run(d, Options{Method: m, Verify: VerifyAll, ChunkSize: 256 << 10})
	if !r.Success {
		t.Fatalf("fehlgeschlagen: %s", r.Error)
	}
	for _, p := range r.Passes {
		if !p.Verified || p.VerifyFailures != 0 {
			t.Fatalf("Durchgang %d nicht korrekt verifiziert", p.Index)
		}
	}
	// Zufall darf sich nicht blockweise wiederholen
	if bytes.Equal(d.Data[:4096], d.Data[1<<20:1<<20+4096]) {
		t.Fatal("Zufallsstrom wiederholt sich")
	}
}

func TestPatternAndComplement(t *testing.T) {
	d := testutil.NewMemDisk(1 << 20)
	m, _ := Get("custom:92,4924,C")
	r := Run(d, Options{Method: m, Verify: VerifyAll, ChunkSize: 64 << 10})
	if !r.Success {
		t.Fatal(r.Error)
	}
	// Komplement von 0x4924-Muster
	if d.Data[0] != ^byte(0x49) || d.Data[1] != ^byte(0x24) || d.Data[2] != ^byte(0x49) {
		t.Fatalf("Komplement falsch: % x", d.Data[:4])
	}
}

func TestVerifyDetectsDroppedWrites(t *testing.T) {
	d := testutil.NewMemDisk(2 << 20)
	rand.Read(d.Data)
	d.DropWrite[100] = true // Firmware "lügt" bei Sektor 100
	d.DropWrite[2000] = true
	m, _ := Get("zero")
	r := Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20})
	if r.Success {
		t.Fatal("Verifikation hätte fehlschlagen müssen")
	}
	if r.Passes[0].VerifyFailures != 2 {
		t.Fatalf("erwartet 2 abweichende Sektoren, gefunden %d", r.Passes[0].VerifyFailures)
	}
	if r.Passes[0].VerifySamples[0] != 100*512 {
		t.Fatalf("falscher Offset %d", r.Passes[0].VerifySamples[0])
	}
}

func TestSampleVerify(t *testing.T) {
	d := testutil.NewMemDisk(16 << 20)
	m, _ := Get("random")
	r := Run(d, Options{Method: m, Verify: VerifySample, SamplePct: 25, ChunkSize: 1 << 20})
	if !r.Success {
		t.Fatal(r.Error)
	}
	if vb := r.Passes[0].VerifiedBytes; vb < 4<<20 || vb >= 16<<20 {
		t.Fatalf("Stichprobe unplausibel: %d", vb)
	}
}

func TestResumeAfterAbort(t *testing.T) {
	d := testutil.NewMemDisk(4 << 20)
	rand.Read(d.Data)
	state := filepath.Join(t.TempDir(), "wipe.state")
	m, _ := Get("dod-3")
	var stop int32 = 1
	r := Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, Stop: &stop})
	if r.Success || r.Error != ErrAborted.Error() {
		t.Fatalf("Abbruch erwartet, bekam %+v", r.Error)
	}
	atomic.StoreInt32(&stop, 0)
	r = Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, Stop: &stop})
	if !r.Success || !r.Resumed {
		t.Fatalf("Fortsetzung fehlgeschlagen: %v resumed=%v", r.Error, r.Resumed)
	}
}

func TestQuickWipe(t *testing.T) {
	d := testutil.NewMemDisk(32 << 20)
	for i := range d.Data {
		d.Data[i] = 0xAB
	}
	if err := QuickWipeSignatures(d, []int64{10 << 20}); err != nil {
		t.Fatal(err)
	}
	if d.Data[0] != 0 || d.Data[len(d.Data)-1] != 0 || d.Data[10<<20] != 0 {
		t.Fatal("Signaturen nicht gelöscht")
	}
	if d.Data[8<<20] != 0xAB {
		t.Fatal("zu viel gelöscht")
	}
}

// Mit StateKey wird ein veränderter Fortsetzungsstand verworfen: kein „Überspringen“ von Durchgängen.
func TestResumeStateTamperRejected(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	d := testutil.NewMemDisk(4 << 20)
	rand.Read(d.Data)
	state := filepath.Join(t.TempDir(), "wipe.state")
	m, _ := Get("dod-3")
	var stop int32 = 1
	Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, StateKey: key, Stop: &stop})
	atomic.StoreInt32(&stop, 0)

	// Unveränderter Stand: wird fortgesetzt.
	orig, _ := os.ReadFile(state)
	if r := Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, StateKey: key, Stop: &stop}); !r.Success || !r.Resumed {
		t.Fatalf("echter Stand nicht fortgesetzt: %v resumed=%v", r.Error, r.Resumed)
	}
	// Manipuliert: „letzter Durchgang, schon am Ende“ – muss von vorn beginnen.
	var st map[string]interface{}
	json.Unmarshal(orig, &st)
	st["pass"] = float64(len(m.Passes) - 1)
	st["offset"] = float64(4 << 20)
	b, _ := json.Marshal(st)
	os.WriteFile(state, b, 0o600)
	rand.Read(d.Data)
	r := Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, StateKey: key, Stop: &stop})
	if !r.Success || r.Resumed {
		t.Fatalf("manipulierter Stand übernommen: %v resumed=%v", r.Error, r.Resumed)
	}
	// Ohne Schlüssel geschriebener Stand (alte Fassung) wird mit Schlüssel ebenfalls nicht übernommen.
	atomic.StoreInt32(&stop, 1)
	Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, Stop: &stop})
	atomic.StoreInt32(&stop, 0)
	if r := Run(d, Options{Method: m, Verify: VerifyLast, ChunkSize: 1 << 20, StateFile: state, StateKey: key, Stop: &stop}); r.Resumed {
		t.Fatal("Stand ohne HMAC übernommen")
	}
}
