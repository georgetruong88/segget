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
BAD="0000000000000000000000000000000000000000000000000000000000000000"

echo; echo "=== 1) correct sha256 (algo:hex) -> expect exit 0 ==="
rm -f /tmp/c.dat /tmp/c.dat.segget
if $BIN -o /tmp/c.dat -c 8 -checksum "sha256:$GOOD" "$URL"; then echo "EXIT0 CORRECT-SUM: OK"; else echo "CORRECT-SUM: FAIL (nonzero exit)"; fi

echo; echo "=== 2) bare hex (algo inferred) -> expect exit 0 ==="
rm -f /tmp/c2.dat /tmp/c2.dat.segget
if $BIN -o /tmp/c2.dat -c 8 -checksum "$GOOD" "$URL"; then echo "BARE-HEX INFER: OK"; else echo "BARE-HEX INFER: FAIL"; fi

echo; echo "=== 3) wrong checksum -> expect NONZERO exit + file kept ==="
rm -f /tmp/w.dat /tmp/w.dat.segget
if $BIN -o /tmp/w.dat -c 8 -checksum "sha256:$BAD" "$URL"; then echo "WRONG-SUM: FAIL (should have errored)"; else echo "WRONG-SUM: correctly reported mismatch (exit $?)"; fi
echo "  file still present: $([ -f /tmp/w.dat ] && echo yes || echo no), sidecar kept: $([ -f /tmp/w.dat.segget ] && echo yes || echo no)"

echo; echo "=== 4) bad algo -> expect exit 2 (arg error) ==="
if $BIN -o /tmp/x -checksum "crc32:deadbeef" "$URL" 2>/dev/null; then echo "BAD-ALGO: FAIL"; else echo "BAD-ALGO: rejected (exit $?)"; fi

echo; echo "=== 5) GUI shows verify=ok ==="
$BIN -gui -addr 127.0.0.1:8779 & GUI=$!; sleep 0.8
curl -s -X POST http://127.0.0.1:8779/api/add --data-urlencode "urls=$URL" --data "conns=6" --data "checksum=sha256:$GOOD" -o /dev/null
for i in $(seq 1 40); do
  curl -s http://127.0.0.1:8779/api/list | grep -q '"verify":"ok"' && break
  sleep 0.5
done
echo "final: $(curl -s http://127.0.0.1:8779/api/list)"
curl -s http://127.0.0.1:8779/api/list | grep -q '"verify":"ok"' && echo "GUI VERIFY: OK" || echo "GUI VERIFY: FAIL"
kill $GUI 2>/dev/null || true
