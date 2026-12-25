// Package cp850 übersetzt die westeuropäische DOS-Kodierung, in der Windows kurze Namen auf FAT und in ZIP ablegt.
package cp850

// high: Zeichen 0x80–0xFF.
var high = []rune("ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜø£Ø×ƒáíóúñÑªº¿®¬½¼¡«»░▒▓│┤ÁÂÀ©╣║╗╝¢¥┐└┴┬├─┼ãÃ╚╔╩╦╠═╬¤ðÐÊËÈıÍÎÏ┘┌█▄¦Ì▀ÓßÔÒõÕµþÞÚÛÙýÝ¯´\u00ad±‗¾¶§÷¸°¨·¹³²■\u00a0")

// String liest DOS-Text.
func String(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		if r[i] = rune(c); c >= 0x80 {
			r[i] = high[c-0x80]
		}
	}
	return string(r)
}

// Byte liefert das DOS-Zeichen für r.
func Byte(r rune) (byte, bool) {
	if r < 0x80 {
		return byte(r), true
	}
	for i, h := range high {
		if h == r {
			return byte(0x80 + i), true
		}
	}
	return 0, false
}
