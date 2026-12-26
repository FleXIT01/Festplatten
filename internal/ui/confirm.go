package ui

import (
	"fmt"
	"os"
	"strings"
)

// confirmWords: Bestätigungswörter in den anderen Sprachen. Im Code steht immer das deutsche Wort. Ohne
// Eintrag (UPDATE, DCO, …) gilt es unverändert. Die Wörter der Oberfläche stehen in web/wizard.js.
var confirmWords = map[string]map[string]string{
	"en": {"LÖSCHEN": "ERASE", "JA": "YES", "KLONEN": "CLONE", "SCHREIBEN": "WRITE", "REINIGEN": "CLEAN"},
	"es": {"LÖSCHEN": "BORRAR", "JA": "SÍ", "KLONEN": "CLONAR", "SCHREIBEN": "ESCRIBIR", "REINIGEN": "LIMPIAR"},
	"fr": {"LÖSCHEN": "EFFACER", "JA": "OUI", "KLONEN": "CLONER", "SCHREIBEN": "ÉCRIRE", "REINIGEN": "NETTOYER"},
	"it": {"LÖSCHEN": "CANCELLA", "JA": "SÌ", "KLONEN": "CLONA", "SCHREIBEN": "SCRIVI", "REINIGEN": "PULISCI"},
	"nl": {"LÖSCHEN": "WISSEN", "JA": "JA", "KLONEN": "KLONEN", "SCHREIBEN": "SCHRIJVEN", "REINIGEN": "REINIGEN"},
	"pl": {"LÖSCHEN": "WYMAŻ", "JA": "TAK", "KLONEN": "KLONUJ", "SCHREIBEN": "ZAPISZ", "REINIGEN": "WYCZYŚĆ"},
}

// ConfirmWord liefert das Bestätigungswort in der eingestellten Sprache.
func ConfirmWord(token string) string {
	if w := confirmWords[Lang][token]; w != "" {
		return w
	}
	return token
}

var foldAccents = strings.NewReplacer("Ä", "A", "Ö", "O", "Ü", "U", "É", "E", "Í", "I", "Ì", "I", "Ś", "S", "Ć", "C", "Ż", "Z")

// confirmed prüft die Eingabe. Es gilt das Wort der eingestellten Sprache und immer auch das deutsche; Zeichen,
// die auf der Tastatur fehlen, dürfen einfach sein (LOSCHEN, LOESCHEN, WYMAZ). Großschreibung bleibt Pflicht.
func confirmed(input, token string) bool {
	input = strings.TrimSpace(input)
	if input == "" {
		return false
	}
	return foldAccents.Replace(input) == foldAccents.Replace(ConfirmWord(token)) ||
		foldAccents.Replace(input) == foldAccents.Replace(token) || input == strings.ReplaceAll(token, "Ö", "OE")
}

// ConfirmDestructive verlangt die Eingabe eines Bestätigungswortes. Die Warnung ist eine feste Vorlage, damit sie
// in jeder Sprache verständlich ist – nie aus Teilen zusammensetzen.
func ConfirmDestructive(token, format string, a ...interface{}) bool {
	return confirm(token, T("Alle Daten auf dem Ziel gehen unwiderruflich verloren!"), Tf(format, a...))
}

// ConfirmRisky ist ConfirmDestructive für Eingriffe, die nicht das ganze Ziel löschen (Tabelle ändern, Sektoren
// auffrischen, Firmware): Wer dort „alle Daten gehen verloren“ liest, glaubt der Warnung beim nächsten Mal nicht mehr.
func ConfirmRisky(token, format string, a ...interface{}) bool {
	return confirm(token, T("Geht dabei etwas schief, können Daten verloren gehen – Wichtiges vorher sichern."), Tf(format, a...))
}

func confirm(token, consequence, what string) bool {
	printRaw("\n%s\n", Red(T("ACHTUNG: ")+what))
	printRaw("%s\n", Red(consequence))
	if AssumeYes {
		if os.Getenv("FPT_GUI") != "" {
			printRaw("%s\n", Green(T("✔ In der Oberfläche bestätigt")))
		} else {
			printRaw("%s\n", Yellow(T("(--yes gesetzt, Bestätigung übersprungen)")))
		}
		return true
	}
	s := ReadLine(fmt.Sprintf(T("Zum Fortfahren %s eintippen: "), Bold(ConfirmWord(token))))
	return confirmed(s, token)
}
