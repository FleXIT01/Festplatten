// Package num wandelt Zahlen aus fremden Daten so um, dass damit gefahrlos weitergerechnet werden kann.
package num

import "strconv"

// Cap: größer liefert Len auf 32-Bit-Systemen nichts. Mehr passt dort ohnehin nicht am Stück in den Speicher.
const Cap = 1 << 28

// Len wandelt eine Länge, einen Versatz oder eine Anzahl aus einem Laufwerk oder einer Datei in int um. int(v) wäre auf
// 32-Bit-Systemen ab 2 GiB negativ, und a+b liefe schon früher über: Die Prüfung gegen die Pufferlänge ginge dann durch und
// fpt stürzte ab. Mit Len dürfen bis zu sieben Werte addiert oder einer mit höchstens 7 malgenommen werden; bei mehr die
// Anzahl zuerst begrenzen oder durch die Eintragsgröße teilen.
func Len(v uint32) int { return capped(v, strconv.IntSize) }

func capped(v uint32, bits int) int {
	if bits == 32 && v > Cap {
		return Cap
	}
	return int(v)
}
