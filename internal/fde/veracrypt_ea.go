package fde

import (
	"strings"

	"github.com/flexit01/festplatten/internal/crypt"
)

// vcEA ist ein VeraCrypt-Verschlüsselungsverfahren (einzelne Chiffre oder Kaskade), immer
// im XTS-Modus mit 256-Bit-Schlüsseln je Chiffre. ciphers steht in VeraCrypts interner
// Reihenfolge (src/Common/Crypto.c, EncryptionAlgorithms): Beim Verschlüsseln wird die
// erste Chiffre zuerst angewendet; der angezeigte Name entsteht rückwärts aus der Liste
// ({Twofish, AES} heißt „AES-Twofish“). Schlüssel: je Chiffre 32 Byte hintereinander in
// Listenreihenfolge, danach die Tweak-Schlüssel in derselben Anordnung.
type vcEA struct {
	ciphers []string
	create  bool // im echten VeraCrypt neu anlegbar (Kuznyechik-Verfahren nur einhängbar)
}

var vcEAs = []vcEA{
	{[]string{"AES"}, true},
	{[]string{"Serpent"}, true},
	{[]string{"Twofish"}, true},
	{[]string{"Camellia"}, true},
	{[]string{"Kuznyechik"}, false},
	{[]string{"Twofish", "AES"}, true},
	{[]string{"Serpent", "Twofish", "AES"}, true},
	{[]string{"AES", "Serpent"}, true},
	{[]string{"AES", "Twofish", "Serpent"}, true},
	{[]string{"Serpent", "Twofish"}, true},
	{[]string{"Kuznyechik", "Camellia"}, false},
	{[]string{"Twofish", "Kuznyechik"}, false},
	{[]string{"Serpent", "Camellia"}, false},
	{[]string{"AES", "Kuznyechik"}, false},
	{[]string{"Camellia", "Serpent", "Kuznyechik"}, false},
}

// Name liefert den Namen, wie VeraCrypt ihn anzeigt („AES-Twofish-Serpent“).
func (e vcEA) Name() string {
	n := make([]string, len(e.ciphers))
	for i, c := range e.ciphers {
		n[len(n)-1-i] = c
	}
	return strings.Join(n, "-")
}

// keySize: Bytes je Schlüsselhälfte (Daten bzw. Tweak).
func (e vcEA) keySize() int { return 32 * len(e.ciphers) }

// sectorCipher baut das Verfahren aus Daten- und Tweak-Schlüsselmaterial (je keySize Byte).
func (e vcEA) sectorCipher(key1, key2 []byte) (crypt.SectorCipher, error) {
	var c crypt.Cascade
	for i, name := range e.ciphers {
		nb, err := crypt.BlockCipherByName(name)
		if err != nil {
			return nil, err
		}
		b1, err := nb(key1[32*i : 32*i+32])
		if err != nil {
			return nil, err
		}
		b2, err := nb(key2[32*i : 32*i+32])
		if err != nil {
			return nil, err
		}
		c = append(c, crypt.NewXTSBlocks(b1, b2))
	}
	if len(c) == 1 {
		return c[0], nil
	}
	return c, nil
}

// fromKey baut das Verfahren aus zusammenhängendem Schlüsselmaterial (Daten-, dann Tweak-Schlüssel),
// so wie es im Kopf bzw. aus PBKDF2 kommt.
func (e vcEA) fromKey(k []byte) (crypt.SectorCipher, error) {
	n := e.keySize()
	return e.sectorCipher(k[:n], k[n:2*n])
}

// vcEAByName sucht ein Verfahren nach VeraCrypt-Namen (Groß-/Kleinschreibung egal).
func vcEAByName(name string) (vcEA, bool) {
	for _, e := range vcEAs {
		if strings.EqualFold(e.Name(), name) {
			return e, true
		}
	}
	return vcEA{}, false
}

// VeraCryptCipherNames listet alle lesbaren Verfahren; createOnly beschränkt auf jene, die
// VeraCrypt auch neu anlegt.
func VeraCryptCipherNames(createOnly bool) []string {
	var out []string
	for _, e := range vcEAs {
		if !createOnly || e.create {
			out = append(out, e.Name())
		}
	}
	return out
}
