package ui

// frPairs: Übersetzungen der Programmausgaben. Schlüssel = englischer Text (en.go), Wert = Übersetzung.
// Die Übersetzungen stammen vom fpt-Projekt und sind nicht muttersprachlich geprüft – Verbesserungen willkommen.
var frPairs = [...][2]string{
	{"Changes", "Modifications"},
	{"moved", "déplacée"},
	{"Restart the computer now?", "Redémarrer l'ordinateur maintenant ?"},
	{"Power off the computer now?", "Éteindre l'ordinateur maintenant ?"},
	{"Recovery preview", "Aperçu de la récupération"},
	{"New recovery", "Nouvelle récupération"},
	{"Unreadable", "Illisible"},
}

func init() { register("fr", frPairs[:]) }
