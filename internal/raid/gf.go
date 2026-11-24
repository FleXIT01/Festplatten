package raid

// Galois-Feld GF(2^8) mit Polynom 0x11D (wie Linux-md RAID 6).
var gfExp [512]byte
var gfLog [256]int

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[gfLog[a]+gfLog[b]]
}

func gfInv(a byte) byte {
	if a == 0 {
		return 0
	}
	return gfExp[255-gfLog[a]]
}

// gfPow liefert g^n mit Generator g = 2.
func gfPow(n int) byte {
	n %= 255
	if n < 0 {
		n += 255
	}
	return gfExp[n]
}

// mulSlice: dst ^= c * src
func mulXor(dst, src []byte, c byte) {
	if c == 0 {
		return
	}
	if c == 1 {
		for i := range dst {
			dst[i] ^= src[i]
		}
		return
	}
	lc := gfLog[c]
	for i, s := range src {
		if s != 0 {
			dst[i] ^= gfExp[gfLog[s]+lc]
		}
	}
}

func mulInPlace(b []byte, c byte) {
	lc := gfLog[c]
	for i, s := range b {
		if s != 0 {
			b[i] = gfExp[gfLog[s]+lc]
		}
	}
}
