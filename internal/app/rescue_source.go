package app

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/netdisk"
	"github.com/flexit01/festplatten/internal/rescue"
)

func isRescueNetworkSource(source string) bool { return strings.HasPrefix(source, "fpt://") }

// networkRescueAddress trennt den Schlüssel von der Adresse, die im Verlauf gespeichert wird.
func networkRescueAddress(source string) (address, token string, err error) {
	u, err := url.Parse(source)
	if err != nil || u.Scheme != "fpt" || u.Hostname() == "" || u.User != nil {
		return "", "", fmt.Errorf("Adresse muss fpt://HOST:PORT/NR?fp=FINGERABDRUCK lauten")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return "", "", fmt.Errorf("Ungültige Parameter in der Rettungsadresse")
	}
	token = q.Get("token")
	q.Del("token")
	u.RawQuery = q.Encode()
	u.Fragment = ""
	return u.String(), token, nil
}

func rescueSourcePath(path string) string {
	if isRescueNetworkSource(path) {
		address, _, _ := networkRescueAddress(path)
		return address
	}
	return absolutePath(disk.ResolvePath(path))
}

func setRescueBinding(options *rescue.Options, source string, src disk.Device, target string) {
	remote, ok := src.(*netdisk.Remote)
	if !ok {
		options.Binding = rescueBinding(source, src, target)
		return
	}
	public := rescueSourcePath(source)
	end := fmt.Sprintf("/%d ziel=%s", src.Size(), identity(target))
	options.Binding = fmt.Sprintf("quelle=netz:%s/%q%s", public, remote.Info().Serial, end)
	// Ältere Maps behandelten fpt:// als relativen lokalen Pfad. Verglichen
	// werden dieselbe Adresse samt TLS-Fingerabdruck, Größe und Zielidentität.
	options.MatchLegacyBinding = func(binding string) bool {
		prefix, ok := strings.CutPrefix(binding, "quelle=pfad:")
		if !ok {
			return false
		}
		oldPath, ok := strings.CutSuffix(prefix, end)
		if !ok {
			return false
		}
		before, oldAddress, ok := strings.Cut(filepath.ToSlash(oldPath), "/fpt:/")
		if !ok || before == "" {
			return false
		}
		oldPublic, _, err := networkRescueAddress("fpt://" + strings.TrimPrefix(oldAddress, "/"))
		return err == nil && oldPublic == public
	}
}
