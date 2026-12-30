package app

func init() {
	register(&command{name: "sysrepair", aliases: []string{"systemreparatur", "kernelrepair"}, group: "Partitionen",
		short: "Linux startet nicht mehr: Kernel, Startdateien und Grundsystem prüfen und reparieren (vom Live-Stick)",
		usage: `sysrepair [GERÄT …] [--apply] [--part N] [--undo]
       Untersucht ein installiertes Linux, das nicht mehr startet, und repariert es: Kernel, Treiber, Startarchiv, GRUB
       (BIOS und UEFI), fstab und beschädigte Programme bis hin zur Paketverwaltung. Ohne --apply wird nur gelesen.
       Ersatz kommt aus den Paketquellen des Systems, geprüft mit deren Signatur; dafür braucht es Internet.
       Eigene Dateien und Einstellungen bleiben. Alles Ersetzte liegt danach unter /var/lib/fpt-reparatur im System und
       kommt mit --undo zurück. Ohne GERÄT sucht fpt auf allen Laufwerken. Braucht Linux und root, am besten den
       fpt-Live-Stick; das laufende System kann sich nicht selbst reparieren.`,
		run: cmdSysRepair})
}
