package app

import (
	"fmt"
	"strings"

	"github.com/flexit01/festplatten/internal/cert"
	"github.com/flexit01/festplatten/internal/ui"
)

// techniqueFor benennt ein Löschverfahren mit den Begriffen von IEEE 2883 (Overwrite, Block Erase,
// Cryptographic Erase). "" für Software-Überschreiben übernimmt der Aufrufer.
func techniqueFor(method string) string {
	switch {
	case method == "trim":
		return ""
	case strings.Contains(method, "crypto"):
		return "Cryptographic Erase (Firmware)"
	case strings.Contains(method, "sanitize-block"):
		return "Block Erase (Firmware)"
	case strings.Contains(method, "sanitize-overwrite"):
		return "Overwrite (Firmware-Sanitize)"
	case method == "nvme-format-erase":
		return "User Data Erase (NVMe Format)"
	case method == "ata-enhanced-erase":
		return "Enhanced Security Erase (ATA)"
	case method == "ata-secure-erase":
		return "Security Erase (ATA)"
	}
	return ui.N("Overwrite (alle adressierbaren Sektoren)")
}

// levelOf liest die Stufe aus einer Klassenangabe wie „Purge“, „Clear (bei Festplatten …)“ oder
// „Purge (HDD) / Clear“. Mehrdeutige oder fehlende Angaben ergeben keine Stufe – lieber zu wenig behaupten.
func levelOf(class string) string {
	class = strings.TrimSpace(class)
	switch {
	case strings.Contains(class, "/") || strings.HasPrefix(class, "–") || strings.Contains(class, "kein Nachweis"):
		return ""
	case strings.HasPrefix(class, "Purge"):
		return "Purge"
	case strings.HasPrefix(class, "Clear"):
		return "Clear"
	}
	return ""
}

// sanitizeCompliance: Einstufung einer Laufwerkslöschung. method ist die ID des ausgeführten Firmware-
// Verfahrens ("" = Software-Überschreiben), class die Stufe laut Verfahrensliste bzw. Löschplan.
func sanitizeCompliance(method, class string) *cert.Compliance {
	c := &cert.Compliance{Level: levelOf(class), Technique: techniqueFor(method), NIST: cert.NISTRef, IEEE: cert.IEEERef}
	switch {
	case method == "trim":
		c.IEEE = ""
		c.Note = ui.N("TRIM gibt Blöcke nur frei – kein Löschverfahren nach NIST SP 800-88 oder IEEE 2883")
	case c.Level == "" && strings.Contains(class, "/"):
		c.Note = fmt.Sprintf(ui.N("Stufe hängt vom Laufwerk ab (%s) – hier nicht belegt"), class)
	case c.Level == "Clear" && method == "":
		c.Note = ui.N("Clear erfasst nur adressierbare Sektoren – bei Flash-Speicher bleiben Reserve- und Over-Provisioning-Bereiche unberührt")
	}
	return c
}

// partialCompliance: Eine Teillöschung ist keine Löschung des Datenträgers – sie wird nicht eingestuft.
func partialCompliance() *cert.Compliance {
	return &cert.Compliance{NIST: cert.NISTRef, Technique: techniqueFor(""),
		Note: "Teillöschung (Bereich/Partition) – der Datenträger als Ganzes ist nicht eingestuft"}
}

// cryptoEraseCompliance: Software-Verschlüsselung (LUKS, BitLocker, VeraCrypt), Schlüsselbereiche vernichtet.
// NIST SP 800-88 Rev. 2 behandelt die kryptografische Löschung selbst; IEEE 2883 deckt sie nur für
// selbstverschlüsselnde Laufwerke (Firmware) ab.
func cryptoEraseCompliance(ok bool) *cert.Compliance {
	c := &cert.Compliance{Technique: "Cryptographic Erase (Software-Verschlüsselung)", NIST: cert.NISTRef,
		Note: "nur wirksam, wenn keine Kopie des Schlüssels existiert (Wiederherstellungsschlüssel, Kopfbereichs-Sicherung, Schlüsselverwaltung)"}
	if ok {
		c.Level = "Purge"
	}
	return c
}

// destroyCompliance: physische Vernichtung. IEEE 2883 erkennt Zerkleinern/Schreddern moderner HDD/SSD
// nicht als „Destruct“ an – deshalb keine IEEE-Einstufung, sondern der Hinweis auf eine vorherige Purge-Löschung.
func destroyCompliance(withPurgeCert bool) *cert.Compliance {
	c := &cert.Compliance{Level: "Destroy", Technique: "physische Vernichtung", NIST: cert.NISTRef,
		Note: "IEEE 2883-2022 erkennt Schreddern/Zerkleinern moderner HDD/SSD allein nicht als „Destruct“ an – vorher mit Purge löschen und das Löschzertifikat beilegen (--wipe-cert)"}
	if withPurgeCert {
		c.Note = "vorherige Purge-Löschung per Zertifikat belegt (siehe „Vorherige Löschung“)"
	}
	return c
}
