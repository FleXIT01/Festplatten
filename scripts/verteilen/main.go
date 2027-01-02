// Command verteilen erzeugt aus einer Veröffentlichung (SHA256SUMS.txt) die Beschreibungen für
// Paketmanager: Homebrew-Formel, Scoop-Manifest, winget-Manifeste, Chocolatey-Paket, AUR-PKGBUILD
// und snapcraft.yaml. Alle Downloads zeigen auf die GitHub-Veröffentlichung und sind mit der
// SHA-256-Prüfsumme aus SHA256SUMS.txt festgelegt.
//
//	go run ./scripts/verteilen -version 2.9.0 -sums SHA256SUMS.txt -out verteilen
package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
)

const (
	repo     = "FleXIT01/Festplatten"
	homepage = "https://github.com/FleXIT01/Festplatten"
	descDE   = "Festplatten sicher löschen, Daten retten, sichern, klonen, partitionieren und prüfen"
	descEN   = "Securely wipe drives, recover data, back up, clone, partition and check drives"
	wingetID = "FleXIT01.Festplatten-Toolkit"
)

type data struct {
	License                                           string // Lizenztext, liegt dem Chocolatey-Paket bei
	Version, Repo, Homepage, DescDE, DescEN, WingetID string
	Sum                                               map[string]string // Dateiname → SHA-256
	Desktop, Icon                                     string            // SHA-256 der Begleitdateien aus dem Quellcode
	Base, Raw                                         string            // Download-Adressen (für Tests ersetzbar)
}

func (d data) URL(asset string) string {
	if d.Base != "" {
		return d.Base + "/" + asset
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", d.Repo, d.Version, asset)
}

func (d data) S(asset string) string {
	s, ok := d.Sum[asset]
	if !ok {
		panic("fehlt in SHA256SUMS.txt: " + asset)
	}
	return s
}

// DL: Download-Ordner der Programme
func (d data) DL() string {
	if d.Base != "" {
		return d.Base
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s", d.Repo, d.Version)
}

// RawURL: Datei aus dem Quellcode zum Tag der Veröffentlichung
func (d data) RawURL(path string) string {
	if d.Raw != "" {
		return d.Raw + "/" + path
	}
	return fmt.Sprintf("https://raw.githubusercontent.com/%s/v%s/%s", d.Repo, d.Version, path)
}

// Upper: winget erwartet Prüfsummen in Großbuchstaben
func (d data) Upper(asset string) string { return strings.ToUpper(d.S(asset)) }

func readSums(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) == 2 && len(fs[0]) == 64 {
			m[strings.TrimPrefix(fs[1], "*")] = strings.ToLower(fs[0])
		}
	}
	return m, sc.Err()
}

func fileSum(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

// needed: alle Dateien, die die Beschreibungen verwenden
var needed = []string{
	"fpt-macos-arm64", "fpt-macos-amd64", "fpt-linux-amd64", "fpt-linux-arm64", "fpt-linux-armv7",
	"fpt-windows-amd64.exe", "fpt-windows-arm64.exe", "fpt-gui-windows-amd64.exe", "fpt-gui-windows-arm64.exe",
}

func generate(d data, out string) ([]string, error) {
	for _, n := range needed {
		if d.Sum[n] == "" {
			return nil, fmt.Errorf("fehlt in SHA256SUMS.txt: %s", n)
		}
	}
	wdir := filepath.Join("winget", "manifests", "f", "FleXIT01", "Festplatten-Toolkit", d.Version)
	files := map[string]string{
		"Formula/fpt.rb":                                   formula,
		"bucket/fpt.json":                                  scoop,
		filepath.Join(wdir, wingetID+".yaml"):              wingetVersion,
		filepath.Join(wdir, wingetID+".installer.yaml"):    wingetInstaller,
		filepath.Join(wdir, wingetID+".locale.en-US.yaml"): wingetLocaleEN,
		filepath.Join(wdir, wingetID+".locale.de-DE.yaml"): wingetLocaleDE,
		"chocolatey/festplatten-toolkit.nuspec":            chocoNuspec,
		"chocolatey/tools/chocolateyinstall.ps1":           chocoInstall,
		"chocolatey/tools/chocolateyuninstall.ps1":         chocoUninstall,
		"chocolatey/tools/VERIFICATION.txt":                chocoVerification,
		"chocolatey/packen.ps1":                            chocoPack,
		"chocolatey/hochladen.ps1":                         chocoPush,
		"aur/PKGBUILD":                                     pkgbuild,
		"aur/.SRCINFO":                                     srcinfo,
		"snap/snapcraft.yaml":                              snapcraft,
	}
	var names []string
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t, err := template.New(n).Parse(files[n])
		if err != nil {
			return nil, fmt.Errorf("%s: %v", n, err)
		}
		var b strings.Builder
		if err := t.Execute(&b, d); err != nil {
			return nil, fmt.Errorf("%s: %v", n, err)
		}
		p := filepath.Join(out, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
			return nil, err
		}
	}
	// Chocolatey: Fensterprogramm ohne Konsolenfenster starten (.gui-Markierung für den Shim)
	if err := os.WriteFile(filepath.Join(out, "chocolatey/tools/Festplatten-Toolkit.exe.gui"), nil, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(out, "chocolatey/tools/LICENSE.txt"), []byte(d.License), 0o644); err != nil {
		return nil, err
	}
	return names, nil
}

func main() {
	version := flag.String("version", "", "Version ohne v, z. B. 2.9.0")
	sums := flag.String("sums", "SHA256SUMS.txt", "Prüfsummen der Veröffentlichung")
	out := flag.String("out", "verteilen", "Zielordner")
	src := flag.String("src", ".", "Quellcode-Ordner (für Menüeintrag und Symbol)")
	base := flag.String("base", "", "Download-Adresse der Programme (nur für Tests; Standard: GitHub-Veröffentlichung)")
	raw := flag.String("raw", "", "Download-Adresse der Quellcode-Dateien (nur für Tests)")
	flag.Parse()
	if *version == "" {
		fmt.Fprintln(os.Stderr, "-version fehlt")
		os.Exit(2)
	}
	m, err := readSums(*sums)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	desk, err1 := fileSum(filepath.Join(*src, "packaging/festplatten-toolkit.desktop"))
	icon, err2 := fileSum(filepath.Join(*src, "internal/app/web/icon.png"))
	if err1 != nil || err2 != nil {
		fmt.Fprintln(os.Stderr, "Begleitdateien fehlen:", err1, err2)
		os.Exit(1)
	}
	lic, err := os.ReadFile(filepath.Join(*src, "LICENSE"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	d := data{License: string(lic), Version: strings.TrimPrefix(*version, "v"), Repo: repo, Homepage: homepage, DescDE: descDE, DescEN: descEN,
		WingetID: wingetID, Sum: m, Desktop: desk, Icon: icon, Base: strings.TrimSuffix(*base, "/"), Raw: strings.TrimSuffix(*raw, "/")}
	names, err := generate(d, *out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, n := range names {
		fmt.Println(filepath.Join(*out, n))
	}
}

const formula = `# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "{{.DescEN}}"
  homepage "{{.Homepage}}"
  version "{{.Version}}"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "{{.URL "fpt-macos-arm64"}}"
      sha256 "{{.S "fpt-macos-arm64"}}"
    end
    on_intel do
      url "{{.URL "fpt-macos-amd64"}}"
      sha256 "{{.S "fpt-macos-amd64"}}"
    end
  end

  on_linux do
    on_arm do
      url "{{.URL "fpt-linux-arm64"}}"
      sha256 "{{.S "fpt-linux-arm64"}}"
    end
    on_intel do
      url "{{.URL "fpt-linux-amd64"}}"
      sha256 "{{.S "fpt-linux-amd64"}}"
    end
  end

  def install
    f = Dir["fpt-*"].first
    chmod 0755, f
    bin.install f => "fpt"
    generate_completions_from_executable(bin/"fpt", "completion")
    (man1/"fpt.1").write Utils.safe_popen_read(bin/"fpt", "man")
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/fpt --version")
    assert_match "backup", shell_output("#{bin}/fpt __complete back")
  end
end
`

const scoop = `{
    "version": "{{.Version}}",
    "description": "{{.DescEN}}",
    "homepage": "{{.Homepage}}",
    "license": "Apache-2.0",
    "architecture": {
        "64bit": {
            "url": [
                "{{.URL "fpt-windows-amd64.exe"}}#/fpt.exe",
                "{{.URL "fpt-gui-windows-amd64.exe"}}#/Festplatten-Toolkit.exe"
            ],
            "hash": [
                "{{.S "fpt-windows-amd64.exe"}}",
                "{{.S "fpt-gui-windows-amd64.exe"}}"
            ]
        },
        "arm64": {
            "url": [
                "{{.URL "fpt-windows-arm64.exe"}}#/fpt.exe",
                "{{.URL "fpt-gui-windows-arm64.exe"}}#/Festplatten-Toolkit.exe"
            ],
            "hash": [
                "{{.S "fpt-windows-arm64.exe"}}",
                "{{.S "fpt-gui-windows-arm64.exe"}}"
            ]
        }
    },
    "bin": "fpt.exe",
    "shortcuts": [
        [
            "Festplatten-Toolkit.exe",
            "Festplatten-Toolkit"
        ]
    ],
    "checkver": {
        "github": "https://github.com/{{.Repo}}"
    },
    "autoupdate": {
        "architecture": {
            "64bit": {
                "url": [
                    "https://github.com/{{.Repo}}/releases/download/v$version/fpt-windows-amd64.exe#/fpt.exe",
                    "https://github.com/{{.Repo}}/releases/download/v$version/fpt-gui-windows-amd64.exe#/Festplatten-Toolkit.exe"
                ]
            },
            "arm64": {
                "url": [
                    "https://github.com/{{.Repo}}/releases/download/v$version/fpt-windows-arm64.exe#/fpt.exe",
                    "https://github.com/{{.Repo}}/releases/download/v$version/fpt-gui-windows-arm64.exe#/Festplatten-Toolkit.exe"
                ]
            }
        },
        "hash": {
            "url": "https://github.com/{{.Repo}}/releases/download/v$version/SHA256SUMS.txt"
        }
    }
}
`

const wingetVersion = `# yaml-language-server: $schema=https://aka.ms/winget-manifest.version.1.28.0.schema.json
PackageIdentifier: {{.WingetID}}
PackageVersion: {{.Version}}
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.28.0
`

const wingetInstaller = `# yaml-language-server: $schema=https://aka.ms/winget-manifest.installer.1.28.0.schema.json
PackageIdentifier: {{.WingetID}}
PackageVersion: {{.Version}}
InstallerType: portable
Commands:
- fpt
Installers:
- Architecture: x64
  InstallerUrl: {{.URL "fpt-windows-amd64.exe"}}
  InstallerSha256: {{.Upper "fpt-windows-amd64.exe"}}
- Architecture: arm64
  InstallerUrl: {{.URL "fpt-windows-arm64.exe"}}
  InstallerSha256: {{.Upper "fpt-windows-arm64.exe"}}
ManifestType: installer
ManifestVersion: 1.28.0
`

const wingetLocaleEN = `# yaml-language-server: $schema=https://aka.ms/winget-manifest.defaultLocale.1.28.0.schema.json
PackageIdentifier: {{.WingetID}}
PackageVersion: {{.Version}}
PackageLocale: en-US
Publisher: FleXIT01
PublisherUrl: https://github.com/FleXIT01
PublisherSupportUrl: {{.Homepage}}/issues
PackageName: Festplatten-Toolkit
PackageUrl: {{.Homepage}}
License: Apache-2.0
LicenseUrl: {{.Homepage}}/blob/main/LICENSE
ShortDescription: {{.DescEN}}
Description: One portable program to securely wipe drives (with signed certificates), recover deleted files, back up and restore drives, clone, resize partitions and check drive health. Run "fpt gui" for the graphical interface.
Moniker: fpt
Tags:
- backup
- data-recovery
- disk
- partition
- secure-erase
- ssd
ReleaseNotesUrl: {{.Homepage}}/releases/tag/v{{.Version}}
ManifestType: defaultLocale
ManifestVersion: 1.28.0
`

const wingetLocaleDE = `# yaml-language-server: $schema=https://aka.ms/winget-manifest.locale.1.28.0.schema.json
PackageIdentifier: {{.WingetID}}
PackageVersion: {{.Version}}
PackageLocale: de-DE
Publisher: FleXIT01
PackageName: Festplatten-Toolkit
License: Apache-2.0
ShortDescription: {{.DescDE}}
Description: Ein einziges, portables Programm, um Laufwerke sicher zu löschen (mit signiertem Zertifikat), gelöschte Dateien zu retten, Laufwerke zu sichern und wiederherzustellen, zu klonen, Partitionen zu ändern und den Zustand zu prüfen. Mit „fpt gui“ startet die Oberfläche.
ManifestType: locale
ManifestVersion: 1.28.0
`

// Der Name „fpt“ gehört auf Chocolatey schon einem anderen Programm (Flexera Policy Tool).
const chocoNuspec = `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://schemas.microsoft.com/packaging/2015/06/nuspec.xsd">
  <metadata>
    <id>festplatten-toolkit</id>
    <version>{{.Version}}</version>
    <title>Festplatten-Toolkit</title>
    <authors>FleXIT01</authors>
    <owners>FleXIT01</owners>
    <projectUrl>{{.Homepage}}</projectUrl>
    <projectSourceUrl>{{.Homepage}}/tree/main</projectSourceUrl>
    <packageSourceUrl>{{.Homepage}}/tree/main/scripts/verteilen</packageSourceUrl>
    <bugTrackerUrl>{{.Homepage}}/issues</bugTrackerUrl>
    <docsUrl>{{.Homepage}}/blob/main/docs/ANLEITUNG.md</docsUrl>
    <licenseUrl>{{.Homepage}}/blob/main/LICENSE</licenseUrl>
    <requireLicenseAcceptance>false</requireLicenseAcceptance>
    <iconUrl>https://cdn.jsdelivr.net/gh/{{.Repo}}@v{{.Version}}/internal/app/web/icon-192.png</iconUrl>
    <releaseNotes>{{.Homepage}}/releases/tag/v{{.Version}}</releaseNotes>
    <tags>disk wipe secure-erase data-recovery backup clone partition ssd nvme</tags>
    <summary>{{.DescEN}}</summary>
    <description>One portable program to securely wipe drives (with signed certificates), recover deleted files, back up and restore drives, clone, resize partitions and check drive health. "fpt" is the command line, "Festplatten-Toolkit" opens the graphical interface.</description>
  </metadata>
  <files>
    <file src="tools\**" target="tools" />
  </files>
</package>
`

// Die Programme stecken im Paket (packen.ps1 holt sie und prüft sie): Beim Installieren wird nichts nachgeladen,
// und die automatische Prüfung von Chocolatey hat keinen Download zu beanstanden.
const chocoInstall = `$ErrorActionPreference = 'Stop'
$tools = Split-Path -Parent $MyInvocation.MyCommand.Definition
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
# Keep only the programs for this computer; Chocolatey creates a shim for every .exe that remains.
Move-Item -Path (Join-Path $tools "$arch\*.exe") -Destination $tools -Force
Remove-Item -Path (Join-Path $tools 'amd64'), (Join-Path $tools 'arm64') -Recurse -Force
Install-ChocolateyShortcut -ShortcutFilePath (Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Festplatten-Toolkit.lnk') -TargetPath (Join-Path $tools 'Festplatten-Toolkit.exe')
`

const chocoUninstall = `$ErrorActionPreference = 'Stop'
$link = Join-Path ([Environment]::GetFolderPath('CommonPrograms')) 'Festplatten-Toolkit.lnk'
if (Test-Path $link) { Remove-Item $link -Force }
`

const chocoVerification = `VERIFICATION

The programs in this package are the unmodified files of the official release, published by the author of the software
(who also maintains this package):

  {{.Homepage}}/releases/tag/v{{.Version}}

To verify them, download the files below and compare the SHA-256 checksums, for example with
  Get-FileHash FILE -Algorithm SHA256

  tools\amd64\fpt.exe
    {{.URL "fpt-windows-amd64.exe"}}
    {{.S "fpt-windows-amd64.exe"}}
  tools\amd64\Festplatten-Toolkit.exe
    {{.URL "fpt-gui-windows-amd64.exe"}}
    {{.S "fpt-gui-windows-amd64.exe"}}
  tools\arm64\fpt.exe
    {{.URL "fpt-windows-arm64.exe"}}
    {{.S "fpt-windows-arm64.exe"}}
  tools\arm64\Festplatten-Toolkit.exe
    {{.URL "fpt-gui-windows-arm64.exe"}}
    {{.S "fpt-gui-windows-arm64.exe"}}

The installation keeps only the two programs for your computer (moved to tools\).
LICENSE.txt is taken from {{.Homepage}}/blob/v{{.Version}}/LICENSE
`

const chocoPack = `# Holt die Programme der Veröffentlichung, prüft die Prüfsummen und baut das Paket. Nicht Teil des Pakets.
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
Set-Location $PSScriptRoot
$dateien = @(
  @('amd64\fpt.exe', '{{.URL "fpt-windows-amd64.exe"}}', '{{.S "fpt-windows-amd64.exe"}}'),
  @('amd64\Festplatten-Toolkit.exe', '{{.URL "fpt-gui-windows-amd64.exe"}}', '{{.S "fpt-gui-windows-amd64.exe"}}'),
  @('arm64\fpt.exe', '{{.URL "fpt-windows-arm64.exe"}}', '{{.S "fpt-windows-arm64.exe"}}'),
  @('arm64\Festplatten-Toolkit.exe', '{{.URL "fpt-gui-windows-arm64.exe"}}', '{{.S "fpt-gui-windows-arm64.exe"}}')
)
foreach ($d in $dateien) {
  $ziel = Join-Path "$PSScriptRoot\tools" $d[0]
  New-Item -ItemType Directory -Force (Split-Path $ziel) | Out-Null
  Invoke-WebRequest $d[1] -OutFile $ziel -UseBasicParsing
  if ((Get-FileHash $ziel -Algorithm SHA256).Hash -ne $d[2]) { throw "Prüfsumme falsch: $($d[1])" }
}
choco pack festplatten-toolkit.nuspec
if ($LASTEXITCODE) { throw "choco pack: $LASTEXITCODE" }
`

const chocoPush = `# Lädt das Paket zu Chocolatey hoch (Schlüssel in CHOCO_API_KEY). Nicht Teil des Pakets.
# Solange noch keine Version freigegeben ist, nimmt Chocolatey keine weitere an. choco meldet dann nur „403 (Forbidden)“, wie
# bei einem falschen Schlüssel. Beim Release ist das ein Hinweis, beim gezielten Nachreichen (NUR=chocolatey) ein Fehler.
$paket = (Get-ChildItem (Join-Path $PSScriptRoot '*.nupkg')).FullName
$aus = (choco push $paket --source https://push.chocolatey.org/ --api-key $env:CHOCO_API_KEY 2>&1 | Out-String)
$code = $LASTEXITCODE
Write-Output $aus
if ($code -and $aus -match '\b403\b') {
  $art = if ($env:NUR -eq 'chocolatey') { 'error' } else { 'warning' }
  Write-Output "::${art}::Chocolatey nimmt {{.Version}} nicht an (403). Meist wartet dort noch eine frühere Version auf Freigabe: danach nachreichen (Actions, Verteilen, Run workflow, Tag v{{.Version}}, chocolatey). Sonst CHOCO_API_KEY prüfen."
  if ($art -eq 'warning') { exit 0 }
}
exit $code
`

const pkgbuild = `# Maintainer: FleXIT01 <284653808+FleXIT01@users.noreply.github.com>
# Erzeugt von scripts/verteilen im Festplatten-Toolkit – nicht von Hand ändern.
pkgname=fpt-bin
pkgver={{.Version}}
pkgrel=1
pkgdesc="{{.DescEN}}"
arch=('x86_64' 'aarch64' 'armv7h')
url="{{.Homepage}}"
license=('Apache-2.0')
provides=('fpt')
conflicts=('fpt')
options=('!strip' '!debug')
source=("festplatten-toolkit-${pkgver}.desktop::{{.RawURL "packaging/festplatten-toolkit.desktop"}}"
        "festplatten-toolkit-${pkgver}.png::{{.RawURL "internal/app/web/icon.png"}}")
source_x86_64=("fpt-${pkgver}-amd64::{{.URL "fpt-linux-amd64"}}")
source_aarch64=("fpt-${pkgver}-arm64::{{.URL "fpt-linux-arm64"}}")
source_armv7h=("fpt-${pkgver}-armv7::{{.URL "fpt-linux-armv7"}}")
sha256sums=('{{.Desktop}}'
            '{{.Icon}}')
sha256sums_x86_64=('{{.S "fpt-linux-amd64"}}')
sha256sums_aarch64=('{{.S "fpt-linux-arm64"}}')
sha256sums_armv7h=('{{.S "fpt-linux-armv7"}}')

package() {
  case "$CARCH" in
    x86_64) _b=amd64 ;;
    aarch64) _b=arm64 ;;
    armv7h) _b=armv7 ;;
  esac
  install -Dm755 "fpt-${pkgver}-${_b}" "$pkgdir/usr/bin/fpt"
  install -Dm644 "festplatten-toolkit-${pkgver}.desktop" "$pkgdir/usr/share/applications/festplatten-toolkit.desktop"
  install -Dm644 "festplatten-toolkit-${pkgver}.png" "$pkgdir/usr/share/icons/hicolor/512x512/apps/festplatten-toolkit.png"
  install -d "$pkgdir/usr/share/bash-completion/completions" "$pkgdir/usr/share/zsh/site-functions" \
    "$pkgdir/usr/share/fish/vendor_completions.d" "$pkgdir/usr/share/man/man1" "$pkgdir/usr/share/fpt"
  "$pkgdir/usr/bin/fpt" completion bash > "$pkgdir/usr/share/bash-completion/completions/fpt"
  "$pkgdir/usr/bin/fpt" completion zsh > "$pkgdir/usr/share/zsh/site-functions/_fpt"
  "$pkgdir/usr/bin/fpt" completion fish > "$pkgdir/usr/share/fish/vendor_completions.d/fpt.fish"
  "$pkgdir/usr/bin/fpt" man --date "${pkgver}" | gzip -9n > "$pkgdir/usr/share/man/man1/fpt.1.gz"
  echo archlinux > "$pkgdir/usr/share/fpt/paket"
}
`

const srcinfo = `pkgbase = fpt-bin
	pkgdesc = {{.DescEN}}
	pkgver = {{.Version}}
	pkgrel = 1
	url = {{.Homepage}}
	arch = x86_64
	arch = aarch64
	arch = armv7h
	license = Apache-2.0
	provides = fpt
	conflicts = fpt
	options = !strip
	options = !debug
	source = festplatten-toolkit-{{.Version}}.desktop::{{.RawURL "packaging/festplatten-toolkit.desktop"}}
	source = festplatten-toolkit-{{.Version}}.png::{{.RawURL "internal/app/web/icon.png"}}
	sha256sums = {{.Desktop}}
	sha256sums = {{.Icon}}
	source_x86_64 = fpt-{{.Version}}-amd64::{{.URL "fpt-linux-amd64"}}
	sha256sums_x86_64 = {{.S "fpt-linux-amd64"}}
	source_aarch64 = fpt-{{.Version}}-arm64::{{.URL "fpt-linux-arm64"}}
	sha256sums_aarch64 = {{.S "fpt-linux-arm64"}}
	source_armv7h = fpt-{{.Version}}-armv7::{{.URL "fpt-linux-armv7"}}
	sha256sums_armv7h = {{.S "fpt-linux-armv7"}}

pkgname = fpt-bin
`

// Snap: „classic“, weil fpt direkt auf Laufwerke zugreifen muss (im strengen Sandkasten nicht möglich).
// Klassische Snaps gibt Canonical erst nach einer Prüfung frei.
const snapcraft = `name: fpt
base: core24
version: '{{.Version}}'
summary: Wipe, recover, back up, clone and partition drives
description: |
  {{.DescEN}}. One program with a command line ("fpt") and a graphical
  interface in the browser ("fpt gui"). Signed erase certificates, undelete for
  many file systems, incremental backups, cloning and partition resizing.
license: Apache-2.0
website: {{.Homepage}}
issues: {{.Homepage}}/issues
grade: stable
confinement: classic

platforms:
  amd64:
  arm64:
  armhf:

parts:
  fpt:
    plugin: nil
    build-packages: [curl, ca-certificates]
    override-build: |
      case "$CRAFT_ARCH_BUILD_FOR" in
        amd64) f=fpt-linux-amd64; s={{.S "fpt-linux-amd64"}} ;;
        arm64) f=fpt-linux-arm64; s={{.S "fpt-linux-arm64"}} ;;
        armhf) f=fpt-linux-armv7; s={{.S "fpt-linux-armv7"}} ;;
      esac
      curl -fsSL -o fpt "{{.DL}}/$f"
      echo "$s  fpt" | sha256sum -c -
      install -Dm755 fpt "$CRAFT_PART_INSTALL/bin/fpt"

apps:
  fpt:
    command: bin/fpt
`
