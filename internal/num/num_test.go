package num

import (
	"math"
	"strconv"
	"testing"
)

func TestCapped(t *testing.T) {
	for _, c := range []struct {
		v    uint32
		bits int
		want int64
	}{{0, 32, 0}, {Cap, 32, Cap}, {Cap + 1, 32, Cap}, {math.MaxUint32, 32, Cap}, {Cap + 1, 64, Cap + 1}, {math.MaxInt32, 64, math.MaxInt32}} {
		if got := int64(capped(c.v, c.bits)); got != c.want {
			t.Errorf("%d mit %d Bit: %d, erwartet %d", c.v, c.bits, got, c.want)
		}
	}
	if n := Len(math.MaxUint32); n < 0 || strconv.IntSize == 32 && int32(n)*7 < 0 {
		t.Errorf("Len(MaxUint32) = %d", n)
	}
}
