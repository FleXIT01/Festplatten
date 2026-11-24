package ata

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/disk"
)

// Weitere UIDs (TCG Storage Opal SSC 2.0, Kapitel 5).
var (
	uidLockingSP  = uid(0x0000020500000002)
	uidAdmin1     = uid(0x0000000900010001)
	uidUser1      = uid(0x0000000900030001)
	uidSet        = uid(0x0000000600000017)
	uidMBRControl = uid(0x0000080300000001)
	uidLockGlobal = uid(0x0000080200000001)
)

// lockingRange liefert die UID eines Sperrbereichs (0 = global).
func lockingRange(n int) []byte {
	if n == 0 {
		return uidLockGlobal
	}
	return uid(0x0000080200030000 + uint64(n))
}

// Authority liefert die UID für "Admin1", "User1", "User2" … .
func opalAuthority(name string) ([]byte, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case n == "admin1" || n == "admin" || n == "":
		return uidAdmin1, nil
	case strings.HasPrefix(n, "admin"):
		k, err := strconv.Atoi(n[5:])
		if err != nil || k < 1 || k > 4 {
			break
		}
		return uid(0x0000000900010000 + uint64(k)), nil
	case strings.HasPrefix(n, "user"):
		k, err := strconv.Atoi(n[4:])
		if err != nil || k < 1 || k > 32 {
			break
		}
		return uid(0x0000000900030000 + uint64(k)), nil
	}
	return nil, fmt.Errorf("unbekannter Opal-Benutzer %q (Admin1…Admin4, User1…User32)", name)
}

// startSession öffnet eine schreibende, authentifizierte Sitzung.
func startSession(d disk.Device, sp, authority, challenge []byte) (*opalSession, error) {
	inf, err := OpalDiscovery(d)
	if err != nil {
		return nil, err
	}
	comID := inf.BaseComID
	if comID == 0 {
		comID = 0x07FE
	}
	s := &opalSession{d: d, mode: inf.Transport, comID: comID}
	const hostSession = 105
	start := methodCall(uidSMU, uidStartSession, func(t *tokens) {
		t.uint(hostSession)
		t.bytes(sp)
		t.uint(1) // schreibend
		t.raw(tStartName)
		t.uint(0) // HostChallenge
		t.bytes(challenge)
		t.raw(tEndName, tStartName)
		t.uint(3) // HostSigningAuthority
		t.bytes(authority)
		t.raw(tEndName)
	})
	resp, err := s.exchange(start)
	if err != nil {
		return nil, fmt.Errorf("StartSession: %v", err)
	}
	if st, err := statusOf(resp); err != nil || st != 0 {
		if err != nil {
			return nil, err
		}
		return nil, &OpalError{Op: "Sitzung", Status: st}
	}
	// SyncSession liefert die Sitzungsnummern: [HSN, TSN]
	var nums []uint64
	for _, a := range resp {
		if a.isNum {
			nums = append(nums, a.num)
		}
	}
	if len(nums) < 2 {
		return nil, errors.New("SyncSession ohne Sitzungsnummern")
	}
	s.hsn, s.tsn = uint32(nums[0]), uint32(nums[1])
	return s, nil
}

// OpalError ist ein vom Laufwerk gemeldeter Methodenstatus.
type OpalError struct {
	Op     string
	Status uint64
}

func (e *OpalError) Error() string {
	m := opalStatus[e.Status]
	if m == "" {
		m = fmt.Sprintf("Status 0x%02X", e.Status)
	}
	if e.Status == 1 && e.Op == "Sitzung" {
		m = "nicht berechtigt (falsches Kennwort/PSID oder falscher Benutzer)"
	}
	return e.Op + " abgelehnt: " + m
}

func (s *opalSession) call(invoking, method []byte, args func(*tokens), op string) error {
	resp, err := s.exchange(methodCall(invoking, method, args))
	if err != nil {
		return fmt.Errorf("%s: %v", op, err)
	}
	st, err := statusOf(resp)
	if err != nil {
		return err
	}
	if st != 0 {
		return &OpalError{Op: op, Status: st}
	}
	return nil
}

// set schreibt Spalten (Nummer → Wert) eines Tabellenobjekts.
func (s *opalSession) set(obj []byte, cols map[int]uint64, op string) error {
	return s.call(obj, uidSet, func(t *tokens) {
		t.raw(tStartName)
		t.uint(1) // Values
		t.raw(tStartList)
		for c := 0; c < 32; c++ {
			if v, ok := cols[c]; ok {
				t.raw(tStartName)
				t.uint(uint64(c))
				t.uint(v)
				t.raw(tEndName)
			}
		}
		t.raw(tEndList, tEndName)
	}, op)
}

func (s *opalSession) close() {
	_ = secSendFn(s.d, s.mode, 0x01, s.comID, packet(s.comID, s.tsn, s.hsn, []byte{tEndSession}))
	_, _ = secRecvFn(s.d, s.mode, 0x01, s.comID, 2048)
}

// OpalPasswordHash bestimmt, wie das Kennwort an das Laufwerk geht.
//
//	"sedutil": PBKDF2-HMAC-SHA1(Kennwort, Seriennummer, 75000, 32) – wie sedutil-cli/DTA und PBA-Images
//	"raw":     Kennwort unverändert (z. B. Windows eDrive, viele Hersteller-Tools)
func opalChallenge(d disk.Device, mode, password, hash string) ([]byte, error) {
	switch hash {
	case "raw":
		return []byte(password), nil
	case "sedutil":
		sn, err := opalSerial(d, mode)
		if err != nil {
			return nil, fmt.Errorf("Seriennummer für Kennwort-Hash nicht lesbar: %v", err)
		}
		return crypt.PBKDF2(sha1.New, []byte(password), sn, 75000, 32), nil
	}
	return nil, fmt.Errorf("unbekannte Kennwortkodierung %q (sedutil, raw)", hash)
}

// opalSerialFn ist für Tests austauschbar.
var opalSerialFn = func(d disk.Device, mode string) ([]byte, error) {
	if mode == "nvme" {
		c, err := NVMeIdentifyController(d)
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), c.Raw[4:24]...), nil
	}
	id, err := IdentifyATA(d)
	if err != nil {
		return nil, err
	}
	sn := make([]byte, 20)
	for i := 0; i < 20; i += 2 {
		sn[i], sn[i+1] = id.Raw[20+i+1], id.Raw[20+i]
	}
	return sn, nil
}

func opalSerial(d disk.Device, mode string) ([]byte, error) { return opalSerialFn(d, mode) }

// OpalUnlockOptions steuert das Entsperren.
type OpalUnlockOptions struct {
	Password string
	User     string // Admin1 (Standard), User1 …
	Hash     string // "auto" (sedutil, dann raw), "sedutil", "raw"
	Ranges   []int  // nil = global + alle vorhandenen Bereiche 1…15
	Lock     bool   // statt Entsperren wieder sperren
	KeepMBR  bool   // MBRDone nicht setzen
}

// OpalUnlockResult beschreibt, was geändert wurde.
type OpalUnlockResult struct {
	Hash     string
	Ranges   []int
	Skipped  map[int]string
	MBRDone  bool
	Attempts int
}

// OpalUnlock entsperrt (bzw. sperrt) Sperrbereiche mit Kennwort und blendet
// den Shadow-MBR aus, damit die echten Daten sichtbar werden.
// Achtung: Jeder Fehlversuch zählt gegen die Sperrgrenze des Laufwerks.
func OpalUnlock(d disk.Device, o OpalUnlockOptions) (*OpalUnlockResult, error) {
	inf, err := OpalDiscovery(d)
	if err != nil {
		return nil, err
	}
	if !inf.LockingSupport {
		return nil, errors.New("Laufwerk unterstützt keine Opal-Sperrfunktion")
	}
	if !inf.LockingEnabled && !o.Lock {
		return nil, errors.New("Sperrfunktion ist nicht aktiviert – das Laufwerk ist nicht gesperrt")
	}
	auth, err := opalAuthority(o.User)
	if err != nil {
		return nil, err
	}
	hashes := []string{o.Hash}
	if o.Hash == "" || o.Hash == "auto" {
		hashes = []string{"sedutil", "raw"}
	}
	res := &OpalUnlockResult{Skipped: map[int]string{}}
	var s *opalSession
	var lastErr error
	for _, h := range hashes {
		ch, err := opalChallenge(d, inf.Transport, o.Password, h)
		if err != nil {
			lastErr = err
			continue
		}
		res.Attempts++
		s, err = startSession(d, uidLockingSP, auth, ch)
		if err == nil {
			res.Hash = h
			break
		}
		lastErr = err
		var oe *OpalError
		if errors.As(err, &oe) && oe.Status != 1 {
			break // nicht "falsches Kennwort" – weitere Versuche sinnlos
		}
	}
	if s == nil {
		return res, lastErr
	}
	defer s.close()
	val := uint64(0)
	if o.Lock {
		val = 1
	}
	ranges := o.Ranges
	explicit := ranges != nil
	if !explicit {
		ranges = make([]int, 16)
		for i := range ranges {
			ranges[i] = i
		}
	}
	for _, r := range ranges {
		err := s.set(lockingRange(r), map[int]uint64{7: val, 8: val}, fmt.Sprintf("Sperrbereich %d", r))
		if err != nil {
			var oe *OpalError
			if explicit || !errors.As(err, &oe) {
				return res, err
			}
			res.Skipped[r] = err.Error()
			continue
		}
		res.Ranges = append(res.Ranges, r)
	}
	if len(res.Ranges) == 0 {
		return res, fmt.Errorf("kein Sperrbereich änderbar (Rechte von %s?)", o.User)
	}
	if inf.MBREnabled && !o.KeepMBR {
		v := uint64(1)
		if o.Lock {
			v = 0
		}
		if err := s.set(uidMBRControl, map[int]uint64{2: v}, "MBRDone"); err == nil {
			res.MBRDone = true
		} else {
			res.Skipped[-1] = err.Error()
		}
	}
	return res, nil
}
