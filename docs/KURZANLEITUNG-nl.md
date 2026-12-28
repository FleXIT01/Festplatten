# Beknopte handleiding: Festplatten-Toolkit (fpt)

🇬🇧 [English guide](GUIDE.md) · 🇦🇹 [Anleitung auf Deutsch](ANLEITUNG.md)

> Deze vertaling is nog niet nagelezen door iemand met Nederlands als moedertaal.
> Verbeteringen zijn welkom: **Info en hulp → Een probleem melden** in het programma, of een issue op GitHub.

fpt is één programma zonder installatie voor Windows, Linux en macOS: schijven veilig wissen (met
certificaat), gegevens herstellen, klonen, back-ups maken en diagnose stellen.

## 1. Downloaden en starten

- **Het eenvoudigst:** download op de [releasepagina](https://github.com/FleXIT01/Festplatten/releases/latest)
  het bestand voor uw systeem.
- **Windows:** download [`fpt-gui-windows-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) en dubbelklik erop.
  Met winget: `winget install FleXIT01.Festplatten-Toolkit`.
  Windows toont „Onbekende uitgever” omdat fpt nog geen betaalde handtekening heeft. De broncode is open en GitHub bouwt het programma daaruit. Download fpt alleen van de officiële pagina en [controleer de download](GUIDE.md#check-your-download) (in het Engels).
- **macOS:** download [`fpt-macos-app.zip`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip), pak uit en open de app (de eerste keer vraagt macOS toestemming in *Systeeminstellingen → Privacy en beveiliging*).
  Met Homebrew: `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten` en dan `brew install fpt`.
- **Linux:** download [`fpt-linux-amd64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) en start `chmod +x fpt-linux-amd64 && ./fpt-linux-amd64 gui`, of installeer het pakket (`apt`, `dnf`, `zypper` – zie de
  [README](../README.en.md#install-with-a-package-manager-from-290)).

De interface opent in een venster. fpt vraagt om beheerdersrechten, omdat het rechtstreeks op de schijven
werkt.

## 2. Taal kiezen

- **Interface:** taalkeuze linksonder in het venster. De keuze wordt onthouden.
- **Tekstmenu** (`fpt menu`): toets **s** → „Sprache · Language · … · Taal …”.
- **Opdrachtregel:** `fpt --lang nl …` of de variabele `FPT_LANG=nl`.
- **Live-systeem:** in het opstartmenu „Weitere Sprachen / Other languages” →
  „Nederlands, US-toetsenbord”.

Bij de eerste start wordt de taal van het systeem automatisch herkend.

## 3. Een schijf veilig wissen

1. **Veilig wissen → Schijf veilig wissen.**
2. Kies de schijf. De systeemschijf is voor de veiligheid geblokkeerd.
3. Laat de methode op **auto** staan: fpt kiest de juiste werkwijze voor het type schijf (harde schijf,
   SSD, NVMe, USB-stick).
4. Controleer het getoonde plan en typ dan het gevraagde bevestigingswoord.
5. Na afloop wordt een **ondertekend certificaat** (PDF, HTML, tekst) gemaakt in de gekozen taal.
   Controleren gaat met `fpt cert verify <bestand>.json`.

## 4. Verwijderde bestanden herstellen

- **Gegevensherstel → Verwijderde bestanden zoeken**: met namen en mappen (NTFS, FAT, exFAT, ext4, XFS,
  btrfs, ZFS, F2FS, HFS+, APFS …).
- **Gegevensherstel → Bestanden zoeken op handtekening**: na het formatteren, of als er niets meer te zien
  is (foto's, video's, documenten …).
- Sla herstelde bestanden altijd op **een andere schijf** op, nooit op de schijf die u onderzoekt.
- Een schijf die tikt of erg traag is: niet meer normaal gebruiken. Maak eerst een kopie met
  `fpt rescue` en werk met die kopie.

## 5. Andere veelvoorkomende taken

| Taak | In de interface |
|---|---|
| Overstappen op een grotere SSD | **Klonen en images → Schijf klonen** |
| Is de schijf nog gezond? | **Diagnose → Gezondheid / SMART** |
| Welk systeem staat er op de schijf? | **Diagnose → Welk besturingssysteem is geïnstalleerd?** |
| Regelmatige back-ups | **Back-up maken** |
| Versleutelde schijf openen (BitLocker, LUKS, VeraCrypt, FileVault) | **Versleuteling → Versleutelde schijf openen** |
| Opstartbare USB-stick met fpt | **USB en opstarten → fpt-livestick maken** |

## 6. Hulp

- **Info en hulp → Een probleem melden** slaat een diagnosepakket op (zonder wachtwoorden of
  bestandsinhoud) dat u bij een issue kunt voegen.
- Volledige documentatie: [Engelse handleiding](GUIDE.md), [Duits handboek](HANDBUCH.md).
