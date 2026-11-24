package ata

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// simTPer simuliert ein Opal-2.0-Laufwerk (Locking SP, 3 Sperrbereiche, Shadow-MBR).
type simTPer struct {
	password   []byte // erwartete HostChallenge für Admin1
	locked     map[int][2]uint64
	mbrDone    uint64
	session    bool
	authorized []byte
	queue      [][]byte
	attempts   int
	psid       []byte
	reverted   bool
}

func (s *simTPer) reply(payload []byte) { s.queue = append(s.queue, packet(0x07FE, 1, 105, payload)) }

func statusList(st byte) []byte { return []byte{tEndOfData, tStartList, st, 0, 0, tEndList} }

func (s *simTPer) send(_ disk.Device, _ string, _ byte, comID uint16, data []byte) error {
	_, _, pl, _, err := unpack(data)
	if err != nil {
		return err
	}
	a := decodeTokens(pl)
	if len(a) == 1 && a[0].ctl == tEndSession {
		s.session = false
		s.reply([]byte{tEndSession})
		return nil
	}
	if len(a) < 3 || a[0].ctl != tCall {
		return errors.New("kein Methodenaufruf")
	}
	inv, meth := a[1].bytes, a[2].bytes
	switch {
	case bytes.Equal(meth, uidStartSession):
		s.attempts++
		var sp, ch, auth []byte
		for i := range a {
			if a[i].ctl == tStartName && i+2 < len(a) && a[i+1].isNum {
				switch a[i+1].num {
				case 0:
					ch = a[i+2].bytes
				case 3:
					auth = a[i+2].bytes
				}
			}
		}
		sp = a[5].bytes
		ok := false
		switch {
		case bytes.Equal(sp, uidLockingSP) && bytes.Equal(auth, uidAdmin1):
			ok = bytes.Equal(ch, s.password)
		case bytes.Equal(sp, uidAdminSP) && bytes.Equal(auth, uidPSID):
			ok = bytes.Equal(ch, s.psid)
		}
		if !ok {
			s.reply(append([]byte{tCall, 0xA8, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0xA8, 0, 0, 0, 0, 0, 0, 0xFF, 0x03, tStartList, tEndList}, statusList(1)...))
			return nil
		}
		s.session, s.authorized = true, sp
		r := []byte{tCall, 0xA8, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0xA8, 0, 0, 0, 0, 0, 0, 0xFF, 0x03, tStartList, 0x81, 105, 0x81, 1, tEndList}
		s.reply(append(r, statusList(0)...))
	case !s.session:
		s.reply(statusList(1))
	case bytes.Equal(meth, uidRevert) && bytes.Equal(inv, uidAdminSP):
		s.reverted = true
		s.reply(statusList(0))
	case bytes.Equal(meth, uidSet):
		if bytes.Equal(inv, uidMBRControl) {
			s.mbrDone = a[9].num
			s.reply(statusList(0))
			return nil
		}
		for r := 0; r < 16; r++ {
			if bytes.Equal(inv, lockingRange(r)) {
				if _, ok := s.locked[r]; !ok {
					s.reply(statusList(0x0C))
					return nil
				}
				s.locked[r] = [2]uint64{a[9].num, a[13].num}
				s.reply(statusList(0))
				return nil
			}
		}
		s.reply(statusList(0x0C))
	default:
		s.reply(statusList(0x0C))
	}
	return nil
}

func (s *simTPer) recv(_ disk.Device, _ string, _ byte, comID uint16, n int) ([]byte, error) {
	if comID == 1 { // Level-0-Discovery
		b := make([]byte, n)
		lock := byte(0x1B) // unterstützt, aktiv, verschlüsselt, Shadow-MBR
		if s.locked[0][0] == 1 {
			lock |= 4
		}
		feats := []byte{0x00, 0x02, 0x10, 0x0C, lock, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
			0x02, 0x03, 0x10, 0x10, 0x07, 0xFE, 0x00, 0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
		copy(b[48:], feats)
		binary.BigEndian.PutUint32(b, uint32(44+len(feats)))
		return b, nil
	}
	if len(s.queue) == 0 {
		return make([]byte, n), nil
	}
	r := s.queue[0]
	s.queue = s.queue[1:]
	return r, nil
}

func withSim(t *testing.T, s *simTPer) {
	oldS, oldR, oldSer := secSendFn, secRecvFn, opalSerialFn
	secSendFn, secRecvFn, opalTestMode = s.send, s.recv, "ata"
	opalSerialFn = func(disk.Device, string) ([]byte, error) { return []byte("WD-1234567890       "), nil }
	t.Cleanup(func() { secSendFn, secRecvFn, opalSerialFn, opalTestMode = oldS, oldR, oldSer, "" })
}

func TestOpalUnlockSedutilHash(t *testing.T) {
	pw := crypt.PBKDF2(sha1.New, []byte("geheim"), []byte("WD-1234567890       "), 75000, 32)
	s := &simTPer{password: pw, locked: map[int][2]uint64{0: {1, 1}, 1: {1, 1}, 2: {1, 1}}}
	withSim(t, s)
	if _, err := OpalUnlock(nil, OpalUnlockOptions{Password: "falsch", Hash: "sedutil"}); err == nil {
		t.Fatal("falsches Kennwort akzeptiert")
	}
	res, err := OpalUnlock(nil, OpalUnlockOptions{Password: "geheim"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Hash != "sedutil" || len(res.Ranges) != 3 || !res.MBRDone || s.mbrDone != 1 {
		t.Fatalf("%+v mbr=%d", res, s.mbrDone)
	}
	for r, v := range s.locked {
		if v != [2]uint64{0, 0} {
			t.Fatalf("Bereich %d noch gesperrt", r)
		}
	}
	if s.session {
		t.Fatal("Sitzung nicht geschlossen")
	}
	// wieder sperren, nur Bereich 1
	if _, err := OpalUnlock(nil, OpalUnlockOptions{Password: "geheim", Hash: "sedutil", Ranges: []int{1}, Lock: true}); err != nil {
		t.Fatal(err)
	}
	if s.locked[1] != [2]uint64{1, 1} || s.locked[0] != [2]uint64{0, 0} || s.mbrDone != 0 {
		t.Fatalf("Sperren: %+v mbr=%d", s.locked, s.mbrDone)
	}
	// nicht existierender Bereich explizit → Fehler
	if _, err := OpalUnlock(nil, OpalUnlockOptions{Password: "geheim", Hash: "sedutil", Ranges: []int{7}}); err == nil {
		t.Fatal("Bereich 7 dürfte nicht existieren")
	}
}

func TestOpalUnlockRawFallbackAndPSID(t *testing.T) {
	s := &simTPer{password: []byte("klartext"), locked: map[int][2]uint64{0: {1, 1}}, psid: []byte("ABCDEFGHIJKLMNOPQRSTUVWXYZ012345")}
	withSim(t, s)
	res, err := OpalUnlock(nil, OpalUnlockOptions{Password: "klartext"})
	if err != nil || res.Hash != "raw" || res.Attempts != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if err := PSIDRevert(nil, "abcd-efgh-ijkl-mnop-qrst-uvwx-yz01-2345"); err != nil || !s.reverted {
		t.Fatalf("PSID: %v", err)
	}
	if err := PSIDRevert(nil, "ABCDEFGHIJKLMNOPQRSTUVWXYZ999999"); err == nil {
		t.Fatal("falsche PSID akzeptiert")
	}
}

func TestOpalAuthority(t *testing.T) {
	if a, _ := opalAuthority("User3"); !bytes.Equal(a, uid(0x0000000900030003)) {
		t.Fatal("User3")
	}
	if _, err := opalAuthority("root"); err == nil {
		t.Fatal("root")
	}
}
