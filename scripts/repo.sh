#!/usr/bin/env bash
# Paketquellen für apt (Debian, Ubuntu, Mint …) und dnf/zypper (Fedora, openSUSE …) aus den
# Paketen einer Veröffentlichung – signiert mit GPG, zum Bereitstellen über GitHub Pages.
# Dazu die Startseite (scripts/startseite.html); die Befehle zum Einrichten stehen auf pakete.html.
# Aufruf: scripts/repo.sh PAKETORDNER ZIELORDNER GPG-SCHLÜSSEL BASIS-URL
#   z. B. scripts/repo.sh dist/pakete site ABCD1234 https://flexit01.github.io/Festplatten
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
in=$(cd "$1" && pwd); mkdir -p "$2"; out=$(cd "$2" && pwd); key=$3; base=${4%/}
gpgs() { gpg --batch --yes --pinentry-mode loopback --local-user "$key" "$@"; }

# --- apt -------------------------------------------------------------------------------------
mkdir -p "$out/apt/pool/main"
cp "$in"/*.deb "$out/apt/pool/main/"
cd "$out/apt"
archs="amd64 arm64 i386 armhf"
for a in $archs; do
  d=dists/stable/main/binary-$a
  mkdir -p "$d"
  apt-ftparchive --arch "$a" packages pool > "$d/Packages"
  gzip -9nkf "$d/Packages"
done
apt-ftparchive \
  -o APT::FTPArchive::Release::Origin=FleXIT01 \
  -o APT::FTPArchive::Release::Label=Festplatten-Toolkit \
  -o APT::FTPArchive::Release::Suite=stable \
  -o APT::FTPArchive::Release::Codename=stable \
  -o "APT::FTPArchive::Release::Architectures=$archs" \
  -o APT::FTPArchive::Release::Components=main \
  -o "APT::FTPArchive::Release::Description=Festplatten-Toolkit (fpt)" \
  release dists/stable > dists/stable/Release
gpgs --armor --detach-sign -o dists/stable/Release.gpg dists/stable/Release
gpgs --clearsign -o dists/stable/InRelease dists/stable/Release

# --- rpm -------------------------------------------------------------------------------------
mkdir -p "$out/rpm"
cp "$in"/*.rpm "$out/rpm/"
cd "$out/rpm"
createrepo_c --quiet --no-database --simple-md-filenames .
gpgs --armor --detach-sign -o repodata/repomd.xml.asc repodata/repomd.xml
cat > fpt.repo <<EOF
[fpt]
name=Festplatten-Toolkit
baseurl=$base/rpm
enabled=1
gpgcheck=0
repo_gpgcheck=1
gpgkey=$base/fpt.asc
EOF

# --- Schlüssel und Anleitung -----------------------------------------------------------------
gpg --batch --export "$key" > "$out/fpt.gpg"
gpg --batch --armor --export "$key" > "$out/fpt.asc"
fp=$(gpg --batch --with-colons --fingerprint "$key" | awk -F: '/^fpr/ {print $10; exit}')
cat > "$out/pakete.html" <<EOF
<!DOCTYPE html>
<html lang="de"><head><meta charset="utf-8"><title>Festplatten-Toolkit – Paketquellen</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{font-family:system-ui,sans-serif;max-width:52rem;margin:2rem auto;padding:0 1rem;line-height:1.5}
pre{background:#f3f3f3;padding:.8rem;overflow-x:auto;border-radius:6px}</style></head><body>
<h1>Festplatten-Toolkit (fpt) – Paketquellen</h1>
<p>Einmal einrichten, danach kommt fpt mit den normalen Systemaktualisierungen.</p>
<h2>Ubuntu, Debian, Linux Mint</h2>
<pre>sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL $base/fpt.gpg | sudo tee /etc/apt/keyrings/fpt.gpg &gt; /dev/null
echo "deb [signed-by=/etc/apt/keyrings/fpt.gpg] $base/apt stable main" | sudo tee /etc/apt/sources.list.d/fpt.list
sudo apt update &amp;&amp; sudo apt install fpt</pre>
<h2>Fedora, RHEL, Rocky, Alma</h2>
<pre>sudo curl -fsSL -o /etc/yum.repos.d/fpt.repo $base/rpm/fpt.repo
sudo dnf install fpt</pre>
<h2>openSUSE</h2>
<pre>sudo zypper addrepo $base/rpm/fpt.repo
sudo zypper install fpt</pre>
<p>Schlüssel-Fingerabdruck: <code>$fp</code></p>
<p><a href="https://github.com/FleXIT01/Festplatten">Projekt auf GitHub</a></p>
</body></html>
EOF
# --- Startseite ------------------------------------------------------------------------------
cp "$here/startseite.html" "$out/index.html"
cp "$here/../docs/bilder/01-uebersicht.png" "$here/../docs/bilder/01-uebersicht-en.png" "$out/"
touch "$out/.nojekyll"
echo "Paketquellen in $out (Schlüssel $fp)"
