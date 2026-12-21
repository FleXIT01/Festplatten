package ui

// itPairs: Übersetzungen der Programmausgaben. Schlüssel = englischer Text (en.go), Wert = Übersetzung.
// Die Übersetzungen stammen vom fpt-Projekt und sind nicht muttersprachlich geprüft – Verbesserungen willkommen.
var itPairs = [...][2]string{
	{"Changes", "Modifiche"},
	{"moved", "spostata"},
	{"Restart the computer now?", "Riavviare ora il computer?"},
	{"Power off the computer now?", "Spegnere ora il computer?"},
	{"Recovery preview", "Anteprima del recupero"},
	{"New recovery", "Nuovo recupero"},
	{"Unreadable", "Illeggibile"},
}

func init() { register("it", itPairs[:]) }
