#!/usr/bin/env bash
# Baut die Android-App (fpt-fernbedienung.apk) ohne Gradle: aapt2, javac, d8 (bzw. dx), zipalign, apksigner.
# Werkzeuge: Android-SDK ($ANDROID_HOME, z. B. GitHub-Runner) oder Ubuntu-Pakete
# (apt-get install aapt apksigner zipalign android-sdk-platform-23 android-framework-res dalvik-exchange default-jdk).
#
#   VERSION=2.8.0 android/build.sh            → dist/fpt-fernbedienung.apk
#   Signieren (Veröffentlichung): ANDROID_KEYSTORE=pfad.jks ANDROID_KEYSTORE_PASS=…  (Schlüsselname „fpt“)
#   Ohne Schlüssel: Testschlüssel (android/test-signing.jks wird erzeugt) – Updates nur zwischen Testfassungen.
#   DEBUG=1: debugfähige Fassung (für den Emulator-Test der Selbst-Aktualisierung).
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
A="$ROOT/android"
VERSION=${VERSION:-$(sed -n 's/.*Version = "\(.*\)".*/\1/p' "$ROOT/version.go")}
OUT=${OUT:-$ROOT/dist/fpt-fernbedienung.apk}
W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT

if [ -n "${ANDROID_HOME:-}" ] && [ -d "$ANDROID_HOME/build-tools" ]; then
  BT=$(ls -d "$ANDROID_HOME"/build-tools/* | sort -V | tail -1)
  PLAT=$(ls -d "$ANDROID_HOME"/platforms/android-* | sort -V | tail -1)/android.jar
  AAPT2=$BT/aapt2 D8=$BT/d8 ZIPALIGN=$BT/zipalign APKSIGNER=$BT/apksigner RESI=$PLAT
else # Ubuntu: Klassen von API 23, Ressourcen-IDs aus framework-res (Android 14, Paket android-framework-res)
  PLAT=/usr/lib/android-sdk/platforms/android-23/android.jar
  AAPT2=aapt2 D8= ZIPALIGN=zipalign APKSIGNER=apksigner RESI=/usr/share/android-framework-res/framework-res.apk
fi
[ -f "$PLAT" ] || { echo "android.jar fehlt ($PLAT)" >&2; exit 1; }

# QR-Leser ZXing (Apache-2.0) von Maven Central, Prüfsumme fest (android/zxing.sha256)
ZX="$A/.cache/zxing-core-3.5.3.jar"
if [ ! -f "$ZX" ]; then
  mkdir -p "$(dirname "$ZX")"
  curl -fsSL -o "$ZX.tmp" https://repo1.maven.org/maven2/com/google/zxing/core/3.5.3/core-3.5.3.jar
  mv "$ZX.tmp" "$ZX"
fi
[ "$(sha256sum "$ZX" | cut -d' ' -f1)" = "$(cat "$A/zxing.sha256")" ] || { rm -f "$ZX"; echo "ZXing: Prüfsumme falsch" >&2; exit 1; }

IFS=. read -r MA MI PA <<<"${VERSION%%-*}"
CODE=$(( ${MA:-0} * 10000 + ${MI:-0} * 100 + ${PA:-0} ))
[ "$CODE" -gt 0 ] || CODE=1

"$AAPT2" compile --dir "$A/res" -o "$W/res.zip"
mkdir -p "$W/gen" "$W/classes" "$W/dex"
"$AAPT2" link -o "$W/base.apk" -I "$RESI" --manifest "$A/AndroidManifest.xml" --java "$W/gen" \
  --min-sdk-version 26 --target-sdk-version 34 --version-code "$CODE" --version-name "$VERSION" \
  ${DEBUG:+--debug-mode} "$W/res.zip"
javac -nowarn -Xlint:-options -encoding UTF-8 -source 8 -target 8 -bootclasspath "$PLAT" -cp "$ZX" -d "$W/classes" \
  $(find "$A/src" "$W/gen" -name '*.java')
if [ -n "$D8" ]; then
  "$D8" --release --min-api 26 --lib "$PLAT" --output "$W/dex" $(find "$W/classes" -name '*.class') "$ZX"
else
  dalvik-exchange --dex --min-sdk-version=26 --output="$W/dex/classes.dex" "$W/classes" "$ZX"
fi
cp "$W/base.apk" "$W/unsigned.apk"
(cd "$W/dex" && zip -q -X "$W/unsigned.apk" classes*.dex)
"$ZIPALIGN" -p -f 4 "$W/unsigned.apk" "$W/aligned.apk"

KS=${ANDROID_KEYSTORE:-}
PASS=${ANDROID_KEYSTORE_PASS:-}
if [ -z "$KS" ]; then
  KS="$A/test-signing.jks" PASS=fpt-test-only
  [ -f "$KS" ] || keytool -genkeypair -keystore "$KS" -storepass "$PASS" -keypass "$PASS" -alias fpt -keyalg EC -groupname secp256r1 \
    -validity 10000 -dname "CN=fpt Testschluessel" >/dev/null 2>&1
  echo "Hinweis: mit Testschlüssel signiert (nicht für Veröffentlichungen)" >&2
fi
mkdir -p "$(dirname "$OUT")"
FPT_KS_PASS="$PASS" "$APKSIGNER" sign --ks "$KS" --ks-key-alias fpt --ks-pass env:FPT_KS_PASS --key-pass env:FPT_KS_PASS \
  --min-sdk-version 26 --out "$OUT" "$W/aligned.apk"
"$APKSIGNER" verify "$OUT"
echo "Fertig: $OUT ($VERSION, Code $CODE, $(du -h "$OUT" | cut -f1))"
