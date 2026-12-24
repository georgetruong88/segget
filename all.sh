#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== build ==="
go build -o ./segget-linux . && echo "built segget-linux"
GOOS=windows GOARCH=amd64 go build -o ./segget.exe . && echo "built segget.exe"
BIN=/mnt/c/dev/segget/segget-linux

URL="https://proof.ovh.net/files/10Mb.dat"
cd /tmp
rm -f dl.dat dl.dat.segget ref.dat r.dat r.dat.segget

echo "=== multi-segment download (8 conns) ==="
time "$BIN" -o dl.dat -c 8 "$URL"
curl -s -o ref.dat "$URL"
a=$(sha256sum dl.dat | cut -d' ' -f1); b=$(sha256sum ref.dat | cut -d' ' -f1)
echo "segget: $a  size $(stat -c%s dl.dat)"
echo "curl  : $b  size $(stat -c%s ref.dat)"
[ "$a" = "$b" ] && echo "RESULT: MATCH (assembly correct)" || echo "RESULT: MISMATCH"

echo
echo "=== resume test: kill mid-download, restart ==="
"$BIN" -o r.dat -c 8 "$URL" & pid=$!
sleep 0.4; kill -9 $pid 2>/dev/null || true
sleep 0.2
echo "-- sidecar present: $([ -f r.dat.segget ] && echo yes || echo no); partial written approx: check below"
"$BIN" -o r.dat -c 8 "$URL"
c=$(sha256sum r.dat | cut -d' ' -f1)
echo "resumed: $c"
[ "$c" = "$b" ] && echo "RESUME RESULT: MATCH" || echo "RESUME RESULT: MISMATCH"
