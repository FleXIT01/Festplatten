//go:build !windows

package app

// deskOwner: Benutzer- und Gruppennummer dessen, für den fpt mit Administratorrechten läuft.
func deskOwner() (uid, gid int, ok bool) {
	if u := desktopUser(); u != nil && u.uid > 0 {
		if gid = u.gid; gid < 0 {
			gid = u.uid
		}
		return u.uid, gid, true
	}
	return 0, 0, false
}
