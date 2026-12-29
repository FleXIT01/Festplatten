package carve

// Auswahl der Dateitypen und Ablage nach Gruppen. Manche Signaturen stehen für ganz verschiedene Dateien: Hinter „ftyp“
// steckt ein Video, ein Lied (M4A) oder ein Foto (HEIC). Entscheidend ist, was die Datei wirklich ist.

// extGroup: Gruppe der Endungen, die nicht zur Gruppe ihrer Signatur gehören.
var extGroup = map[string]string{
	"m4a": "Audio", "m4b": "Audio", "wav": "Audio", "wma": "Audio", "mka": "Audio", "ogv": "Video",
	"heic": "Bilder", "avif": "Bilder", "webp": "Bilder", "cr3": "Bilder", "gpx": "Daten", "kml": "Daten",
}

func groupOf(ext, group string) string {
	if g := extGroup[ext]; g != "" {
		return g
	}
	return group
}

// extCarrier: Endungen, die unter der Signatur eines anderen Formats gefunden werden.
var extCarrier = map[string]string{
	"wav": "riff", "avi": "riff", "webp": "riff", "m4a": "mp4", "m4b": "mp4", "m4v": "mp4", "3gp": "mp4", "cr3": "mp4", "avif": "mp4",
	"webm": "mkv", "mka": "mkv", "wma": "wmv", "asf": "wmv", "opus": "ogg", "oga": "ogg", "ogv": "ogg", "spx": "ogg", "eac3": "ac3",
	"aiff": "aif", "docx": "zip", "xlsx": "zip", "pptx": "zip", "odt": "zip", "ods": "zip", "odp": "zip", "epub": "zip", "jar": "zip",
	"apk": "zip", "tiff": "tif", "htm": "html", "gpx": "svg", "kml": "svg", "vob": "mpg", "m2ts": "mts",
}

var groupNames = map[string]string{"bilder": "Bilder", "video": "Video", "audio": "Audio", "dokumente": "Dokumente"}

// FormatByExt wählt Formate per Endung oder Gruppe.
func FormatByExt(sel []string) []Format {
	if len(sel) == 0 {
		return Formats
	}
	groups := map[string]bool{}
	for _, s := range sel {
		if g := groupNames[s]; g != "" {
			groups[g] = true
		} else {
			for _, f := range Formats {
				if s == f.Group {
					groups[s] = true
				}
			}
		}
	}
	var out []Format
	for _, f := range Formats {
		if wholeFormat(&f, sel) {
			out = append(out, f)
		} else if len(groups) > 0 && carriesGroup(&f, groups) {
			out = append(out, onlyGroups(f, groups))
		}
	}
	return out
}

func wholeFormat(f *Format, sel []string) bool {
	for _, s := range sel {
		if s == f.Ext || extCarrier[s] == f.Ext || (s == "office" && (f.Ext == "zip" || f.Ext == "doc")) ||
			(s == "jpeg" && f.Ext == "jpg") || (s == "mov" && f.Ext == "mp4") || (s == "heic" && f.Ext == "mp4") ||
			(s == "raw" && rawCarrier[f.Ext]) || (rawExt[s] && (f.Ext == "tif" || f.Ext == s)) || (oleExt[s] && f.Ext == "doc") {
			return true
		}
	}
	return false
}

func carriesGroup(f *Format, groups map[string]bool) bool {
	if groups[f.Group] {
		return true
	}
	for ext, g := range extGroup {
		if groups[g] && (ext == "heic" && f.Ext == "mp4" || extCarrier[ext] == f.Ext) {
			return true
		}
	}
	return false
}

// onlyGroups lässt nur Funde der gewählten Gruppen durch: Wer Musik sucht, will nicht alle Videos dazu.
func onlyGroups(f Format, groups map[string]bool) Format {
	length, group, own := f.Length, f.Group, f.Ext
	f.Length = func(r Reader, off, max int64) (int64, string) {
		l, kind := length(r, off, max)
		ext := kind
		if ext == "" {
			ext = own
		}
		if !groups[groupOf(ext, group)] {
			return 0, ""
		}
		return l, kind
	}
	return f
}
