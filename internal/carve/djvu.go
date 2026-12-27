package carve

// DjVu (eingescannte Bücher): „AT&T“, dann ein FORM-Abschnitt mit seiner Länge.

// djvuLen: Länge = 4 („AT&T“) + 8 (FORM und Länge) + Inhalt.
func djvuLen(r Reader, off, max int64) (int64, string) {
	h := rd(r, off, 16)
	if len(h) < 16 || string(h[:8]) != "AT&TFORM" {
		return 0, ""
	}
	switch string(h[12:16]) {
	case "DJVU", "DJVM", "DJVI", "THUM": // eine Seite, mehrere Seiten, gemeinsame Teile, Vorschaubilder
	default:
		return 0, ""
	}
	l := 12 + be32(h, 8)
	if l < 20 || l > max {
		return 0, ""
	}
	return l, "djvu"
}
