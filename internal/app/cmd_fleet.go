package app

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/fleet"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "fleet", aliases: []string{"flotte", "zentrale"}, group: "Sicher löschen",
		short: "Zentrale Flottenlöschung: Zertifikats-Zentrale mit Übersicht, Netzwerkstart, automatisches Löschen",
		usage: `fleet server --dir ORDNER [--listen :8443] [--boot-listen :8080] [--tftp-listen :69] [--iso fpt-live.iso] [--host IP]
                    [--method auto] [--countdown 60] [--poweroff] [--operator NAME] [--customer K]
       fleet agent [--report fpts://…] [--method auto] [--countdown 60] [--poweroff] [--exclude GERÄT …]
       server: nimmt Löschzertifikate entgegen (HTTPS, fester Fingerabdruck + Zugangsschlüssel), prüft jede
               Signatur, Übersicht im Browser, CSV-Export; mit --iso zusätzlich Netzwerkstart des Live-Systems
               (UEFI auch mit Secure Boot: signierter shim + GRUB per TFTP/HTTP; ältere Rechner per iPXE),
               das alle Laufwerke automatisch löscht und die Zertifikate meldet.
       agent:  löscht nach einem Countdown ALLE Laufwerke dieses Rechners außer dem Startmedium und meldet
               die Zertifikate (wird vom Live-System bei fpt.auto=wipe gestartet).
       fleet zugang --dir ORDNER [NAME [--entfernen]] [--host IP] [--port 8443]
       zugang: eigener Zugangsschlüssel je Mitarbeiter/Standort (gilt sofort, einzeln widerrufbar);
               ohne NAME werden alle Zugänge aufgelistet. Die Übersicht zeigt, über welchen Zugang gemeldet wurde.
       Übersicht: Filter nach Kunde, Zeitraum und Suchtext; CSV-Export und Sammelbericht (Löschnachweis
               je Kunde zum Drucken/PDF) mit denselben Filtern.
       Einzelne Löschungen melden: fpt wipe … --report fpts://HOST:PORT/TOKEN?fp=…  (oder FPT_REPORT); dabei
               erscheint die Löschung mit Fortschritt in der Live-Ansicht der Zentrale.
       fleet benutzer --dir ORDNER [NAME [--rolle verwaltung|techniker|lesen] [--kunde K …] [--alle-kunden]
                    [--kennwort] [--zwei-faktor] [--ohne-zwei-faktor] [--api-schluessel] [--sperren|--entsperren] [--entfernen]]
       benutzer: Benutzerkonten mit Rollen – verwaltung (alles, auch Benutzer und Protokoll), techniker (ansehen,
               melden, Aufträge), lesen (ansehen, exportieren). Mit --kunde sieht der Benutzer nur diese Kunden
               (Mandanten). Anmeldung im Browser mit Kennwort, auf Wunsch mit Code-App (TOTP); API-Schlüssel für
               die Schnittstelle (/api/openapi.json). Kennwort aus FPT_KENNWORT oder Eingabe. Ohne NAME: Liste.
       fleet auftrag --dir ORDNER [--kunde K [--bezeichnung B] [--erwartet N] [--notiz T]] [--host IP]
       auftrag: legt einen Auftrag an und zeigt seine Melde-Adresse (&a=…) – alle Meldungen darüber gehören
               zum Auftrag (Sammel-PDF je Auftrag). Ohne --kunde: Liste der Aufträge.
       fleet webhook --dir ORDNER [URL [--kunde K …] | --entfernen NR | --testen NR]
       webhook: meldet jedes neue Zertifikat an Warenwirtschaft/ITAD-System (POST JSON, signiert mit
               HMAC-SHA256 im Kopf X-FPT-Signatur). Ohne URL: Liste.
       fleet protokoll --dir ORDNER [--pruefen] [--letzte N]
       protokoll: wer hat wann was getan (Anmeldungen, Meldungen, Exporte, Benutzer …) als Hash-Kette;
               --pruefen erkennt geänderte, eingefügte oder entfernte Einträge und zeigt den Kontrollwert.`, run: cmdFleet})
}

func cmdFleet(args []string) error {
	c := find("fleet")
	if len(args) == 0 {
		printUsage(c)
		return fmt.Errorf("Unterbefehl fehlt (server, agent, zugang, benutzer, auftrag, webhook, protokoll)")
	}
	switch args[0] {
	case "server", "zentrale":
		return fleetServer(c, args[1:])
	case "agent":
		return fleetAgent(c, args[1:])
	case "zugang", "access":
		return fleetAccess(c, args[1:])
	case "benutzer", "user", "users":
		return fleetUsers(c, args[1:])
	case "auftrag", "auftraege", "job", "jobs":
		return fleetJobs(c, args[1:])
	case "webhook", "webhooks":
		return fleetHooks(c, args[1:])
	case "protokoll", "audit", "log":
		return fleetAudit(c, args[1:])
	}
	return fmt.Errorf("unbekannter Unterbefehl %q", args[0])
}

func fleetServer(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner für Zertifikate und Schlüssel der Zentrale")
	listen := fs.String("listen", ":8443", "Adresse der Zentrale (HTTPS)")
	bootListen := fs.String("boot-listen", ":8080", "Adresse für den Netzwerkstart (HTTP, nur mit --iso)")
	tftpListen := fs.String("tftp-listen", ":69", "TFTP für den Netzwerkstart mit Secure Boot (nur mit --iso, leer = aus)")
	ipxeDir := fs.String("ipxe-dir", "/usr/lib/ipxe", "Ordner mit undionly.kpxe/ipxe.efi für ältere BIOS-Rechner (per TFTP)")
	iso := fs.String("iso", "", "fpt-live.iso – liefert Kernel und Initrd für den Netzwerkstart")
	host := fs.String("host", "", "IP-Adresse dieses Rechners im Netz (Standard: automatisch)")
	method := fs.String("method", "auto", "Löschverfahren der automatisch startenden Rechner (auto = passend zur Laufwerksart)")
	countdown := fs.Int("countdown", 60, "Sekunden Countdown vor dem automatischen Löschen")
	poweroff := fs.Bool("poweroff", false, "Rechner nach dem Löschen ausschalten")
	operator := fs.String("operator", os.Getenv("FPT_OPERATOR"), "Bearbeiter in den Zertifikaten")
	customer := fs.String("customer", "", "Kunde/Auftrag in den Zertifikaten")
	job := fs.String("auftrag", "", "Auftragsnummer (fpt fleet auftrag): Netzwerkstart-Rechner melden in diesen Auftrag")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	srv, err := fleet.Open(*dir)
	if err != nil {
		return err
	}
	srv.Log = func(f string, a ...interface{}) { ui.Info(f, a...) }
	ip := *host
	if ip == "" {
		ip = localIP()
	}
	_, port, _ := net.SplitHostPort(*listen)
	reportURL := srv.ReportURL(net.JoinHostPort(ip, port))
	if *job != "" {
		if _, ok := srv.JobByID(*job); !ok {
			return fmt.Errorf("Auftrag %q gibt es nicht (fpt fleet auftrag --dir %s)", *job, *dir)
		}
		reportURL = srv.JobReportURL(net.JoinHostPort(ip, port), *job)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	ui.Header("fpt Zentrale")
	ui.OK("Übersicht im Browser: https://%s/?t=%s", net.JoinHostPort(ip, port), srv.Token)
	ui.Printf("  (selbstsigniertes Zertifikat, Fingerabdruck %s)\n\n", srv.Fingerprint)
	ui.Info("Löschungen melden:  fpt wipe GERÄT --report '%s'", reportURL)
	if *iso != "" {
		o := netBootOpts{iso: *iso, listen: *bootListen, tftpListen: *tftpListen, ipxeDir: *ipxeDir,
			method: *method, countdown: *countdown, poweroff: *poweroff, operator: *operator, customer: *customer}
		if err := startNetBoot(srv, o, ip, reportURL); err != nil {
			return err
		}
	}
	ui.Info("Beenden mit Strg+C")
	return srv.ServeTLS(ln)
}

// netBootOpts sind die Angaben für den Netzwerkstart der Zentrale.
type netBootOpts struct {
	iso, listen, tftpListen, ipxeDir string
	method, operator, customer       string
	countdown                        int
	poweroff                         bool
}

// startNetBoot lädt die Startdateien aus der ISO, startet HTTP und TFTP für den Netzwerkstart
// und zeigt, wie dnsmasq dazu einzustellen ist.
func startNetBoot(srv *fleet.Server, o netBootOpts, ip, reportURL string) error {
	k, err := fleet.ReadISOFile(o.iso, "boot/vmlinuz")
	if err != nil {
		return fmt.Errorf("--iso: %v", err)
	}
	ird, err := fleet.ReadISOFile(o.iso, "boot/initrd.img")
	if err != nil {
		return fmt.Errorf("--iso: %v", err)
	}
	srv.SetBootFiles(k, ird)
	_, bport, _ := net.SplitHostPort(o.listen)
	base := "http://" + net.JoinHostPort(ip, bport)
	cmdline := o.cmdline(reportURL)
	loaders := o.loaders()
	srv.SetNetBoot(loaders, cmdline)
	bln, err := net.Listen("tcp", o.listen)
	if err != nil {
		return err
	}
	go func() {
		_ = (&http.Server{Handler: srv.BootHandler(base, cmdline), ReadHeaderTimeout: 20 * time.Second}).Serve(bln)
	}()
	tftpOK := startTFTP(srv, o.tftpListen)
	ui.Info("Netzwerkstart (iPXE):  %s/boot.ipxe", base)
	if srv.HasNetBoot() {
		ui.OK("Netzwerkstart mit Secure Boot: signierter shim + GRUB aus dem ISO (bootx64.efi)")
	} else {
		ui.Warn("ISO ohne boot/net/bootx64.efi – Netzwerkstart nur ohne Secure Boot (iPXE); ISO mit aktuellem scripts/build-live.sh bauen")
	}
	fmt.Print(netbootHelp(ip, base, o.countdown, tftpOK, srv.HasNetBoot(), loaders["undionly.kpxe"] != nil))
	return nil
}

// cmdline sind die Startparameter der Rechner, die per Netzwerk starten.
func (o netBootOpts) cmdline(reportURL string) string {
	cmdline := fmt.Sprintf("quiet initramfs_options=size=90%% fpt.auto=wipe fpt.method=%s fpt.countdown=%d fpt.report=%s", o.method, o.countdown, reportURL)
	if o.poweroff {
		cmdline += " fpt.poweroff=1"
	}
	for k, v := range map[string]string{"fpt.operator": o.operator, "fpt.customer": o.customer} {
		if v != "" {
			cmdline += " " + k + "=" + strings.ReplaceAll(v, " ", "_")
		}
	}
	return cmdline
}

// loaders liest die Startprogramme: signierte aus der ISO, ältere aus dem iPXE-Ordner.
func (o netBootOpts) loaders() map[string][]byte {
	// Secure Boot: signierter shim + Netz-GRUB aus dem ISO (boot/net/…)
	loaders := map[string][]byte{}
	for _, n := range []string{"bootx64.efi", "grubx64.efi", "mmx64.efi"} {
		if b, err := fleet.ReadISOFile(o.iso, "boot/net/"+n); err == nil {
			loaders[n] = b
		}
	}
	for _, n := range []string{"undionly.kpxe", "ipxe.efi"} { // ältere Rechner ohne Secure Boot
		if b, err := os.ReadFile(filepath.Join(o.ipxeDir, n)); err == nil {
			loaders[n] = b
		}
	}
	return loaders
}

// startTFTP startet TFTP unter addr (leer = aus) und meldet, ob es läuft.
func startTFTP(srv *fleet.Server, addr string) bool {
	if addr == "" {
		return false
	}
	pc, err := net.ListenPacket("udp", addr)
	if err != nil {
		ui.Warn("TFTP (%s) nicht möglich: %v – Netzwerkstart dann nur per iPXE/HTTP", addr, err)
		return false
	}
	go func() { _ = fleet.ServeTFTP(pc, srv.BootFile, func(f string, a ...interface{}) { ui.Info(f, a...) }) }()
	return true
}

// netbootHelp beschreibt die dnsmasq-Einstellungen (Proxy-DHCP neben dem vorhandenen Router).
func netbootHelp(ip, base string, countdown int, tftp, sb, undi bool) string {
	var b strings.Builder
	b.WriteString("\n  PXE mit dnsmasq als Proxy-DHCP neben dem vorhandenen Router (/etc/dnsmasq.d/fpt.conf):\n\n")
	b.WriteString("    port=0\n    dhcp-range=" + ip + ",proxy\n    dhcp-match=set:ipxe,175\n")
	if tftp && sb {
		b.WriteString("    # UEFI (auch mit Secure Boot): signierter shim per TFTP von fpt\n")
		b.WriteString("    pxe-service=tag:!ipxe,X86-64_EFI,\"fpt\",bootx64.efi," + ip + "\n")
		b.WriteString("    pxe-service=tag:!ipxe,BC_EFI,\"fpt\",bootx64.efi," + ip + "\n")
	} else {
		b.WriteString("    enable-tftp\n    tftp-root=/usr/lib/ipxe\n")
		b.WriteString("    # UEFI nur OHNE Secure Boot (iPXE ist nicht signiert)\n")
		b.WriteString("    pxe-service=tag:!ipxe,X86-64_EFI,\"fpt\",ipxe.efi\n")
	}
	if tftp && undi {
		b.WriteString("    pxe-service=tag:!ipxe,x86PC,\"fpt\",undionly.kpxe," + ip + "\n")
	} else if !tftp || !sb {
		b.WriteString("    pxe-service=tag:!ipxe,x86PC,\"fpt\",undionly.kpxe\n")
	} else {
		b.WriteString("    # ältere BIOS-Rechner: Paket „ipxe“ installieren (liefert undionly.kpxe), dann fpt neu starten\n")
	}
	b.WriteString("    dhcp-boot=tag:ipxe," + base + "/boot.ipxe\n")
	if sb {
		b.WriteString("\n  UEFI-HTTP-Boot (ohne TFTP) geht ebenfalls: Start-Adresse " + base + "/bootx64.efi\n")
	}
	fmt.Fprintf(&b, "\n  ACHTUNG: Jeder Rechner, der so per Netzwerk startet, löscht nach %d s Countdown ALLE seine\n  Laufwerke. Nur in einem abgetrennten Netz für die Löschung verwenden.\n\n", countdown)
	return b.String()
}

func fleetAccess(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner der Zentrale")
	remove := fs.Bool("entfernen", false, "Zugang widerrufen")
	host := fs.String("host", "", "IP-Adresse der Zentrale für die Melde-Adresse (Standard: automatisch)")
	port := fs.Int("port", 8443, "Port der Zentrale")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	srv, err := fleet.Open(*dir)
	if err != nil {
		return err
	}
	ip := *host
	if ip == "" {
		ip = localIP()
	}
	hp := net.JoinHostPort(ip, fmt.Sprint(*port))
	if len(pos) == 0 {
		ui.Header("Zugänge der Zentrale")
		ui.Printf("  %-20s %s\n", "zentrale", srv.ReportURL(hp))
		acc := srv.Accesses()
		var names []string
		for n := range acc {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			ui.Printf("  %-20s fpts://%s/%s?fp=%s\n", n, hp, acc[n], srv.Fingerprint)
		}
		return nil
	}
	name := strings.Join(pos, " ")
	if *remove {
		if err := srv.RemoveAccess(name); err != nil {
			return err
		}
		ui.OK("Zugang %q widerrufen – Meldungen damit werden ab sofort abgewiesen", name)
		return nil
	}
	tok, err := srv.AddAccess(name)
	if err != nil {
		return err
	}
	ui.OK("Zugang %q angelegt", name)
	ui.Info("Melde-Adresse:  fpt wipe GERÄT --report 'fpts://%s/%s?fp=%s'", hp, tok, srv.Fingerprint)
	ui.Info("Übersicht:      https://%s/?t=%s", hp, tok)
	return nil
}

func localIP() string {
	conn, err := net.Dial("udp", "192.0.2.1:9") // kein Paket wird gesendet – nur Routenwahl
	if err == nil {
		defer conn.Close()
		return conn.LocalAddr().(*net.UDPAddr).IP.String()
	}
	return "127.0.0.1"
}

// isLiveMedium erkennt das Startmedium des fpt-Live-Systems (darf nicht gelöscht werden).
func isLiveMedium(path string) bool {
	d, err := openRead(path, false)
	if err != nil {
		return false
	}
	defer d.Close()
	b := make([]byte, 2048)
	if _, err := d.ReadAt(b, 16*2048); err == nil && string(b[1:6]) == "CD001" && strings.Contains(string(b[40:72]), "FPT_LIVE") {
		return true
	}
	return false
}

func fleetAgent(c *command, args []string) error {
	fs := flags(c)
	report := fs.String("report", os.Getenv("FPT_REPORT"), "Adresse der Zentrale (fpts://…)")
	method := fs.String("method", "auto", "Löschverfahren (auto = passend zur Laufwerksart)")
	countdown := fs.Int("countdown", 60, "Sekunden Countdown (Abbruch mit Eingabetaste oder Strg+C)")
	poweroff := fs.Bool("poweroff", false, "danach ausschalten")
	operator := fs.String("operator", os.Getenv("FPT_OPERATOR"), "Bearbeiter")
	customer := fs.String("customer", "", "Kunde/Auftrag")
	var excl multiFlag
	fs.Var(&excl, "exclude", "Gerät nicht löschen (mehrfach möglich)")
	confirmAll := fs.Bool("confirm-all", false, "außerhalb des Live-Systems: ausdrücklich ALLE Laufwerke löschen")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	// Schutz: nur im Live-System mit fpt.auto=wipe – oder ausdrücklich bestätigt
	cl, _ := os.ReadFile("/proc/cmdline")
	if !strings.Contains(string(cl), "fpt.auto=wipe") && !*confirmAll {
		return fmt.Errorf("der Agent löscht ALLE Laufwerke und startet nur im Live-System mit fpt.auto=wipe – sonst --confirm-all angeben")
	}
	list, err := agentDisks()
	if err != nil {
		return err
	}
	var targets []string
	ui.Header("Automatisches Löschen")
	for _, d := range list {
		reason := ""
		switch {
		case d.System:
			reason = "Systemlaufwerk"
		case d.Size <= 0:
			reason = "leer/kein Medium"
		case isLiveMedium(d.Path):
			reason = "Startmedium des Live-Systems"
		case len(d.Mounts) > 0:
			reason = "eingehängt (" + strings.Join(d.Mounts, ", ") + ")"
		}
		for _, x := range excl {
			if x == d.Path {
				reason = "ausgenommen"
			}
		}
		if reason != "" {
			ui.Printf("  %-14s %10s  %-28s – bleibt (%s)\n", d.Path, ui.SI(d.Size), trunc(d.Model, 28), reason)
			continue
		}
		ui.Printf("  %-14s %10s  %-28s %s\n", d.Path, ui.SI(d.Size), trunc(d.Model, 28), ui.Red("WIRD GELÖSCHT"))
		targets = append(targets, d.Path)
	}
	if len(targets) == 0 {
		ui.Warn("keine Laufwerke zum Löschen gefunden")
		return nil
	}
	if *report == "" {
		ui.Warn("keine Zentrale angegeben (--report) – Zertifikate nur lokal")
	}
	ui.Println()
	cancel := make(chan struct{}, 1)
	go func() { // nur eine echte Eingabe bricht ab (geschlossene Eingabe ohne Terminal nicht)
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err == nil {
			cancel <- struct{}{}
		}
	}()
	for i := *countdown; i > 0; i-- {
		ui.Printf("\r  %s in %3d s – Abbrechen mit Eingabetaste oder Strg+C ", ui.Bold(fmt.Sprintf("Löschen beginnt, Laufwerke: %d", len(targets))), i)
		select {
		case <-cancel:
			ui.Println()
			return fmt.Errorf("vom Benutzer abgebrochen – nichts gelöscht")
		case <-time.After(time.Second):
		}
		if atomic.LoadInt32(&Stop) != 0 {
			ui.Println()
			return fmt.Errorf("abgebrochen – nichts gelöscht")
		}
	}
	ui.Println()
	ui.AssumeYes = true
	wargs := append([]string{}, targets...)
	wargs = append(wargs, "--method", *method, "--parallel", "--cert-dir", "fpt-zertifikate", "--computer") // eingebaute Laufwerke: Rechnerdaten ins Zertifikat
	if *method != "auto" {
		wargs = append(wargs, "--flash-passes") // zentral ausdrücklich gewähltes Verfahren gilt als bestätigt
	}
	if *report != "" {
		wargs = append(wargs, "--report", *report)
	}
	if *operator != "" {
		wargs = append(wargs, "--operator", strings.ReplaceAll(*operator, "_", " "))
	}
	if *customer != "" {
		wargs = append(wargs, "--customer", strings.ReplaceAll(*customer, "_", " "))
	}
	werr := safeRun(find("wipe"), wargs)
	if werr != nil {
		ui.Err("Löschen: %v", werr)
	} else {
		ui.OK("Alle Laufwerke gelöscht: %d", len(targets))
	}
	if *poweroff && runtime.GOOS == "linux" {
		ui.Info("Rechner wird in 30 s ausgeschaltet (Abbrechen mit Strg+C)")
		time.Sleep(30 * time.Second)
		if atomic.LoadInt32(&Stop) == 0 {
			_ = exec.Command("poweroff", "-f").Run()
		}
	}
	return werr
}

// agentDisks liefert die Laufwerke für den Agenten (in Tests austauschbar).
var agentDisks = disk.List
