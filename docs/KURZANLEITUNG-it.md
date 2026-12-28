# Guida rapida: Festplatten-Toolkit (fpt)

🇬🇧 [English guide](GUIDE.md) · 🇦🇹 [Anleitung auf Deutsch](ANLEITUNG.md)

> Questa traduzione non è ancora stata rivista da un madrelingua italiano.
> Le correzioni sono benvenute: **Info e aiuto → Segnala un problema** nel programma, oppure una
> segnalazione su GitHub.

fpt è un unico programma, senza installazione, per Windows, Linux e macOS: cancellare unità in modo sicuro
(con certificato), recuperare dati, clonare, fare backup e diagnosi.

## 1. Scaricare e avviare

- **Il modo più semplice:** dalla [pagina delle versioni](https://github.com/FleXIT01/Festplatten/releases/latest)
  scaricate il file per il vostro sistema.
- **Windows:** scaricate [`fpt-gui-windows-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) e fate doppio clic.
  Con winget: `winget install FleXIT01.Festplatten-Toolkit`.
  Windows mostra «Autore sconosciuto» perché fpt non ha ancora una firma a pagamento. Il codice sorgente è aperto e GitHub costruisce il programma da quello. Scaricate fpt solo dalla pagina ufficiale e [controllate il download](GUIDE.md#check-your-download) (in inglese).
- **macOS:** scaricate [`fpt-macos-app.zip`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip), estraete e aprite l'app (al primo avvio macOS chiede conferma in *Impostazioni di Sistema → Privacy e sicurezza*).
  Con Homebrew: `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten` e poi `brew install fpt`.
- **Linux:** scaricate [`fpt-linux-amd64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) e avviate `chmod +x fpt-linux-amd64 && ./fpt-linux-amd64 gui`, oppure installate il pacchetto (`apt`, `dnf`, `zypper` – vedi
  [README](../README.en.md#install-with-a-package-manager-from-290)).

L'interfaccia si apre in una finestra. fpt chiede i diritti di amministratore perché accede direttamente
alle unità.

## 2. Scegliere la lingua

- **Interfaccia:** elenco delle lingue in basso a sinistra nella finestra. La scelta viene ricordata.
- **Menu testuale** (`fpt menu`): tasto **s** → «Sprache · Language · Langue · Lingua …».
- **Riga di comando:** `fpt --lang it …` oppure la variabile `FPT_LANG=it`.
- **Sistema Live:** nel menu di avvio «Weitere Sprachen / Other languages» →
  «Italiano, tastiera italiana».

Al primo avvio la lingua del sistema viene riconosciuta automaticamente.

## 3. Cancellare un'unità in modo sicuro

1. **Cancellazione sicura → Cancella un'unità in modo sicuro.**
2. Scegliete l'unità. L'unità di sistema è bloccata per sicurezza.
3. Lasciate il metodo **auto**: fpt sceglie la procedura adatta al tipo di unità (disco rigido, SSD, NVMe,
   chiavetta USB).
4. Controllate il piano mostrato, poi digitate la parola di conferma richiesta.
5. Alla fine viene creato un **certificato firmato** (PDF, HTML, testo) nella lingua scelta.
   Si verifica con `fpt cert verify <file>.json`.

## 4. Recuperare file eliminati

- **Recupero dati → Trova file eliminati**: con nomi e cartelle (NTFS, FAT, exFAT, ext4, XFS, btrfs, ZFS,
  F2FS, HFS+, APFS …).
- **Recupero dati → Trova file per firma**: dopo una formattazione, o se non si vede più nulla (foto, video,
  documenti …).
- Salvate sempre i file recuperati **su un'altra unità**, mai su quella che state analizzando.
- Un disco che fa rumori o è molto lento: non usatelo più normalmente. Fate prima una copia con
  `fpt rescue` e lavorate sulla copia.

## 5. Altre operazioni frequenti

| Operazione | Nell'interfaccia |
|---|---|
| Passare a un SSD più grande | **Clonazione e immagini → Clona unità** |
| L'unità è ancora in buona salute? | **Diagnostica → Salute / SMART** |
| Quale sistema c'è sull'unità? | **Diagnostica → Quale sistema operativo è installato?** |
| Backup regolari | **Backup** |
| Aprire un'unità crittografata (BitLocker, LUKS, VeraCrypt, FileVault) | **Crittografia → Aprire un’unità cifrata** |
| Chiavetta USB avviabile con fpt | **USB e avvio → Crea chiavetta fpt Live** |

## 6. Aiuto

- **Info e aiuto → Segnala un problema** salva un pacchetto di diagnosi (senza password né contenuto dei
  file) da allegare a una segnalazione.
- Documentazione completa: [guida in inglese](GUIDE.md), [manuale in tedesco](HANDBUCH.md).
