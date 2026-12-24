#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== vet + build ==="
go vet ./... && echo vet-ok
go build -o ./segget-linux . && echo built-linux
GOOS=windows GOARCH=amd64 go build -o ./segget.exe . && echo built-exe
BIN=/mnt/c/dev/segget/segget-linux
URL="https://proof.ovh.net/files/10Mb.dat"
GOOD="e5b844cc57f57094ea4585e235f36c78c1cd222262bb89d53c94dcb4d6b3e55d"

el() { awk "BEGIN{printf \"%.2f\", $2-$1}"; }

echo; echo "=== baseline (unlimited) ==="
rm -f /tmp/u.dat /tmp/u.dat.segget
t0=$(date +%s.%N); $BIN -o /tmp/u.dat -c 8 "$URL"; t1=$(date +%s.%N)
U=$(el $t0 $t1); echo "unlimited elapsed=${U}s"

echo; echo "=== -limit 2M (expect ~4s, must be >=3.5s) + checksum ==="
rm -f /tmp/l.dat /tmp/l.dat.segget
t0=$(date +%s.%N); $BIN -o /tmp/l.dat -c 8 -limit 2M -checksum "sha256:$GOOD" "$URL"; t1=$(date +%s.%N)
L=$(el $t0 $t1); echo "limited elapsed=${L}s"
awk "BEGIN{exit !($L>=3.5)}" && echo "THROTTLE 2M: OK (${L}s)" || echo "THROTTLE 2M: FAIL (too fast ${L}s)"
a=$(sha256sum /tmp/l.dat|cut -d' ' -f1); [ "$a" = "$GOOD" ] && echo "THROTTLED INTEGRITY: OK" || echo "THROTTLED INTEGRITY: FAIL"

echo; echo "=== -limit 500K (expect slower than 2M) ==="
rm -f /tmp/s.dat /tmp/s.dat.segget
t0=$(date +%s.%N); $BIN -o /tmp/s.dat -c 8 -limit 500K "$URL"; t1=$(date +%s.%N)
S=$(el $t0 $t1); echo "500K elapsed=${S}s"
awk "BEGIN{exit !($S>$L)}" && echo "RATE ORDERING (500K slower than 2M): OK" || echo "RATE ORDERING: FAIL"

echo; echo "=== bad -limit -> exit 2 ==="
if $BIN -limit "fast" "$URL" 2>/dev/null; then echo "BAD-LIMIT: FAIL"; else echo "BAD-LIMIT: rejected (exit $?)"; fi
