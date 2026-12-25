package disk

import "os"

// OpenUncached öffnet eine Datei zum Zurücklesen so, dass die Daten vom Laufwerk kommen und nicht aus dem
// Arbeitsspeicher, in dem sie nach dem Schreiben noch liegen. Gelesen werden muss ab Sektorgrenzen in Puffer von
// AlignedBuf. false: Das Dateisystem kann es nicht zusichern (z. B. Netzlaufwerke).
func OpenUncached(path string) (f *os.File, uncached bool, err error) {
	return openUncached(path)
}
