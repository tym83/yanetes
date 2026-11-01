#!/usr/bin/env bash
# Render one genuine asciicast; preserve its original timing in the .cast file.
set -euo pipefail
source_file=${1:?asciicast path required}
base=${source_file%.cast}
[[ "$base" != "$source_file" ]] || { echo 'expected a .cast file' >&2; exit 2; }
[[ ! -e "$base.gif" && ! -e "$base.mp4" ]] || { echo 'refusing to overwrite rendered media' >&2; exit 1; }
agg --font-family Menlo --font-size 16 --line-height 1.4 --theme github-dark \
  --idle-time-limit 2 --fps-cap 15 --last-frame-duration 4 "$source_file" "$base.gif"
ffmpeg -hide_banner -loglevel error -nostdin -n -ignore_loop 1 -i "$base.gif" \
  -vf 'pad=ceil(iw/2)*2:ceil(ih/2)*2,format=yuv420p' \
  -c:v libx264 -preset veryfast -crf 18 -threads 2 -movflags +faststart \
  -fps_mode vfr -an "$base.mp4"
printf '%s\n' "$base.gif" "$base.mp4"
