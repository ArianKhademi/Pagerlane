#!/usr/bin/env bash
# Convert a recorded walkthrough video to a README GIF (two-pass palette).
#   scripts/make-gif.sh input.webm docs/img/walkthrough.gif [width] [fps]
set -euo pipefail
in="$1" out="$2" width="${3:-960}" fps="${4:-8}"
command -v ffmpeg >/dev/null || { echo "error: ffmpeg is required" >&2; exit 1; }
mkdir -p "$(dirname "$out")"
tmp="$(mktemp -d)"; pal="$tmp/palette.png"   # portable (BSD and GNU mktemp)
ffmpeg -v error -y -i "$in" -vf "fps=$fps,scale=$width:-1:flags=lanczos,palettegen=stats_mode=diff" "$pal"
ffmpeg -v error -y -i "$in" -i "$pal" -lavfi "fps=$fps,scale=$width:-1:flags=lanczos[x];[x][1:v]paletteuse=dither=bayer:bayer_scale=4" "$out"
rm -rf "$tmp"
dur="$(ffprobe -v error -show_entries format=duration -of csv=p=0 "$in")"
echo "wrote $out ($(du -h "$out" | cut -f1), ${dur}s from $in)"
