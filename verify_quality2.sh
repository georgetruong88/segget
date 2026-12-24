#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin:/usr/local/bin
BIN=/mnt/c/dev/segget/segget-linux

echo "=== HLS height filter: quality 480p on a multi-res stream ==="
rm -f /tmp/h480.mp4
timeout 120 "$BIN" -grab -quality 480p -o /tmp/h480.mp4 "https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8" 2>&1 | tail -3 || echo "(err)"
if [ -s /tmp/h480.mp4 ]; then
  h=$(ffprobe -v error -select_streams v:0 -show_entries stream=height -of default=nw=1:nk=1 /tmp/h480.mp4 2>/dev/null)
  echo "height=$h size=$(stat -c%s /tmp/h480.mp4)"
  [ "$h" -le 480 ] && echo "HLS QUALITY 480p: OK (<=480)" || echo "HLS QUALITY: height=$h"
else echo "no file"; fi

echo; echo "=== audio mp3 on stable video (jawed) ==="
rm -f /tmp/za.mp3
timeout 90 "$BIN" -grab -quality audio -o /tmp/za.mp3 "https://www.youtube.com/watch?v=jNQXAC9IVRw" 2>&1 | tail -3 || echo "(err)"
if [ -s /tmp/za.mp3 ]; then
  codec=$(ffprobe -v error -select_streams a:0 -show_entries stream=codec_name -of default=nw=1:nk=1 /tmp/za.mp3 2>/dev/null)
  echo "codec=$codec size=$(stat -c%s /tmp/za.mp3)"
  [ "$codec" = "mp3" ] && echo "AUDIO MP3: OK" || echo "codec=$codec"
else echo "no file"; fi
