package crypt

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/flexit01/festplatten/internal/mem"
)

// Auf 32-Bit-Systemen ist der Adressraum eines Prozesses auf rund 4 GB begrenzt. Eine
// VeraCrypt-Argon2-Matrix belegt schon mit Standardwerten 416 MiB (bis 1 GiB); laufen mehrere
// davon gleichzeitig (z. B. fpt crack mit einem Versuch je Kern) und lässt Gos Speicherbereinigung
// den Heap bis zum Doppelten des lebenden Speichers wachsen, ist der Adressraum erschöpft
// („out of memory“). Große Matrizen laufen dort daher nacheinander und teilen sich denselben
// Speicher (argonMatrix). 64-Bit-Systeme bleiben unverändert parallel.
const (
	is32Bit     = ^uintptr(0)>>32 == 0
	argonBigKiB = 64 << 10 // ab 64 MiB gilt eine Matrix als groß
)

var argonBig sync.Mutex

// Argon2-Typen (RFC 9106).
const (
	Argon2d  = 0
	Argon2i  = 1
	Argon2id = 2
)

type block [128]uint64

func le32b(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

// hPrime ist die Hashfunktion variabler Länge H' aus RFC 9106.
func hPrime(out int, in ...[]byte) []byte {
	parts := append([][]byte{le32b(uint32(out))}, in...)
	if out <= 64 {
		return Blake2bSum(out, parts...)
	}
	r := (out+31)/32 - 2
	res := make([]byte, 0, out)
	v := Blake2bSum(64, parts...)
	res = append(res, v[:32]...)
	for i := 2; i <= r; i++ {
		v = Blake2bSum(64, v)
		res = append(res, v[:32]...)
	}
	v = Blake2bSum(out-32*r, v)
	return append(res, v...)
}

func fBlaMka(x, y uint64) uint64 {
	return x + y + 2*uint64(uint32(x))*uint64(uint32(y))
}

func gb(v *block, a, b, c, d int) {
	v[a] = fBlaMka(v[a], v[b])
	v[d] = bits.RotateLeft64(v[d]^v[a], -32)
	v[c] = fBlaMka(v[c], v[d])
	v[b] = bits.RotateLeft64(v[b]^v[c], -24)
	v[a] = fBlaMka(v[a], v[b])
	v[d] = bits.RotateLeft64(v[d]^v[a], -16)
	v[c] = fBlaMka(v[c], v[d])
	v[b] = bits.RotateLeft64(v[b]^v[c], -63)
}

// permute wendet P auf 16 Wörter an (Positionen idx).
func permute(v *block, idx [16]int) {
	gb(v, idx[0], idx[4], idx[8], idx[12])
	gb(v, idx[1], idx[5], idx[9], idx[13])
	gb(v, idx[2], idx[6], idx[10], idx[14])
	gb(v, idx[3], idx[7], idx[11], idx[15])
	gb(v, idx[0], idx[5], idx[10], idx[15])
	gb(v, idx[1], idx[6], idx[11], idx[12])
	gb(v, idx[2], idx[7], idx[8], idx[13])
	gb(v, idx[3], idx[4], idx[9], idx[14])
}

// compressG berechnet G(x, y); bei xorInto wird das Ergebnis mit out verknüpft.
func compressG(out, x, y *block, xorInto bool) {
	var r, z block
	for i := range r {
		r[i] = x[i] ^ y[i]
	}
	z = r
	// Zeilen: 8 Zeilen à 16 Wörter
	for row := 0; row < 8; row++ {
		var idx [16]int
		for k := 0; k < 16; k++ {
			idx[k] = 16*row + k
		}
		permute(&z, idx)
	}
	// Spalten: Spalte c besteht aus Wortpaaren (2c, 2c+1) jeder Zeile
	for col := 0; col < 8; col++ {
		var idx [16]int
		for k := 0; k < 8; k++ {
			idx[2*k] = 16*k + 2*col
			idx[2*k+1] = 16*k + 2*col + 1
		}
		permute(&z, idx)
	}
	if xorInto {
		for i := range out {
			out[i] ^= z[i] ^ r[i]
		}
	} else {
		for i := range out {
			out[i] = z[i] ^ r[i]
		}
	}
}

func bytesToBlock(b []byte) block {
	var blk block
	for i := range blk {
		blk[i] = binary.LittleEndian.Uint64(b[8*i:])
	}
	return blk
}

// Argon2 berechnet einen Argon2-Hash (Version 0x13).
// passes = Durchläufe, memKiB = Speicher in KiB, threads = Parallelität (Lanes).
func Argon2(typ int, password, salt []byte, passes, memKiB, threads uint32, keyLen int) ([]byte, error) {
	if threads < 1 || passes < 1 || memKiB < 8*threads {
		return nil, fmt.Errorf("ungültige Argon2-Parameter")
	}
	if memKiB > 4<<20 {
		return nil, fmt.Errorf("Argon2 verlangt %d MiB Speicher – zu viel", memKiB>>10)
	}
	h0 := Blake2bSum(64, le32b(threads), le32b(uint32(keyLen)), le32b(memKiB), le32b(passes), le32b(0x13), le32b(uint32(typ)),
		le32b(uint32(len(password))), password, le32b(uint32(len(salt))), salt, le32b(0), le32b(0))
	p := int(threads)
	m := int(memKiB) / (4 * p) * (4 * p)
	q := m / p
	segLen := q / 4
	matrix, done, err := argonMemory(m)
	if err != nil {
		return nil, err
	}
	defer done()
	at := func(lane, col int) *block { return &matrix[lane*q+col] }
	for l := 0; l < p; l++ {
		*at(l, 0) = bytesToBlock(hPrime(1024, h0, le32b(0), le32b(uint32(l))))
		*at(l, 1) = bytesToBlock(hPrime(1024, h0, le32b(1), le32b(uint32(l))))
	}
	var zero block
	for pass := 0; pass < int(passes); pass++ {
		for slice := 0; slice < 4; slice++ {
			var wg sync.WaitGroup
			for lane := 0; lane < p; lane++ {
				wg.Add(1)
				go func(lane int) {
					defer wg.Done()
					independent := typ == Argon2i || (typ == Argon2id && pass == 0 && slice < 2)
					var addr, in block
					if independent {
						in[0], in[1], in[2], in[3], in[4], in[5] = uint64(pass), uint64(lane), uint64(slice), uint64(m), uint64(passes), uint64(typ)
					}
					start := 0
					if pass == 0 && slice == 0 {
						start = 2
						if independent {
							in[6]++
							var t block
							compressG(&t, &zero, &in, false)
							compressG(&addr, &zero, &t, false)
						}
					}
					for i := start; i < segLen; i++ {
						col := slice*segLen + i
						prev := col - 1
						if col == 0 {
							prev = q - 1
						}
						var rnd uint64
						if independent {
							if i%128 == 0 {
								in[6]++
								var t block
								compressG(&t, &zero, &in, false)
								compressG(&addr, &zero, &t, false)
							}
							rnd = addr[i%128]
						} else {
							rnd = at(lane, prev)[0]
						}
						j1 := rnd & 0xffffffff
						refLane := int((rnd >> 32) % uint64(p))
						if pass == 0 && slice == 0 {
							refLane = lane
						}
						var area int
						same := refLane == lane
						if pass == 0 {
							if same {
								area = slice*segLen + i - 1
							} else {
								area = slice * segLen
								if i == 0 {
									area--
								}
							}
						} else {
							if same {
								area = q - segLen + i - 1
							} else {
								area = q - segLen
								if i == 0 {
									area--
								}
							}
						}
						x := (j1 * j1) >> 32
						y := (uint64(area) * x) >> 32
						rel := uint64(area) - 1 - y
						startPos := 0
						if pass != 0 && slice != 3 {
							startPos = (slice + 1) * segLen
						}
						refCol := int((uint64(startPos) + rel) % uint64(q))
						compressG(at(lane, col), at(lane, prev), at(refLane, refCol), pass != 0)
					}
				}(lane)
			}
			wg.Wait()
		}
	}
	final := *at(0, q-1)
	for l := 1; l < p; l++ {
		b := at(l, q-1)
		for i := range final {
			final[i] ^= b[i]
		}
	}
	fb := make([]byte, 1024)
	for i := range final {
		binary.LittleEndian.PutUint64(fb[8*i:], final[i])
	}
	return hPrime(keyLen, fb), nil
}

// argonKeep ist die zuletzt benutzte große Matrix (nur 32 Bit, geschützt durch argonBig). Beim Durchprobieren vieler
// Kennwörter zerstückelt sonst jede neue Matrix den knappen Adressraum, bis kein zusammenhängendes Stück mehr frei ist.
var (
	argonKeep  []block
	argonTimer *time.Timer
)

const argonKeepFor = 30 * time.Second

// argonMemory liefert m Blöcke (je 1 KiB), sobald sie in den freien Speicher passen. Der Inhalt ist beliebig: Durchlauf 0
// überschreibt jeden Block, bevor er gelesen wird.
func argonMemory(m int) (matrix []block, done func(), err error) {
	done = func() {}
	if m < argonBigKiB {
		return make([]block, m), done, nil
	}
	if !is32Bit {
		if done, err = mem.Big(int64(m) << 10); err != nil {
			return nil, nil, err
		}
		return make([]block, m), done, nil
	}
	argonBig.Lock()
	if cap(argonKeep) < m { // sonst liegt der Speicher schon bereit
		argonKeep = nil
		if done, err = mem.Big(int64(m) << 10); err != nil {
			argonBig.Unlock()
			return nil, nil, err
		}
	}
	big := done // die Rückgabe unten überschreibt done
	return argonMatrix(m), func() {
		argonPark()
		big()
		argonBig.Unlock()
	}, nil
}

// argonMatrix liefert m Blöcke mit beliebigem Inhalt. Wird die Matrix eine Weile nicht gebraucht, geht der Speicher
// zurück, damit er einem folgenden Auftrag (z. B. Dateien herausholen) nicht fehlt.
func argonMatrix(m int) []block {
	if argonTimer != nil {
		argonTimer.Stop()
	}
	if cap(argonKeep) < m {
		argonKeep = nil
		runtime.GC()
		argonKeep = make([]block, m)
	}
	return argonKeep[:m]
}

func argonPark() {
	argonTimer = time.AfterFunc(argonKeepFor, func() {
		argonBig.Lock()
		argonKeep = nil
		argonBig.Unlock()
		debug.FreeOSMemory()
	})
}
