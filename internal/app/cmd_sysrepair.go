package app

func init() {
	register(&command{name: "sysrepair", aliases: []string{"systemreparatur", "kernelrepair"}, group: "Partitionen",
		short: "System startet nicht mehr: Linux (Kernel, Startdateien, Grundsystem) und Windows (Startdateien, Startmenü) reparieren (vom Live-Stick)",
		usage: `sysrepair [GERÄT …] [--apply] [--part N] [--undo]
       sysrepair --submit [BERICHT.json]   (Ergebnis auf GitHub melden)
       Untersucht ein installiertes Linux, das nicht mehr startet, und repariert es: Kernel, Treiber, Startarchiv, GRUB
       (BIOS und UEFI), fstab und beschädigte Programme bis hin zur Paketverwaltung. Ohne --apply wird nur gelesen.
       Ersatz kommt aus den Paketquellen des Systems, geprüft mit deren Signatur; dafür braucht es Internet.
       Bei Windows erneuert fpt die Startdateien und das Startmenü (BCD) aus dem Windows-Ordner auf dem Laufwerk.
       Eigene Dateien und Einstellungen bleiben. Alles Ersetzte liegt danach unter /var/lib/fpt-reparatur im System (bei Windows auf der Startpartition) und
       kommt mit --undo zurück. Ohne GERÄT sucht fpt auf allen Laufwerken. Braucht Linux und root, am besten den
       fpt-Live-Stick; das laufende System kann sich nicht selbst reparieren.
       Sind bei Windows auch Systemdateien beschädigt oder hängt ein Update: einen Reparatur-Stick aus der eigenen
       Windows-ISO machen (fpt usb windows ISO STICK --repair). Dort läuft dieser Befehl unter Windows, mit einem
       Laufwerksbuchstaben als GERÄT (sysrepair D: --apply), und steuert Microsofts Werkzeuge dism, sfc und bcdboot.
       Nach jedem Lauf liegt ein Bericht im Ordner fpt-Reparaturberichte (ohne Namen, eigene Dateien und Seriennummern). --submit
       zeigt ihn und öffnet ihn fertig ausgefüllt auf GitHub. Abgeschickt wird erst dort.`,
		run: cmdSysRepair})
}
