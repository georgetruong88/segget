#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin:/usr/local/bin
BIN=/mnt/c/dev/segget/segget-linux
U="https://www.youtube.com/watch?v=aqz-KE-bpKQ"  # Big Buck Bunny (has many resolutions)

echo "=== quality 360p ==="
rm -f /tmp/q360.mp4
timeout 150 "$BIN" -grab -quality 360p -o /tmp/q360.mp4 "$U" 2>&1 | tail -3 || echo "(err/timeout)"
if [ -s /tmp/q360.mp4 ]; then
  h=$(ffprobe -v error -select_streams v:0 -show_entries stream=height -of default=nw=1:nk=1 /tmp/q360.mp4 2>/dev/null)
  echo "360p result: height=$h  size=$(stat -c%s /tmp/q360.mp4)"
  [ "$h" -le 360 ] && [ "$h" -ge 240 ] && echo "QUALITY 360p: OK" || echo "QUALITY 360p: unexpected height $h"
else echo "360p: no file"; fi

echo; echo "=== quality audio (mp3) ==="
rm -f /tmp/qa.mp3
timeout 120 "$BIN" -grab -quality audio -o /tmp/qa.mp3 "$U" 2>&1 | tail -2 || echo "(err/timeout)"
if [ -s /tmp/qa.mp3 ]; then
  codec=$(ffprobe -v error -select_streams a:0 -show_entries stream=codec_name -of default=nw=1:nk=1 /tmp/qa.mp3 2>/dev/null)
  echo "audio result: codec=$codec size=$(stat -c%s /tmp/qa.mp3)"
  [ "$codec" = "mp3" ] && echo "QUALITY audio: OK (mp3)" || echo "QUALITY audio: codec=$codec"
else echo "audio: no file"; fi
