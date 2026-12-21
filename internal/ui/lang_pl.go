package ui

// plPairs: Übersetzungen der Programmausgaben. Schlüssel = englischer Text (en.go), Wert = Übersetzung.
// Die Übersetzungen stammen vom fpt-Projekt und sind nicht muttersprachlich geprüft – Verbesserungen willkommen.
var plPairs = [...][2]string{
	{"Changes", "Zmiany"},
	{"moved", "przeniesiona"},
	{"Restart the computer now?", "Uruchomić teraz ponownie komputer?"},
	{"Power off the computer now?", "Wyłączyć teraz komputer?"},
	{"Recovery preview", "Podgląd ratowania"},
	{"New recovery", "Nowe ratowanie"},
	{"Unreadable", "Nieczytelne"},
}

func init() { register("pl", plPairs[:]) }
