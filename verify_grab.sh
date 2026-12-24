#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin:/usr/local/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== build ==="
go vet ./... && echo vet-ok
go build -o ./segget-linux . && echo built-linux
BIN=/mnt/c/dev/segget/segget-linux

echo "=== yt-dlp ==="
(yt-dlp --version 2>/dev/null && echo "yt-dlp: binary") || (python3 -m yt_dlp --version 2>/dev/null && echo "yt-dlp: module") || echo "yt-dlp: MISSING"

echo "=== pick a reachable small mp4 ==="
CANDS=(
 "https://test-videos.co.uk/vids/bigbuckbunny/mp4/h264/360/Big_Buck_Bunny_360_10s_1MB.mp4"
 "https://download.samplelib.com/mp4/sample-5s.mp4"
 "https://sample-videos.com/video321/mp4/360/big_buck_bunny_360p_1mb.mp4"
)
VID=""
for u in "${CANDS[@]}"; do
  code=$(curl -s -m 8 -o /dev/null -w '%{http_code}' -r 0-0 "$u" 2>/dev/null || echo ERR)
  echo "  $code  $u"
  if [ "$code" = "206" ] || [ "$code" = "200" ]; then VID="$u"; break; fi
done
[ -z "$VID" ] && { echo "no reachable test video"; exit 0; }
echo "using: $VID"

echo; echo "=== -grab -list ==="
$BIN -grab -list "$VID" || true

echo; echo "=== -grab (progressive -> engine) ==="
rm -f /tmp/gv.mp4 /tmp/gv.mp4.segget
$BIN -grab -o /tmp/gv.mp4 -c 8 "$VID"
if [ -s /tmp/gv.mp4 ]; then
  echo "GRAB+ACCEL: OK  ($(stat -c%s /tmp/gv.mp4) bytes)"
  head -c12 /tmp/gv.mp4 | xxd | head -1
else
  echo "GRAB+ACCEL: FAIL (no file)"
fi

echo; echo "=== adaptive (HLS) list, best-effort ==="
HLS="https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8"
$BIN -grab -list "$HLS" 2>/dev/null | head -20 || echo "(hls list unavailable)"
