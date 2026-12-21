package ui

// nlPairs: Übersetzungen der Programmausgaben. Schlüssel = englischer Text (en.go), Wert = Übersetzung.
// Die Übersetzungen stammen vom fpt-Projekt und sind nicht muttersprachlich geprüft – Verbesserungen willkommen.
var nlPairs = [...][2]string{
	{"Changes", "Wijzigingen"},
	{"moved", "verplaatst"},
	{"Restart the computer now?", "De computer nu herstarten?"},
	{"Power off the computer now?", "De computer nu uitschakelen?"},
	{"Recovery preview", "Voorbeeld van de redding"},
	{"New recovery", "Nieuwe redding"},
	{"Unreadable", "Onleesbaar"},
}

func init() { register("nl", nlPairs[:]) }
