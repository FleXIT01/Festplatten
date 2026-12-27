package app

import (
	"bufio"
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/flexit01/festplatten/internal/crypt"
	"github.com/flexit01/festplatten/internal/qr"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "keyshare", aliases: []string{"schluesselteilen", "shamir"}, group: "Datenrettung",
		short: "Kennwort/Schlüssel in mehrere Teile aufteilen (Shamir) – k von n genügen zur Wiederherstellung",
		usage: `keyshare split [GEHEIMNIS] -n 5 -k 3 [--qr]     (aufteilen; ohne GEHEIMNIS aus FPT_KEY/Eingabe)
       keyshare combine                                (Teile einlesen und Geheimnis wiederherstellen)
       Jeder Teil ist eine Textzeile „fpt-share:…“. k Teile genügen, weniger verraten nichts. Mit --qr wird
       je Teil ein QR-Code ausgegeben (zum Ausdrucken/Abfotografieren).`,
		run: cmdKeyshare})
}

const shardPrefix = "fpt-share:"

func cmdKeyshare(args []string) error {
	c := find("keyshare")
	fs := flags(c)
	n := fs.Int("n", 5, "Anzahl Teile")
	k := fs.Int("k", 3, "Schwelle (so viele Teile genügen)")
	showQR := fs.Bool("qr", false, "je Teil einen QR-Code ausgeben")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, c); err != nil {
		return err
	}
	switch pos[0] {
	case "split", "teilen":
		secret := ""
		if len(pos) > 1 {
			secret = pos[1]
		} else if v := os.Getenv("FPT_KEY"); v != "" {
			secret = v
		} else {
			secret = ui.ReadPassword("Geheimnis (Kennwort/Schlüssel): ")
		}
		if secret == "" {
			return fmt.Errorf("kein Geheimnis angegeben")
		}
		shares, err := crypt.SplitSecret([]byte(secret), *k, *n)
		if err != nil {
			return err
		}
		ui.Header("Schlüsselteilung")
		ui.Printf("  Teile: %d, zur Wiederherstellung genügen: %d. Teile getrennt aufbewahren!\n\n", *n, *k)
		for i, sh := range shares {
			line := fmt.Sprintf("%s%d-%d:%s", shardPrefix, *k, i+1, base64.StdEncoding.EncodeToString(sh))
			ui.Printf("  Teil %d/%d:\n  %s\n", i+1, *n, line)
			if *showQR {
				if code, err := qr.Encode(line); err == nil {
					ui.Printf("%s\n", code.Terminal())
				}
			}
			ui.Println()
		}
		return nil
	case "combine", "zusammenfuegen", "zusammenführen":
		ui.Info("Teile zeilenweise einfügen (fpt-share:…), leere Zeile beendet die Eingabe:")
		var shares [][]byte
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				break
			}
			sh, err := parseShare(line)
			if err != nil {
				ui.Warn("%v – übersprungen", err)
				continue
			}
			shares = append(shares, sh)
		}
		if len(shares) < 2 {
			return fmt.Errorf("zu wenige Teile")
		}
		secret, err := crypt.CombineSecret(shares)
		if err != nil {
			return err
		}
		ui.OK("Geheimnis wiederhergestellt:")
		ui.Printf("%s\n", string(secret))
		return nil
	}
	return fmt.Errorf("unbekannter Unterbefehl %q (split, combine)", pos[0])
}

func parseShare(line string) ([]byte, error) {
	if !strings.HasPrefix(line, shardPrefix) {
		return nil, fmt.Errorf("kein fpt-Teil")
	}
	rest := line[len(shardPrefix):]
	i := strings.Index(rest, ":")
	if i < 0 {
		return nil, fmt.Errorf("ungültiges Teilformat")
	}
	// Kopf k-index nur informativ
	if _, err := strconv.Atoi(strings.SplitN(rest[:i], "-", 2)[0]); err != nil {
		return nil, fmt.Errorf("ungültiger Teilkopf")
	}
	return base64.StdEncoding.DecodeString(rest[i+1:])
}
