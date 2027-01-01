# Geprüfte Hardware / Tested hardware

Laufwerke, auf denen jemand `fpt hwtest` ausgeführt und das Ergebnis eingereicht hat – in fpt mit
„Bericht einreichen“ (Oberfläche: *Diagnose → Hardware-Prüfung*, danach *Auf GitHub einreichen*). Die Liste
entsteht automatisch aus den Berichten; jede Zeile verweist auf den vollständigen Bericht.

**Gegenprobe:** Vor der Hardware-Löschung schreibt fpt echte Test-Fotos; danach darf die Dateisuche
an diesen Stellen nichts mehr finden. **Bestätigt** heißt: Der Bericht wurde von Hand gesichtet.
Ohne diesen Vermerk sind es Angaben der Einreichenden. Mitmachen: [So testest du dein Laufwerk](TESTEN.md).

🇬🇧 Drives on which someone ran `fpt hwtest` and submitted the result. The list is generated from the reports; every
row links to the full report. **Counter-check:** before a hardware erase fpt writes real test photos; afterwards the
file search must not find them any more. **Confirmed** means the report was reviewed by hand. Without that mark the
details are as submitted. Take part: [how to test your drive](TESTING.md).

12 Berichte / reports.

| Laufwerk<br>Drive | Größe<br>Size | Anschluss<br>Connection | Hardware-Löschung<br>Hardware erase | Gegenprobe<br>Counter-check | Fehler<br>Errors | fpt | System | Bericht<br>Report |
|---|---|---|---|---|---|---|---|---|
| Crucial CT500MX500SSD1<br><sub>FW M3CR023</sub> | 500 GB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| EMTEC X160 1TB<br><sub>FW SBFM6H.5</sub> | 1 TB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| SAMSUNG MZAL81T0HDLB-00BLL<br><sub>FW 9L2QKXD7</sub> | 1 TB | NVMe | nur lesend geprüft / read-only check | – | 0 | 2.11.0 | linux/amd64 | [#20](https://github.com/FleXIT01/Festplatten/issues/20) |
| SAMSUNG MZAL81T0HDLB-00BLL<br><sub>FW 9L2QKXD7</sub> | 1 TB | NVMe | nur lesend geprüft / read-only check | – | 0 | 2.11.0 | linux/amd64 | [#3](https://github.com/FleXIT01/Festplatten/issues/3) |
| Samsung SSD 860 EVO 500GB<br><sub>FW RVT03B6Q</sub> | 500 GB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| Samsung SSD 860 EVO 500GB<br><sub>FW RVT02B6Q</sub> | 500 GB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| Samsung SSD 870 QVO 1TB<br><sub>FW SVQ01B6Q</sub> | 1 TB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| Samsung SSD 870 QVO 4TB<br><sub>FW SVQ02B6Q</sub> | 4 TB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| SanDisk 3.2Gen1<br><sub>FW </sub> | 123 GB | SCSI/USB · USB USB | ❌ scsi-sanitize-crypto<br>❌ scsi-sanitize-block<br>❌ scsi-sanitize-overwrite | – | 3 | 2.13.1 | linux/amd64 | [#21](https://github.com/FleXIT01/Festplatten/issues/21) |
| SanDisk 32 GB (USB-Stick)<br><sub>FW –</sub> | 32 GB | SCSI (USB) | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| Seagate ST2000LX001-1RG174<br><sub>FW SDM1</sub> | 2 TB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |
| TOSHIBA DT01ACA200<br><sub>FW MX4OABB0</sub> | 2 TB | ATA | nur lesend geprüft / read-only check | – | 0 | 2.4.0 | linux/amd64 | [#1](https://github.com/FleXIT01/Festplatten/issues/1) |

## Reparierte Systeme / Repaired systems

Ergebnisse der Systemreparatur (`fpt sysrepair`, in der Oberfläche *System startet nicht*). Einreichen: nach der Reparatur
*Auf GitHub einreichen*, im Textmenü Punkt 29 → 3. Startet der Rechner danach, im Bericht auf GitHub das Kästchen
antippen, dann steht es auch hier. **Virtuell** heißt: in einer virtuellen Maschine geprüft, nicht auf einem echten Rechner.

🇬🇧 Results of the system repair (`fpt sysrepair`). Submit: after the repair *Submit on GitHub*, in the text menu item 29 → 3.
Once the computer has restarted, tick the box in the report on GitHub and it shows up here. **Virtual** means tested in a
virtual machine, not on a real computer.

| System | Rechner<br>Computer | Ergebnis<br>Result | fpt | Bericht<br>Report |
|---|---|---|---|---|
| Alpine Linux<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · virtuell / virtual | ✅ startet wieder / boots again | 2.18.0 | von Hand eingetragen / added by hand |
| Amazon Linux<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Arch Linux<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Azure Linux<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Debian<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Fedora 45<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Linux Mint<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Manjaro<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| openSUSE Leap 16<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Raspberry Pi OS<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Raspberry Pi 3 · ARM (64 Bit) · virtuell / virtual | ✅ startet wieder / boots again | 2.18.0 | von Hand eingetragen / added by hand |
| Rocky Linux 9<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Ubuntu 24.04<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · BIOS + UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.17.0 | von Hand eingetragen / added by hand |
| Ubuntu 24.04<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Raspberry Pi 3 · ARM (64 Bit) · virtuell / virtual | ✅ startet wieder / boots again | 2.18.0 | von Hand eingetragen / added by hand |
| Ubuntu 24.04<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | ARM (64 Bit) · UEFI · virtuell / virtual | ✅ startet wieder / boots again | 2.18.0 | von Hand eingetragen / added by hand |
| Ubuntu 26.04<br><sub>Kernel, Startarchiv und Startpartition zerstört</sub> | Raspberry Pi 3 · ARM (64 Bit) · virtuell / virtual | ✅ startet wieder / boots again | 2.18.0 | von Hand eingetragen / added by hand |
| Void Linux<br><sub>Kernel, Startarchiv und Startdateien gelöscht</sub> | Intel/AMD (64 Bit) · virtuell / virtual | ✅ startet wieder / boots again | 2.18.0 | von Hand eingetragen / added by hand |
