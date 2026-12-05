package app

import (
	"fmt"
	"net"
	"time"

	"github.com/flexit01/festplatten/internal/disk"
	"github.com/flexit01/festplatten/internal/netdisk"
	"github.com/flexit01/festplatten/internal/ui"
)

func init() {
	register(&command{name: "serve", aliases: []string{"freigeben"}, group: "Datenrettung",
		short: "Laufwerke verschlüsselt übers Netzwerk freigeben (nur lesend) – Rettung von einem anderen Rechner",
		usage: `serve [GERÄT …] [--listen :7777] [--all]
       Auf dem Rettungsrechner dann z. B.:
         fpt rescue "fpt://192.168.1.20:7777/0?fp=…&token=…" sicherung.img
         fpt undelete "fpt://…/0?fp=…" --out gerettet     (Schlüssel auch über FPT_TOKEN)`, run: cmdServe})
}

func cmdServe(args []string) error {
	c := find("serve")
	fs := flags(c)
	listen := fs.String("listen", ":7777", "Adresse:Port")
	all := fs.Bool("all", false, "alle Laufwerke freigeben")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	paths := pos
	if *all || len(paths) == 0 {
		list, _, err := listDrives(false) // Loop-/Snap-Geräte nur, wenn per Einstellung gewünscht
		if err != nil {
			return err
		}
		paths = nil
		for _, d := range list {
			paths = append(paths, d.Path)
		}
	}
	var devs []disk.Device
	var infos []netdisk.DevInfo
	for i, p := range paths {
		d, err := disk.Open(p, disk.OpenOptions{Direct: disk.IsDeviceTarget(p)})
		if err != nil {
			ui.Warn("%s: %v", p, err)
			continue
		}
		defer d.Close()
		inf := disk.InfoFor(p)
		devs = append(devs, d)
		infos = append(infos, netdisk.DevInfo{Index: len(infos), Path: d.Path(), Model: inf.Model, Serial: inf.Serial, Size: d.Size(), Sector: d.SectorSize()})
		_ = i
	}
	if len(devs) == 0 {
		return fmt.Errorf("keine Laufwerke freigegeben (Rechte?)")
	}
	s, err := netdisk.NewServer(devs, infos)
	if err != nil {
		return err
	}
	s.Log = func(f string, a ...interface{}) { ui.Warn(f, a...) }
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	ui.Header("Netzwerkfreigabe aktiv (nur lesend, TLS-verschlüsselt)")
	port := ln.Addr().(*net.TCPAddr).Port
	addrs := localIPs()
	for _, inf := range infos {
		ui.Printf("  [%d] %s  %s  %s\n", inf.Index, inf.Path, ui.SI(inf.Size), inf.Model)
	}
	ui.Printf("\n  Zugangsschlüssel: %s\n  Fingerabdruck:    %s\n\n  Adresse(n) für den Rettungsrechner:\n", ui.Bold(s.Token), s.Fingerprint)
	for _, ip := range addrs {
		ui.Printf("    fpt://%s:%d/0?fp=%s&token=%s\n", ip, port, s.Fingerprint, s.Token)
	}
	ui.Info("Beenden mit Strg+C. Nur in vertrauenswürdigen Netzen verwenden.")
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for range t.C {
			if stopped() {
				close(stop)
				return
			}
		}
	}()
	err = s.ServeListener(ln, stop)
	ui.Info("Übertragen: %s", ui.SI(s.BytesServed()))
	return err
}

func localIPs() []string {
	var out []string
	ifs, _ := net.InterfaceAddrs()
	for _, a := range ifs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			out = append(out, ipn.IP.String())
		}
	}
	if len(out) == 0 {
		out = []string{"127.0.0.1"}
	}
	return out
}
