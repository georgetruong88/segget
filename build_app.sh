#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== vet (linux view) ==="
go vet ./... && echo vet-ok

echo "=== linux build (confirms non-windows stub compiles) ==="
go build -o ./segget-linux . && echo "ok segget-linux"

echo "=== windows console CLI ==="
GOOS=windows GOARCH=amd64 go build -o ./segget.exe . && echo "ok segget.exe"

echo "=== windows desktop app (windowed, no console) ==="
GOOS=windows GOARCH=amd64 go build -ldflags "-H windowsgui" -o ./SegGet.exe . && echo "ok SegGet.exe"

ls -la ./SegGet.exe ./segget.exe
