#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin:/usr/local/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== build ==="
go vet ./... && echo vet-ok
go build -o ./segget-linux . && echo built-linux
GOOS=windows GOARCH=amd64 go build -o ./segget.exe . && echo built-exe
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o ./SegGet.exe . && echo built-app
BIN=/mnt/c/dev/segget/segget-linux

echo; echo "=== adaptive HLS grab (delegated to yt-dlp, -N 8, 240p) ==="
rm -f /tmp/hls.mp4
timeout 120 "$BIN" -grab -f 240 -o /tmp/hls.mp4 -c 8 "https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8" || echo "(timed out or err)"
if [ -s /tmp/hls.mp4 ]; then
  sz=$(stat -c%s /tmp/hls.mp4)
  echo "HLS DELEGATE: file=$sz bytes"
  if command -v ffprobe >/dev/null; then
    dur=$(ffprobe -v error -show_entries format=duration -of default=nw=1:nk=1 /tmp/hls.mp4 2>/dev/null)
    echo "  ffprobe duration: ${dur}s"
  fi
  head -c12 /tmp/hls.mp4 | xxd | head -1
  [ "$sz" -gt 100000 ] && echo "RESULT: OK (real video, not a 140KiB stub)" || echo "RESULT: suspicious small file"
else
  echo "HLS DELEGATE: no file"
fi
