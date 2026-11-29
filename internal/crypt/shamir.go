package crypt

import (
	"crypto/rand"
	"fmt"
)

// Shamir's Secret Sharing über GF(256) (Rijndael-Polynom 0x11b). Ein Geheimnis (z. B. ein
// Kennwort oder Schlüssel) wird in n Teile zerlegt, von denen k zur Wiederherstellung genügen.
// Weniger als k Teile verraten nichts. Teilformat: 1 Byte Index (1..n), dann ein Byte je
// Geheimnisbyte.

var gfExp [512]byte
var gfLog [256]byte

func init() {
	x := byte(1)
	for i := 0; i < 255; i++ {
		gfExp[i] = x
		gfLog[x] = byte(i)
		// x *= 3 (Generator) in GF(256)
		h := x & 0x80
		x <<= 1
		if h != 0 {
			x ^= 0x1b
		}
		x ^= gfExp[i]
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gmul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func gdiv(a, b byte) byte {
	if a == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])-int(gfLog[b])+255]
}

// SplitSecret zerlegt secret in n Teile mit Schwelle k (2≤k≤n≤255).
func SplitSecret(secret []byte, k, n int) ([][]byte, error) {
	if k < 2 || n < k || n > 255 {
		return nil, fmt.Errorf("ungültige Parameter (2 ≤ k ≤ n ≤ 255), k=%d n=%d", k, n)
	}
	if len(secret) == 0 {
		return nil, fmt.Errorf("leeres Geheimnis")
	}
	shares := make([][]byte, n)
	for i := range shares {
		shares[i] = make([]byte, len(secret)+1)
		shares[i][0] = byte(i + 1) // x-Koordinate 1..n
	}
	coeff := make([]byte, k-1)
	for bi, sb := range secret {
		if _, err := rand.Read(coeff); err != nil {
			return nil, err
		}
		for i := 0; i < n; i++ {
			x := byte(i + 1)
			// Polynom: y = sb + c1*x + c2*x^2 + … (Horner)
			y := coeff[k-2]
			for c := k - 3; c >= 0; c-- {
				y = gmul(y, x) ^ coeff[c]
			}
			y = gmul(y, x) ^ sb
			shares[i][bi+1] = y
		}
	}
	return shares, nil
}

// CombineSecret stellt das Geheimnis aus mindestens k Teilen wieder her (Lagrange-Interpolation bei x=0).
func CombineSecret(shares [][]byte) ([]byte, error) {
	if len(shares) < 2 {
		return nil, fmt.Errorf("mindestens 2 Teile nötig")
	}
	l := len(shares[0])
	xs := make([]byte, len(shares))
	seen := map[byte]bool{}
	for i, s := range shares {
		if len(s) != l || l < 2 {
			return nil, fmt.Errorf("Teile haben unterschiedliche Länge")
		}
		if s[0] == 0 || seen[s[0]] {
			return nil, fmt.Errorf("ungültiger oder doppelter Teil-Index %d", s[0])
		}
		seen[s[0]] = true
		xs[i] = s[0]
	}
	secret := make([]byte, l-1)
	for bi := 0; bi < l-1; bi++ {
		var acc byte
		for i := range shares {
			// Lagrange-Basis bei x=0
			num, den := byte(1), byte(1)
			for j := range shares {
				if i == j {
					continue
				}
				num = gmul(num, xs[j])
				den = gmul(den, xs[i]^xs[j])
			}
			acc ^= gmul(shares[i][bi+1], gdiv(num, den))
		}
		secret[bi] = acc
	}
	return secret, nil
}
