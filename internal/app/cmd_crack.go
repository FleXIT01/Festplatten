package app

import (
	"bufio"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fde"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "crack", aliases: []string{"kennwort-suchen", "recover-password"}, group: "Datenrettung",
		short: "Vergessenes Kennwort EIGENER verschlüsselter Laufwerke suchen (LUKS, BitLocker, VeraCrypt) – Wörterbuch + Regeln",
		usage: `crack GERÄT[#PARTITION] [--wordlist DATEI] [--mask ...] [--rules] [--jobs N] [--veracrypt [--hidden|--system]]
       Probiert Kennwörter aus einer Wortliste (mit optionalen Regeln) oder einer Maske durch. Nur für
       eigene Laufwerke bzw. mit Erlaubnis des Besitzers. Es gibt keine Hintertür: starke, zufällige
       Kennwörter bleiben praktisch unknackbar. Zum Auslagern an GPU-Werkzeuge: „fpt crack … --hash“.
       VeraCrypt/TrueCrypt haben keinen erkennbaren Kopf – daher --veracrypt angeben (ohne --hidden werden
       normales und verstecktes Volume probiert). Ein mit VeraCrypt systemverschlüsseltes Windows-Laufwerk
       (Kennwort beim Start): ganzes Laufwerk angeben und --veracrypt --system.`,
		run: cmdCrack})
}

func cmdCrack(args []string) error {
	c := find("crack")
	fs := flags(c)
	wordlist := fs.String("wordlist", "", "Wortliste (eine Zeile je Kandidat)")
	mask := fs.String("mask", "", "Maske, z. B. ?d?d?d?d (nur Ziffern) – ?d Ziffer, ?l klein, ?u groß, ?a alle")
	rules := fs.Bool("rules", false, "einfache Regeln anwenden (Groß am Anfang, Jahr/Zahl anhängen, l33t)")
	jobs := fs.Int("jobs", runtime.NumCPU(), "parallele Versuche")
	maxLen := fs.Int("max", 6, "maximale Länge bei --mask")
	hashOnly := fs.Bool("hash", false, "nur den Kennwort-Hash für Hashcat/John ausgeben (nichts durchprobieren)")
	veracrypt := fs.Bool("veracrypt", false, "VeraCrypt/TrueCrypt-Container (kein erkennbarer Kopf – daher ausdrücklich angeben)")
	hidden := fs.Bool("hidden", false, "nur das versteckte VeraCrypt-Volume probieren")
	system := fs.Bool("system", false, "VeraCrypt-Systemverschlüsselung (Windows-Bootlaufwerk; ganzes Laufwerk angeben)")
	pim := fs.Int("pim", 0, "VeraCrypt-PIM (0 = Standard)")
	vcHash := fs.String("vc-hash", "", "VeraCrypt: Schlüsselableitung festlegen (sha512, sha256, blake2s, whirlpool, streebog, argon2) – sonst alle")
	vcCipher := fs.String("cipher", "", "VeraCrypt: Verfahren festlegen (z. B. AES, Serpent, AES-Twofish) – sonst alle")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	spec, sel := pos[0], ""
	if i := strings.LastIndexAny(spec, "#@"); i > 0 {
		spec, sel = spec[:i], spec[i:]
	}
	d, err := openRead(spec, false)
	if err != nil {
		return err
	}
	defer d.Close()
	off, err := fde.ResolveOffset(d, sel)
	if err != nil {
		return err
	}
	if *system && (!*veracrypt || *hidden || off != 0) {
		return fmt.Errorf("--system gehört zu --veracrypt, ohne --hidden und für das ganze Laufwerk (ohne #PARTITION)")
	}
	kind, err := crackKind(d, off, *veracrypt)
	if err != nil {
		return err
	}
	ui.Header(ui.Tf("Kennwortsuche (%s)", kind))
	ui.Warn("Nur für eigene Laufwerke oder mit Erlaubnis des Besitzers.")

	if *hashOnly {
		if *system {
			return exportVCSystemHint()
		}
		return exportHash(d, off, kind)
	}
	t := &crackTarget{d: d, off: off, kind: kind, hidden: *hidden, system: *system,
		vc: fde.VeraCryptOptions{PIM: *pim, Hash: *vcHash, Cipher: *vcCipher}}
	t0 := time.Now()
	pw, ok, tried := crackSearch(*jobs, t.try, func(emit func(string) bool) {
		if *wordlist != "" && !crackWords(*wordlist, *rules, emit) {
			return
		}
		if *mask != "" {
			maskGen(*mask, *maxLen, emit)
		}
	})
	switch {
	case ok:
		ui.OK("Kennwort gefunden: %q (nach %d Versuchen, %s)", pw, tried, ui.Duration(time.Since(t0)))
		ui.Info("Öffnen: FPT_KEY=%q fpt unlock %s …", pw, pos[0])
		return nil
	case stopped():
		return fmt.Errorf("abgebrochen – %d Kennwörter probiert, keines passt bisher", tried)
	case *wordlist == "" && *mask == "":
		return fmt.Errorf("weder --wordlist noch --mask angegeben")
	}
	return fmt.Errorf("kein Kennwort gefunden (%d probiert). Mit größerer Wortliste/Regeln oder GPU (--hash) erneut versuchen", tried)
}

func crackKind(d disk.Device, off int64, veracrypt bool) (string, error) {
	switch {
	case veracrypt:
		return "VeraCrypt", nil
	case fde.IsLUKS(d, off):
		return "LUKS", nil
	case fde.IsBitLocker(d, off):
		return "BitLocker", nil
	}
	return "", fmt.Errorf("kein LUKS/BitLocker bei Offset %d – nichts zu knacken (VeraCrypt: --veracrypt angeben)", off)
}

// crackTarget: der Container, an dem die Kennwörter probiert werden.
type crackTarget struct {
	d              disk.Device
	off            int64
	kind           string
	hidden, system bool // VeraCrypt: nur das versteckte Volume, Systemverschlüsselung
	vc             fde.VeraCryptOptions
}

func (t *crackTarget) try(pw string) bool {
	opened := func(v *fde.Volume, err error) bool {
		if err != nil {
			return false
		}
		v.Close()
		return true
	}
	switch {
	case t.kind == "LUKS":
		return opened(fde.OpenLUKS(t.d, t.off, []byte(pw)))
	case t.kind == "BitLocker":
		return opened(fde.OpenBitLocker(t.d, t.off, fde.Credentials{Password: pw}))
	case t.system:
		return opened(fde.OpenVeraCryptSystem(t.d, []byte(pw), t.vc))
	}
	// Ohne --hidden sowohl das normale als auch das versteckte Volume probieren.
	return !t.hidden && opened(fde.OpenVeraCryptOpts(t.d, t.off, []byte(pw), false, t.vc)) ||
		opened(fde.OpenVeraCryptOpts(t.d, t.off, []byte(pw), true, t.vc))
}

// crackSearch probiert auf jobs Kernen, was gen liefert, bis eines passt oder jemand anhält.
func crackSearch(jobs int, try func(string) bool, gen func(emit func(string) bool)) (string, bool, int64) {
	cands := make(chan string, 4096)
	var found atomic.Value
	var tried atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < jobs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for pw := range cands {
				if found.Load() != nil || stopped() {
					continue // nur noch leeren
				}
				tried.Add(1)
				if try(pw) {
					found.Store(pw)
				}
			}
		}()
	}
	stop := make(chan struct{})
	go func() {
		t0 := time.Now()
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				n := tried.Load()
				ui.Printf("\r  %d Kennwörter probiert (%.0f/s) …", n, float64(n)/time.Since(t0).Seconds())
			}
		}
	}()
	go func() {
		gen(func(pw string) bool {
			if found.Load() != nil || stopped() {
				return false
			}
			cands <- pw
			return true
		})
		close(cands)
	}()
	wg.Wait()
	close(stop)
	ui.Println()
	pw, ok := found.Load().(string)
	return pw, ok, tried.Load()
}

// crackWords liefert die Wortliste, mit rules auch abgewandelt; false: Es reicht, nichts mehr liefern.
func crackWords(path string, rules bool, emit func(string) bool) bool {
	f, err := os.Open(path)
	if err != nil {
		ui.Err("%v", err)
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		w := strings.TrimRight(sc.Text(), "\r\n")
		if !emit(w) {
			return false
		}
		if !rules {
			continue
		}
		for _, r := range ruleVariants(w) {
			if !emit(r) {
				return false
			}
		}
	}
	return true
}

// ruleVariants erzeugt gängige Abwandlungen eines Wortes.
func ruleVariants(w string) []string {
	if w == "" {
		return nil
	}
	var out []string
	cap := strings.ToUpper(w[:1]) + w[1:]
	out = append(out, cap, w+"1", w+"123", w+"!", cap+"1", cap+"!", cap+"123")
	for _, y := range []string{"2023", "2024", "2025", "2026"} {
		out = append(out, w+y, cap+y)
	}
	l := strings.NewReplacer("a", "@", "e", "3", "i", "1", "o", "0", "s", "$").Replace(w)
	if l != w {
		out = append(out, l)
	}
	return out
}

// maskGen erzeugt alle Zeichenketten nach einer Maske (?d ?l ?u ?a) bis maxLen.
func maskGen(mask string, maxLen int, emit func(string) bool) {
	sets := map[byte]string{
		'd': "0123456789",
		'l': "abcdefghijklmnopqrstuvwxyz",
		'u': "ABCDEFGHIJKLMNOPQRSTUVWXYZ",
		'a': "abcdefghijklmnopqrstuvwxyz0123456789",
	}
	var positions []string
	for i := 0; i < len(mask); i++ {
		if mask[i] == '?' && i+1 < len(mask) {
			positions = append(positions, sets[mask[i+1]])
			i++
		} else {
			positions = append(positions, string(mask[i]))
		}
	}
	if len(positions) == 0 || len(positions) > maxLen {
		return
	}
	idx := make([]int, len(positions))
	for {
		var sb strings.Builder
		for p, ci := range idx {
			sb.WriteByte(positions[p][ci])
		}
		if !emit(sb.String()) {
			return
		}
		p := len(idx) - 1
		for p >= 0 {
			idx[p]++
			if idx[p] < len(positions[p]) {
				break
			}
			idx[p] = 0
			p--
		}
		if p < 0 {
			return
		}
	}
}

// exportVCSystemHint: Für die Systemverschlüsselung braucht hashcat den Kopf aus Sektor 62.
func exportVCSystemHint() error {
	ui.OK("VeraCrypt-Systemverschlüsselung: hashcat liest den Kopf aus Sektor 62 des Laufwerks.")
	ui.Printf("  dd if=LAUFWERK of=vc-kopf.bin bs=512 skip=62 count=1\n")
	ui.Printf("  hashcat -m 13761 vc-kopf.bin wortliste.txt   # AES + SHA-256, Boot-Modus (BIOS-Start, Standard)\n")
	ui.Printf("  hashcat -m 13721 vc-kopf.bin wortliste.txt   # AES + SHA-512 (EFI-Start)\n")
	ui.Info("Andere Verfahren: passenden hashcat-Modus wählen (Boot-Modus bei SHA-256/BLAKE2s/Streebog) – oder „fpt crack --veracrypt --system“ direkt.")
	return nil
}

// exportHash gibt den Kennwort-Hash im Hashcat-Format aus (soweit unterstützt).
func exportHash(d disk.Device, off int64, kind string) error {
	if kind == "VeraCrypt" {
		// hashcat liest den VeraCrypt-Container direkt (die ersten 512 Byte genügen).
		ui.OK("VeraCrypt: hashcat liest den Container direkt – keine Hash-Zeile nötig.")
		ui.Printf("  hashcat -m 13721 CONTAINER wortliste.txt   # AES + SHA-512 (VeraCrypt-Standard)\n")
		ui.Printf("  hashcat -m 13751 CONTAINER wortliste.txt   # AES + SHA-256\n")
		ui.Info("Für ein verstecktes Volume: Modus mit angehängtem „ + boot/hidden“ laut hashcat-Hilfe; oder „fpt crack --veracrypt“ direkt.")
		return nil
	}
	h, err := fde.PasswordHash(d, off)
	if err != nil {
		return err
	}
	ui.OK("Kennwort-Hash (für Hashcat/John):")
	ui.Printf("%s\n", h)
	ui.Info("Danach das gefundene Kennwort mit FPT_KEY=… fpt unlock … verwenden.")
	return nil
}
