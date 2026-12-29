package crypt

import (
	"crypto/rand"
	"crypto/sha512"
)

const crypt64 = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// SHA512Crypt bildet den Kennwort-Hash, den Linux in /etc/shadow erwartet ($6$, 5000 Runden), mit zufälligem Salz.
func SHA512Crypt(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	for i := range salt {
		salt[i] = crypt64[salt[i]&63]
	}
	return sha512crypt([]byte(password), salt), nil
}

// sha512crypt folgt der Beschreibung „Unix crypt using SHA-256 and SHA-512“ von Ulrich Drepper.
func sha512crypt(pw, salt []byte) string {
	b := sha512.Sum512(append(append(append([]byte{}, pw...), salt...), pw...))
	repeat := func(sum []byte, n int) []byte {
		out := make([]byte, 0, n+len(sum))
		for len(out) < n {
			out = append(out, sum...)
		}
		return out[:n]
	}
	in := append(append([]byte{}, pw...), salt...)
	in = append(in, repeat(b[:], len(pw))...)
	for n := len(pw); n > 0; n >>= 1 {
		if n&1 != 0 {
			in = append(in, b[:]...)
		} else {
			in = append(in, pw...)
		}
	}
	a := sha512.Sum512(in)

	var pp, ss []byte
	for range pw {
		pp = append(pp, pw...)
	}
	dp := sha512.Sum512(pp)
	p := repeat(dp[:], len(pw))
	for i := 0; i < 16+int(a[0]); i++ {
		ss = append(ss, salt...)
	}
	ds := sha512.Sum512(ss)
	s := repeat(ds[:], len(salt))

	for i := 0; i < 5000; i++ {
		var c []byte
		if i&1 != 0 {
			c = append(c, p...)
		} else {
			c = append(c, a[:]...)
		}
		if i%3 != 0 {
			c = append(c, s...)
		}
		if i%7 != 0 {
			c = append(c, p...)
		}
		if i&1 != 0 {
			c = append(c, a[:]...)
		} else {
			c = append(c, p...)
		}
		a = sha512.Sum512(c)
	}

	out := []byte("$6$" + string(salt) + "$")
	put := func(x, y, z byte, n int) {
		for v := uint32(x)<<16 | uint32(y)<<8 | uint32(z); n > 0; n-- {
			out = append(out, crypt64[v&63])
			v >>= 6
		}
	}
	for i, x := 0, [3]int{0, 21, 42}; i < 21; i++ {
		put(a[x[0]], a[x[1]], a[x[2]], 4)
		x = [3]int{x[1] + 1, x[2] + 1, x[0] + 1}
	}
	put(0, 0, a[63], 2)
	return string(out)
}
