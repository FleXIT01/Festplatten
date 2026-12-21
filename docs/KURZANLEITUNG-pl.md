# Krótka instrukcja: Festplatten-Toolkit (fpt)

🇬🇧 [English guide](GUIDE.md) · 🇦🇹 [Anleitung auf Deutsch](ANLEITUNG.md)

> To tłumaczenie nie zostało jeszcze sprawdzone przez osobę, dla której polski jest językiem ojczystym.
> Poprawki są mile widziane: **Informacje i pomoc → Zgłoś problem** w programie albo zgłoszenie na GitHubie.

fpt to jeden program bez instalacji dla systemów Windows, Linux i macOS: bezpieczne kasowanie dysków
(z certyfikatem), odzyskiwanie danych, klonowanie, kopie zapasowe i diagnostyka.

## 1. Pobieranie i uruchamianie

- **Najprościej:** na [stronie wydań](https://github.com/FleXIT01/Festplatten/releases/latest) pobierz
  plik dla swojego systemu albo cały folder (**Code → Download ZIP**).
- **Windows:** kliknij dwukrotnie `Starten-Windows.cmd` (lub `Programm\Windows\Festplatten-Toolkit.exe`).
  Przez winget: `winget install FleXIT01.Festplatten-Toolkit`.
- **macOS:** otwórz `Programm/Mac/Festplatten-Toolkit.app` (przy pierwszym uruchomieniu: prawy klik → Otwórz).
  Przez Homebrew: `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten`, potem `brew install fpt`.
- **Linux:** kliknij dwukrotnie `Starten-Linux.sh` albo zainstaluj pakiet (`apt`, `dnf`, `zypper` – zob.
  [README](../README.en.md#install-with-a-package-manager-from-290)).

Interfejs otwiera się w oknie. fpt prosi o uprawnienia administratora, ponieważ pracuje bezpośrednio na
dyskach.

## 2. Wybór języka

- **Interfejs:** lista języków w lewym dolnym rogu okna. Wybór jest zapamiętywany.
- **Menu tekstowe** (`fpt menu`): klawisz **s** → „Sprache · Language · … · Język”.
- **Wiersz poleceń:** `fpt --lang pl …` albo zmienna `FPT_LANG=pl`.
- **System Live:** w menu startowym „Weitere Sprachen / Other languages” →
  „Polski, klawiatura polska”.

Przy pierwszym uruchomieniu język systemu jest rozpoznawany automatycznie.

## 3. Bezpieczne wymazanie dysku

1. **Bezpieczne kasowanie → Bezpiecznie wymaż dysk.**
2. Wybierz dysk. Dysk systemowy jest dla bezpieczeństwa zablokowany.
3. Pozostaw metodę **auto**: fpt dobiera właściwą procedurę do rodzaju dysku (dysk twardy, SSD, NVMe,
   pendrive).
4. Sprawdź wyświetlony plan, a następnie wpisz wymagane słowo potwierdzające.
5. Na koniec powstaje **podpisany certyfikat** (PDF, HTML, tekst) w wybranym języku.
   Można go sprawdzić poleceniem `fpt cert verify <plik>.json`.

## 4. Odzyskiwanie usuniętych plików

- **Odzyskiwanie danych → Znajdź usunięte pliki**: z nazwami i folderami (NTFS, FAT, exFAT, ext4, XFS,
  btrfs, ZFS, F2FS, HFS+, APFS …).
- **Odzyskiwanie danych → Szukaj plików po sygnaturze**: po sformatowaniu albo gdy nic już nie widać
  (zdjęcia, filmy, dokumenty …).
- Odzyskane pliki zapisuj zawsze **na innym dysku**, nigdy na tym, który jest badany.
- Dysk, który stuka albo działa bardzo wolno: nie używaj go dalej normalnie. Najpierw zrób kopię
  poleceniem `fpt rescue` i pracuj na kopii.

## 5. Inne częste zadania

| Zadanie | W interfejsie |
|---|---|
| Przejście na większy SSD | **Klonowanie i obrazy → Klonuj dysk** |
| Czy dysk jest jeszcze sprawny? | **Diagnostyka → Kondycja / SMART** |
| Jaki system jest na dysku? | **Diagnostyka → Jaki system operacyjny jest zainstalowany?** |
| Regularne kopie zapasowe | **Kopia zapasowa** |
| Otwarcie zaszyfrowanego dysku (BitLocker, LUKS, VeraCrypt, FileVault) | **Szyfrowanie → Odszyfruj** |
| Startowy pendrive z fpt | **USB i rozruch → Utwórz pendrive fpt Live** |

## 6. Pomoc

- **Informacje i pomoc → Zgłoś problem** zapisuje pakiet diagnostyczny (bez haseł i zawartości plików),
  który można dołączyć do zgłoszenia.
- Pełna dokumentacja: [instrukcja po angielsku](GUIDE.md), [podręcznik po niemiecku](HANDBUCH.md).
