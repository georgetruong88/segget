#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin
cd /mnt/c/dev/segget
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go

echo "=== go version ==="; go version
echo "=== vet ==="; go vet ./... && echo vet-ok

echo "=== build linux ==="
go build -o /tmp/segget . && echo "built /tmp/segget"

echo "=== build windows exe ==="
GOOS=windows GOARCH=amd64 go build -o /mnt/c/dev/segget/segget.exe . && ls -la /mnt/c/dev/segget/segget.exe

URL="http://speedtest.tele2.net/10MB.zip"
echo "=== test download (8 conns): $URL ==="
cd /tmp
rm -f 10MB.zip 10MB.zip.segget ref.zip
time /tmp/segget -o 10MB.zip -c 8 "$URL"
echo "--- verify vs single-stream reference (curl) ---"
curl -s -o ref.zip "$URL"
echo "segget sha256: $(sha256sum 10MB.zip | cut -d' ' -f1)  size $(stat -c%s 10MB.zip)"
echo "curl   sha256: $(sha256sum ref.zip  | cut -d' ' -f1)  size $(stat -c%s ref.zip)"
if [ "$(sha256sum 10MB.zip | cut -d' ' -f1)" = "$(sha256sum ref.zip | cut -d' ' -f1)" ]; then
  echo "RESULT: MATCH ✅ (multi-segment assembly correct)"
else
  echo "RESULT: MISMATCH ❌"
fi
