package app

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
)

// ErrOtherDrive: Unter dem Gerätepfad steckt nicht mehr das Laufwerk, das angezeigt und bestätigt wurde
// (umgesteckt, Wechselrahmen getauscht, Gerätenamen neu vergeben). Es wird nichts geschrieben.
var ErrOtherDrive = errors.New("anderes Laufwerk als bestätigt")

// expectEnv trägt die in der Oberfläche bestätigte Identität eines Ziels in den Auftrag:
// „PFAD=SERIENNUMMER:GRÖSSE“ (Größe in Byte). Auf der Befehlszeile: --expect PFAD=SERIENNUMMER:GRÖSSE.
const expectEnv = "FPT_EXPECT"

// driveID ist die Identität eines Laufwerks, wie fpt sie vor dem Schreiben vergleicht.
type driveID struct {
	Serial string
	Size   int64
}

// parseExpect liest „PFAD=SERIENNUMMER:GRÖSSE“. Seriennummern dürfen Doppelpunkte enthalten (die Größe
// steht nach dem letzten); eine leere Seriennummer bedeutet „Laufwerk meldet keine“.
func parseExpect(s string) (path string, id driveID, err error) {
	eq := strings.Index(s, "=")
	colon := strings.LastIndex(s, ":")
	if eq <= 0 || colon < eq {
		return "", driveID{}, fmt.Errorf("--expect erwartet PFAD=SERIENNUMMER:GRÖSSE, nicht %q", s)
	}
	size, err := strconv.ParseInt(s[colon+1:], 10, 64)
	if err != nil || size < 0 {
		return "", driveID{}, fmt.Errorf("--expect: Größe %q ist keine Byte-Zahl", s[colon+1:])
	}
	return s[:eq], driveID{Serial: strings.TrimSpace(s[eq+1 : colon]), Size: size}, nil
}

// currentID ermittelt die Identität so, wie die Laufwerksliste sie zeigt (dieselbe Quelle wie bei der Anzeige
// vor der Bestätigung – sonst meldeten USB-Brücken mit abweichender Seriennummer fälschlich ein anderes Laufwerk).
func currentID(path string) driveID {
	if simEnabled(path) {
		_, inf := openSim(path)
		return driveID{Serial: inf.Serial, Size: inf.Size}
	}
	inf := disk.InfoFor(path)
	return driveID{Serial: strings.TrimSpace(inf.Serial), Size: inf.Size}
}

func sameSerial(a, b string) bool {
	norm := func(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), "")) }
	return norm(a) == norm(b)
}

// differs beschreibt den Unterschied zwischen bestätigter und aktueller Identität ("" = gleich).
func (want driveID) differs(got driveID) string {
	switch {
	case want.Serial != "" && got.Serial == "":
		return fmt.Sprintf("Seriennummer %s nicht mehr lesbar", want.Serial)
	case want.Serial != "" && !sameSerial(want.Serial, got.Serial):
		return fmt.Sprintf("Seriennummer jetzt %s statt %s", got.Serial, want.Serial)
	case want.Serial == "" && got.Serial != "":
		return fmt.Sprintf("Laufwerk meldet jetzt Seriennummer %s, bestätigt war eines ohne", got.Serial)
	case want.Size > 0 && got.Size > 0 && want.Size != got.Size:
		return fmt.Sprintf("Größe jetzt %d statt %d Byte", got.Size, want.Size)
	}
	return ""
}

// ensureSameDrive prüft unmittelbar vor dem ersten Schreibzugriff, ob unter path noch das Laufwerk steckt,
// das angezeigt (shown) bzw. in der Oberfläche bestätigt (FPT_EXPECT) wurde. Verglichen wird mit derselben
// Quelle wie bei der Anzeige (Laufwerksliste), nicht mit der Größe des Geräte-Handles – die weicht je nach
// System um Geometrie-Rundungen ab. Bei Image-Dateien (d.IsFile) entfällt die Prüfung.
func ensureSameDrive(path string, d disk.Device, shown *disk.Info) error {
	if path == "" || (!simEnabled(path) && !disk.IsDeviceTarget(path)) || (d != nil && d.IsFile()) {
		return nil
	}
	var got *driveID
	now := func() driveID {
		if got == nil {
			id := currentID(path)
			got = &id
		}
		return *got
	}
	if e := os.Getenv(expectEnv); e != "" {
		p, want, err := parseExpect(e)
		if err != nil {
			return err
		}
		if samePath(p, path) {
			if diff := want.differs(now()); diff != "" {
				return fmt.Errorf("%w: %s – %s. Es wurde nichts geschrieben; Laufwerk neu auswählen", ErrOtherDrive, path, diff)
			}
		}
	}
	if shown != nil {
		want := driveID{Serial: strings.TrimSpace(shown.Serial), Size: shown.Size}
		if diff := want.differs(now()); diff != "" {
			return fmt.Errorf("%w: %s – %s. Es wurde nichts geschrieben; Laufwerk neu auswählen", ErrOtherDrive, path, diff)
		}
	}
	return nil
}

func samePath(a, b string) bool {
	return a == b || disk.ResolvePath(a) == disk.ResolvePath(b)
}
