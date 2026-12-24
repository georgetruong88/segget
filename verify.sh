#!/usr/bin/env bash
set -e
export PATH=$PATH:/usr/lib/go/bin:/usr/bin
export GOCACHE=$HOME/.cache/go-build GOPATH=$HOME/go
cd /mnt/c/dev/segget

echo "=== vet + build ==="
go vet ./... && echo vet-ok
go build -o ./segget-linux . && echo "built segget-linux"
GOOS=windows GOARCH=amd64 go build -o ./segget.exe . && echo "built segget.exe"
BIN=/mnt/c/dev/segget/segget-linux
URL="https://proof.ovh.net/files/10Mb.dat"

echo; echo "=== 1) MIRROR MODE (same file listed twice as mirrors) ==="
rm -f /tmp/m.dat /tmp/m.dat.segget /tmp/ref.dat
$BIN -o /tmp/m.dat -c 8 "$URL" "$URL"
curl -s -o /tmp/ref.dat "$URL"
a=$(sha256sum /tmp/m.dat|cut -d' ' -f1); b=$(sha256sum /tmp/ref.dat|cut -d' ' -f1)
[ "$a" = "$b" ] && echo "MIRROR: MATCH" || echo "MIRROR: MISMATCH"

echo; echo "=== 2) AUTH HEADERS (local echo server) ==="
cat > /tmp/echo.py <<'PY'
import http.server
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        open('/tmp/hdrs.txt','w').write(str(self.headers))
        body=b'hello'
        self.send_response(200); self.send_header('Content-Length',str(len(body))); self.end_headers()
        self.wfile.write(body)
    def log_message(self,*a): pass
http.server.HTTPServer(('127.0.0.1',8899),H).serve_forever()
PY
python3 /tmp/echo.py & SRV=$!; sleep 0.6
$BIN -o /tmp/h.out -H "X-Test: hello123" -user bob -password secret "http://127.0.0.1:8899/file" || true
kill $SRV 2>/dev/null || true
EXP=$(printf 'bob:secret'|base64)
grep -q "X-Test: hello123" /tmp/hdrs.txt && echo "HEADER -H: OK" || echo "HEADER -H: FAIL"
grep -q "Authorization: Basic $EXP" /tmp/hdrs.txt && echo "BASIC AUTH: OK" || echo "BASIC AUTH: FAIL"

echo; echo "=== 3) GUI end-to-end ==="
$BIN -gui -addr 127.0.0.1:8778 & GUI=$!; sleep 0.8
curl -s http://127.0.0.1:8778/ | grep -q "download dashboard" && echo "GUI PAGE: OK" || echo "GUI PAGE: FAIL"
curl -s -X POST http://127.0.0.1:8778/api/add --data-urlencode "urls=$URL" --data "conns=6" -o /dev/null
for i in $(seq 1 40); do
  curl -s http://127.0.0.1:8778/api/list | grep -q '"status":"done"' && break
  sleep 0.5
done
echo "final /api/list: $(curl -s http://127.0.0.1:8778/api/list)"
curl -s http://127.0.0.1:8778/api/list | grep -q '"status":"done"' && echo "GUI DOWNLOAD: OK" || echo "GUI DOWNLOAD: FAIL"
kill $GUI 2>/dev/null || true
