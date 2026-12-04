// Package barcode erzeugt Strichcodes nach Code 128 (ISO/IEC 15417) – der Standard für Inventar- und
// Seriennummern, lesbar mit jedem Handscanner.
package barcode

import (
	"fmt"
	"strings"
)

// Breiten (Strich, Lücke, Strich, …) der 107 Code-128-Zeichen; 103–105 sind Start A/B/C, 106 Stopp.
var patterns = [107]string{
	"212222", "222122", "222221", "121223", "121322", "131222", "122213", "122312", "132212", "221213",
	"221312", "231212", "112232", "122132", "122231", "113222", "123122", "123221", "223211", "221132",
	"221231", "213212", "223112", "312131", "311222", "321122", "321221", "312212", "322112", "322211",
	"212123", "212321", "232121", "111323", "131123", "131321", "112313", "132113", "132311", "211313",
	"231113", "231311", "112133", "112331", "132131", "113123", "113321", "133121", "313121", "211331",
	"231131", "213113", "213311", "213131", "311123", "311321", "331121", "312113", "312311", "332111",
	"314111", "221411", "431111", "111224", "111422", "121124", "121421", "141122", "141221", "112214",
	"112412", "122114", "122411", "142112", "142211", "241211", "221114", "413111", "241112", "134111",
	"111242", "121142", "121241", "114212", "124112", "124211", "411212", "421112", "421211", "212141",
	"214121", "412121", "111143", "111341", "131141", "114113", "114311", "411113", "411311", "113141",
	"114131", "311141", "411131", "211412", "211214", "211232", "2331112",
}

const (
	codeC  = 99
	codeB  = 100
	startB = 104
	startC = 105
	stop   = 106
	// Quiet ist die Ruhezone links und rechts in Modulen (mindestens 10 nach Norm).
	Quiet = 10
)

func digitRun(s string, i int) int {
	n := 0
	for i+n < len(s) && s[i+n] >= '0' && s[i+n] <= '9' {
		n++
	}
	return n
}

// Code128 kodiert s (druckbares ASCII) und liefert die Module ohne Ruhezone: true = Strich.
// Ziffernfolgen werden platzsparend paarweise (Zeichensatz C) kodiert.
func Code128(s string) ([]bool, error) {
	if s == "" {
		return nil, fmt.Errorf("leerer Text")
	}
	if len(s) > 80 {
		return nil, fmt.Errorf("Text zu lang für einen Strichcode")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 32 || s[i] > 126 {
			return nil, fmt.Errorf("Zeichen %q ist in Code 128 (ASCII) nicht darstellbar", strings.ToValidUTF8(s[i:i+1], "?"))
		}
	}
	var vals []int
	set := byte('B')
	if r := digitRun(s, 0); (r >= 4 && r%2 == 0) || r == len(s) && r >= 2 && r%2 == 0 {
		vals, set = append(vals, startC), 'C'
	} else {
		vals = append(vals, startB)
	}
	for i := 0; i < len(s); {
		r := digitRun(s, i)
		if set == 'C' {
			if r >= 2 {
				vals = append(vals, int(s[i]-'0')*10+int(s[i+1]-'0'))
				i += 2
				continue
			}
			vals, set = append(vals, codeB), 'B'
		}
		// nach C wechseln lohnt ab 6 Ziffern mittendrin bzw. 4 am Ende
		if r >= 6 || (r >= 4 && i+r == len(s)) {
			if r%2 == 1 { // ungerade: erste Ziffer noch in B
				vals = append(vals, int(s[i])-32)
				i++
			}
			vals, set = append(vals, codeC), 'C'
			continue
		}
		vals = append(vals, int(s[i])-32)
		i++
	}
	sum := vals[0]
	for i := 1; i < len(vals); i++ {
		sum += i * vals[i]
	}
	vals = append(vals, sum%103, stop)
	var mods []bool
	for _, v := range vals {
		bar := true
		for _, w := range patterns[v] {
			for k := 0; k < int(w-'0'); k++ {
				mods = append(mods, bar)
			}
			bar = !bar
		}
	}
	return mods, nil
}

// SVG liefert den Strichcode als SVG (mit Ruhezone), modW Modulbreite, h Höhe in Benutzereinheiten.
func SVG(mods []bool, modW, h float64) string {
	w := float64(len(mods)+2*Quiet) * modW
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g" width="%g" height="%g" preserveAspectRatio="none" shape-rendering="crispEdges"><rect width="100%%" height="100%%" fill="#fff"/><path fill="#000" d="`, w, h, w, h)
	for _, r := range Runs(mods) {
		fmt.Fprintf(&b, "M%g 0h%gv%gh-%gz", float64(r[0]+Quiet)*modW, float64(r[1])*modW, h, float64(r[1])*modW)
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

// Runs fasst die Striche zu (Anfang, Breite) in Modulen zusammen.
func Runs(mods []bool) [][2]int {
	var out [][2]int
	for i := 0; i < len(mods); {
		if !mods[i] {
			i++
			continue
		}
		j := i
		for j < len(mods) && mods[j] {
			j++
		}
		out = append(out, [2]int{i, j - i})
		i = j
	}
	return out
}
