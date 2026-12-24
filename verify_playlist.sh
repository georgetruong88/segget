#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin:/usr/local/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== vet + build linux ==="
go vet ./... && echo vet-ok
go build -o ./segget-linux . && echo built-linux
BIN=/mnt/c/dev/segget/segget-linux

PL="https://www.youtube.com/@jawed/videos"   # deterministic: channel has 1 video

echo; echo "=== playlist ENUMERATE (-grab -list) ==="
$BIN -grab -list "$PL" 2>&1 | head -20

echo; echo "=== playlist DOWNLOAD (-grab -playlist) ==="
OUT=/tmp/pltest; rm -rf "$OUT"; mkdir -p "$OUT"
timeout 90 "$BIN" -grab -playlist -o "$OUT" "$PL" 2>&1 | tail -6 || echo "(timeout/err)"
echo "--- files under $OUT ---"
find "$OUT" -type f -printf '%s  %p\n'
n=$(find "$OUT" -type f -name '*.mp4' | wc -l)
echo "mp4 files: $n"
[ "$n" -ge 1 ] && echo "PLAYLIST DOWNLOAD: OK" || echo "PLAYLIST DOWNLOAD: FAIL"
