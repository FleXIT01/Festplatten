#!/usr/bin/env bash
# Macht aus der Demo-Aufnahme (scripts/demo/demo.js) ein MP4 für YouTube/Reddit/Mastodon
# und ein kleines GIF für die README.
#
# Aufruf: scripts/demo/schnitt.sh ORDNER [de|en]
#   ORDNER/demo-<lang>.webm  →  ORDNER/fpt-demo-<lang>.mp4 und ORDNER/fpt-demo-<lang>.gif
# Braucht: ffmpeg
set -euo pipefail
dir=${1:?Ordner der Aufnahme angeben}
lang=${2:-de}
in="$dir/demo-$lang.webm"
[ -f "$in" ] || { echo "fehlt: $in" >&2; exit 1; }

# MP4: H.264 + yuv420p läuft überall (auch Safari, Handys, Messenger)
ffmpeg -loglevel error -y -i "$in" -c:v libx264 -preset slow -crf 22 -pix_fmt yuv420p -movflags +faststart -an "$dir/fpt-demo-$lang.mp4"

# GIF: 880 px breit, 8 Bilder/s, eigene Farbpalette (sonst wird Text unscharf)
pal="$dir/.palette-$lang.png"
f="fps=8,scale=880:-1:flags=lanczos"
ffmpeg -loglevel error -y -i "$in" -vf "$f,palettegen=max_colors=96:stats_mode=diff" "$pal"
ffmpeg -loglevel error -y -i "$in" -i "$pal" -lavfi "$f[x];[x][1:v]paletteuse=dither=bayer:bayer_scale=5:diff_mode=rectangle" "$dir/fpt-demo-$lang.gif"
rm -f "$pal"

ls -l "$dir/fpt-demo-$lang.mp4" "$dir/fpt-demo-$lang.gif"
