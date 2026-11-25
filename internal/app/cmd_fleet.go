package app

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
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
		usage: `fleet server --dir ORDNER [--listen :8443] [--boot-listen :8080] [--iso fpt-live.iso] [--host IP]
                    [--method nist-random] [--countdown 60] [--poweroff] [--operator NAME] [--customer K]
       fleet agent [--report fpts://…] [--method nist-random] [--countdown 60] [--poweroff] [--exclude GERÄT …]
       server: nimmt Löschzertifikate entgegen (HTTPS, fester Fingerabdruck + Zugangsschlüssel), prüft jede
               Signatur, Übersicht im Browser, CSV-Export; mit --iso zusätzlich Netzwerkstart (iPXE) des
               Live-Systems, das alle Laufwerke automatisch löscht und die Zertifikate meldet.
       agent:  löscht nach einem Countdown ALLE Laufwerke dieses Rechners außer dem Startmedium und meldet
               die Zertifikate (wird vom Live-System bei fpt.auto=wipe gestartet).
       Einzelne Löschungen melden: fpt wipe … --report fpts://HOST:PORT/TOKEN?fp=…  (oder FPT_REPORT)`, run: cmdFleet})
}

func cmdFleet(args []string) error {
	c := find("fleet")
	if len(args) == 0 {
		printUsage(c)
		return fmt.Errorf("Unterbefehl fehlt (server oder agent)")
	}
	switch args[0] {
	case "server", "zentrale":
		return fleetServer(c, args[1:])
	case "agent":
		return fleetAgent(c, args[1:])
	}
	return fmt.Errorf("unbekannter Unterbefehl %q", args[0])
}

func fleetServer(c *command, args []string) error {
	fs := flags(c)
	dir := fs.String("dir", "fpt-zentrale", "Ordner für Zertifikate und Schlüssel der Zentrale")
	listen := fs.String("listen", ":8443", "Adresse der Zentrale (HTTPS)")
	bootListen := fs.String("boot-listen", ":8080", "Adresse für den Netzwerkstart (HTTP, nur mit --iso)")
	iso := fs.String("iso", "", "fpt-live.iso – liefert Kernel und Initrd für den Netzwerkstart")
	host := fs.String("host", "", "IP-Adresse dieses Rechners im Netz (Standard: automatisch)")
	method := fs.String("method", "nist-random", "Löschverfahren der automatisch startenden Rechner")
	countdown := fs.Int("countdown", 60, "Sekunden Countdown vor dem automatischen Löschen")
	poweroff := fs.Bool("poweroff", false, "Rechner nach dem Löschen ausschalten")
	operator := fs.String("operator", os.Getenv("FPT_OPERATOR"), "Bearbeiter in den Zertifikaten")
	customer := fs.String("customer", "", "Kunde/Auftrag in den Zertifikaten")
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
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	ui.Header("fpt Zentrale")
	ui.OK("Übersicht im Browser: https://%s/?t=%s", net.JoinHostPort(ip, port), srv.Token)
	fmt.Printf("  (selbstsigniertes Zertifikat, Fingerabdruck %s)\n\n", srv.Fingerprint)
	ui.Info("Löschungen melden:  fpt wipe GERÄT --report '%s'", reportURL)
	if *iso != "" {
		k, err := fleet.ReadISOFile(*iso, "boot/vmlinuz")
		if err != nil {
			return fmt.Errorf("--iso: %v", err)
		}
		ird, err := fleet.ReadISOFile(*iso, "boot/initrd.img")
		if err != nil {
			return fmt.Errorf("--iso: %v", err)
		}
		srv.SetBootFiles(k, ird)
		_, bport, _ := net.SplitHostPort(*bootListen)
		base := "http://" + net.JoinHostPort(ip, bport)
		cmdline := fmt.Sprintf("quiet fpt.auto=wipe fpt.method=%s fpt.countdown=%d fpt.report=%s", *method, *countdown, reportURL)
		if *poweroff {
			cmdline += " fpt.poweroff=1"
		}
		for k, v := range map[string]string{"fpt.operator": *operator, "fpt.customer": *customer} {
			if v != "" {
				cmdline += " " + k + "=" + strings.ReplaceAll(v, " ", "_")
			}
		}
		bln, err := net.Listen("tcp", *bootListen)
		if err != nil {
			return err
		}
		go func() {
			_ = (&http.Server{Handler: srv.BootHandler(base, cmdline), ReadHeaderTimeout: 20 * time.Second}).Serve(bln)
		}()
		ui.Info("Netzwerkstart (iPXE):  %s/boot.ipxe", base)
		fmt.Printf(`
  Für PXE z. B. dnsmasq als Proxy-DHCP neben dem vorhandenen Router (Paket „ipxe“ liefert die Lader):

    port=0
    dhcp-range=%s,proxy
    enable-tftp
    tftp-root=/usr/lib/ipxe
    dhcp-match=set:ipxe,175
    pxe-service=tag:!ipxe,x86PC,"fpt",undionly.kpxe
    pxe-service=tag:!ipxe,X86-64_EFI,"fpt",ipxe.efi
    dhcp-boot=tag:ipxe,%s/boot.ipxe

  ACHTUNG: Jeder Rechner, der so per Netzwerk startet, löscht nach %d s Countdown ALLE seine
  Laufwerke. Nur in einem abgetrennten Netz für die Löschung verwenden.

`, ip, base, *countdown)
	}
	ui.Info("Beenden mit Strg+C")
	return srv.ServeTLS(ln)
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
	method := fs.String("method", "nist-random", "Löschverfahren")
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
			fmt.Printf("  %-14s %10s  %-28s – bleibt (%s)\n", d.Path, ui.SI(d.Size), trunc(d.Model, 28), reason)
			continue
		}
		fmt.Printf("  %-14s %10s  %-28s %s\n", d.Path, ui.SI(d.Size), trunc(d.Model, 28), ui.Red("WIRD GELÖSCHT"))
		targets = append(targets, d.Path)
	}
	if len(targets) == 0 {
		ui.Warn("keine Laufwerke zum Löschen gefunden")
		return nil
	}
	if *report == "" {
		ui.Warn("keine Zentrale angegeben (--report) – Zertifikate nur lokal")
	}
	fmt.Println()
	cancel := make(chan struct{}, 1)
	go func() { // nur eine echte Eingabe bricht ab (geschlossene Eingabe ohne Terminal nicht)
		if _, err := bufio.NewReader(os.Stdin).ReadString('\n'); err == nil {
			cancel <- struct{}{}
		}
	}()
	for i := *countdown; i > 0; i-- {
		fmt.Printf("\r  %s in %3d s – Abbrechen mit Eingabetaste oder Strg+C ", ui.Bold(fmt.Sprintf("Löschen von %d Laufwerk(en) beginnt", len(targets))), i)
		select {
		case <-cancel:
			fmt.Println()
			return fmt.Errorf("vom Benutzer abgebrochen – nichts gelöscht")
		case <-time.After(time.Second):
		}
		if atomic.LoadInt32(&Stop) != 0 {
			fmt.Println()
			return fmt.Errorf("abgebrochen – nichts gelöscht")
		}
	}
	fmt.Println()
	ui.AssumeYes = true
	wargs := append([]string{}, targets...)
	wargs = append(wargs, "--method", *method, "--parallel", "--cert-dir", "fpt-zertifikate")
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
		ui.OK("Alle %d Laufwerke gelöscht", len(targets))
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
