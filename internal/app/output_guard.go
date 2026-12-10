package app

import (
	"os"

	"github.com/flexit01/festplatten/internal/disk"
)

// Ausgabedateien (Berichte, CSV, Zeitachsen, gerettete Dateien) gehen über diese Helfer: liegt das
// Ziel auf einem Laufwerk (Geräteknoten, auch über eine Verknüpfung), gilt die Schreibsperre der
// Rechtestufe (disk.GuardOutput) – genau wie beim Öffnen eines Laufwerks zum Schreiben.

func writeOutput(p string, b []byte, perm os.FileMode) error {
	if err := disk.GuardOutput(p); err != nil {
		return err
	}
	return os.WriteFile(p, b, perm)
}

func createOutput(p string) (*os.File, error) {
	if err := disk.GuardOutput(p); err != nil {
		return nil, err
	}
	return os.Create(p)
}

func openOutput(p string, flag int, perm os.FileMode) (*os.File, error) {
	if err := disk.GuardOutput(p); err != nil {
		return nil, err
	}
	return os.OpenFile(p, flag, perm)
}
