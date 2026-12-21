package ui

// esPairs: Übersetzungen der Programmausgaben. Schlüssel = englischer Text (en.go), Wert = Übersetzung.
// Die Übersetzungen stammen vom fpt-Projekt und sind nicht muttersprachlich geprüft – Verbesserungen willkommen.
var esPairs = [...][2]string{
	{"Changes", "Cambios"},
	{"moved", "movida"},
	{"Restart the computer now?", "¿Reiniciar el equipo ahora?"},
	{"Power off the computer now?", "¿Apagar el equipo ahora?"},
	{"Recovery preview", "Vista previa del rescate"},
	{"New recovery", "Nuevo rescate"},
	{"Unreadable", "Ilegible"},
}

func init() { register("es", esPairs[:]) }
